package logproof

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gaborage/go-bricks/app"
	"github.com/gaborage/go-bricks/config"
	"github.com/gaborage/go-bricks/logger"
	"github.com/gaborage/go-bricks/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/logproof/handlers"
)

// The token a caller puts in the path. No framework line may print it.
const pathToken = "4111111111111111"

const basePath = "/api/v1"

// TestFrameworkLinesThroughARealServer boots a real go-bricks server on a
// loopback port with the module's routes, sends one request per behavior, and
// reads back the JSON lines the framework logger wrote. It needs no
// infrastructure, so CI proves C73.29, C73.31, C73.33, C73.37 and C75.24 on every run;
// make log-correlation-demo proves the same against the full app.
func TestFrameworkLinesThroughARealServer(t *testing.T) {
	lines := runRequests(t)

	// One startup line per engine names the rule (C73.29).
	paths := findLines(lines, func(l map[string]any) bool {
		return strings.HasPrefix(str(l, "message"), "[server.paths]")
	})
	require.Len(t, paths, 1)
	assert.Equal(t, "[server.paths] inbound paths render from the matched route template "+
		"rule=masked_route_template listener=application token=REDACTED unmatched=REDACTED",
		str(paths[0], "message"))

	t.Run("WARN through the request context keeps an escalated access line", func(t *testing.T) {
		access := accessLine(t, lines, basePath+handlers.WarnPath)
		assert.Equal(t, "warn", str(access, "level"))
		assert.Equal(t, "WARN", str(access, "result_code"))
		assert.EqualValues(t, http.StatusOK, access["http.response.status_code"])
		assert.Equal(t, basePath+"/__sim/observability/warn/REDACTED", str(access, "url.path"))

		warn := findLines(lines, func(l map[string]any) bool { return str(l, "message") == handlers.WarnMessage })
		require.Len(t, warn, 1)
		assert.Equal(t, "warn", str(warn[0], "level"))
		// WithContext writes both ids (C75.24): the line joins its access line.
		correlationID := str(access, "correlation_id")
		require.NotEmpty(t, correlationID)
		assert.Equal(t, str(access, "request_id"), correlationID)
		assert.Equal(t, correlationID, str(warn[0], "correlation_id"))
		actionID := str(access, "action_id")
		require.NotEmpty(t, actionID)
		assert.Equal(t, actionID, str(warn[0], "action_id"))
	})

	t.Run("EscalateSeverity keeps an escalated access line", func(t *testing.T) {
		access := accessLine(t, lines, basePath+handlers.EscalatePath)
		assert.Equal(t, "warn", str(access, "level"))
		assert.Equal(t, "WARN", str(access, "result_code"))
		assert.EqualValues(t, http.StatusOK, access["http.response.status_code"])
	})

	t.Run("Panic recovered carries the route and the request's correlation", func(t *testing.T) {
		// The client got a 500 (runRequests checks it), and the access line records
		// that status, not the uncommitted 200 (C73.37).
		access := accessLine(t, lines, basePath+handlers.PanicPath)
		assert.EqualValues(t, http.StatusInternalServerError, access["http.response.status_code"])
		assert.Equal(t, "error", str(access, "level"))
		assert.Equal(t, "ERROR", str(access, "result_code"))
		assert.Equal(t, basePath+"/__sim/observability/panic/REDACTED", str(access, "url.path"))
		requestID := str(access, "request_id")
		require.NotEmpty(t, requestID)

		panics := findLines(lines, func(l map[string]any) bool { return str(l, "message") == "Panic recovered" })
		require.Len(t, panics, 1)
		assert.Equal(t, basePath+handlers.PanicPath, str(panics[0], "http.route"))
		assert.Equal(t, requestID, str(panics[0], "request_id"))
		assert.Equal(t, requestID, str(panics[0], "correlation_id"))
	})

	t.Run("an unmatched path prints the bare token", func(t *testing.T) {
		unmatched := findLines(lines, func(l map[string]any) bool {
			return str(l, "log.type") == "action" && l["http.response.status_code"] == float64(http.StatusNotFound)
		})
		require.Len(t, unmatched, 1)
		assert.Equal(t, "REDACTED", str(unmatched[0], "url.path"))
	})
}

// runRequests starts the server, sends the four requests, stops it, and returns
// every JSON line the logger wrote meanwhile. It also checks that no output, JSON
// or not, carries the path token.
func runRequests(t *testing.T) []map[string]any {
	t.Helper()

	logFile, err := os.CreateTemp(t.TempDir(), "server-*.log")
	require.NoError(t, err)
	t.Cleanup(func() { _ = logFile.Close() })

	// logger.New binds os.Stdout as it is at construction, so the swap lasts only
	// for that call.
	stdout := os.Stdout
	os.Stdout = logFile
	log := logger.New("info", false)
	os.Stdout = stdout

	// Loaded from a map, as the framework loads YAML and the environment, so the
	// module's custom.* opt-in is readable; the module registers nothing without it.
	cfg, err := config.LoadFromMap(map[string]any{
		"app.name":             "logproof-test",
		"app.version":          "1.0.0",
		"app.env":              config.EnvDevelopment,
		"server.host":          "127.0.0.1",
		"server.port":          0,
		"server.timeout.read":  "5s",
		"server.timeout.write": "5s",
		"server.path.base":     basePath,
		"server.path.health":   "/health",
		"server.path.ready":    "/ready",
		ConfigKeyEnabled:       true,
	})
	require.NoError(t, err)

	m := NewModule()
	require.NoError(t, m.Init(&app.ModuleDeps{Config: cfg, Logger: log}))
	srv := server.New(cfg, log)
	m.RegisterRoutes(server.NewHandlerRegistry(cfg), srv.ModuleGroup())

	// stop runs once: at the end of the requests, or as cleanup when a check fails
	// first. Cleanups run last in, first out, so the server stops before logFile closes.
	var startErr error
	stopped := make(chan struct{})
	stop := sync.OnceValue(func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			return err
		}
		select {
		case <-stopped:
		case <-ctx.Done():
			return ctx.Err()
		}
		if errors.Is(startErr, http.ErrServerClosed) {
			return nil
		}
		return startErr
	})
	t.Cleanup(func() { _ = stop() })
	go func() {
		defer close(stopped)
		startErr = srv.Start()
	}()
	select {
	case <-srv.ReadyCh():
	case <-stopped:
		t.Fatalf("server did not start: %v", startErr)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start within 10s")
	}

	base := "http://" + srv.BoundAddr().String()
	// No keep-alive: every connection is closed when its response is read, so
	// Shutdown has nothing to drain.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	for path, want := range map[string]int{
		basePath + "/__sim/observability/warn/" + pathToken:     http.StatusOK,
		basePath + "/__sim/observability/escalate/" + pathToken: http.StatusOK,
		basePath + "/__sim/observability/panic/" + pathToken:    http.StatusInternalServerError,
		"/not-a-route/" + pathToken:                             http.StatusNotFound,
	} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, base+path, http.NoBody)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, want, resp.StatusCode, path)
	}

	require.NoError(t, stop())

	raw, err := os.ReadFile(logFile.Name())
	require.NoError(t, err)
	assert.NotContains(t, string(raw), pathToken, "the server's output printed the path token")
	return parseJSONLines(t, raw)
}

func parseJSONLines(t *testing.T, raw []byte) []map[string]any {
	t.Helper()

	var lines []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var l map[string]any
		if json.Unmarshal(sc.Bytes(), &l) == nil {
			lines = append(lines, l)
		}
	}
	require.NoError(t, sc.Err())
	return lines
}

func accessLine(t *testing.T, lines []map[string]any, route string) map[string]any {
	t.Helper()
	found := findLines(lines, func(l map[string]any) bool {
		return str(l, "log.type") == "action" && str(l, "http.route") == route
	})
	require.Len(t, found, 1, "access lines for %s", route)
	return found[0]
}

func findLines(lines []map[string]any, keep func(map[string]any) bool) []map[string]any {
	var out []map[string]any
	for _, l := range lines {
		if keep(l) {
			out = append(out, l)
		}
	}
	return out
}

func str(l map[string]any, key string) string {
	s, _ := l[key].(string)
	return s
}
