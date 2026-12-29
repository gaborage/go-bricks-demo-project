package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	client "github.com/coder/websocket"
	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/domain"
	"github.com/gaborage/go-bricks/config"
	"github.com/gaborage/go-bricks/logger"
	"github.com/gaborage/go-bricks/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const basePath = "/api/v1"

// startServer boots a real go-bricks server on a loopback port with the module's routes
// over store, and returns its address. It needs no infrastructure, so CI runs it.
func startServer(t *testing.T, store Store) string {
	t.Helper()
	cfg, err := config.LoadFromMap(map[string]any{
		"app.name":                "alerts-test",
		"app.version":             "1.0.0",
		"app.env":                 config.EnvDevelopment,
		"server.host":             "127.0.0.1",
		"server.port":             0,
		"server.path.base":        basePath,
		"server.timeout.shutdown": "1s",
	})
	require.NoError(t, err)
	log := logger.New("disabled", false)
	srv := server.New(cfg, log)
	New(store, log).RegisterRoutes(server.NewHandlerRegistry(cfg), srv.ModuleGroup())
	RegisterPhonePage(srv.ModuleGroup())

	startErr := make(chan error, 1)
	go func() { startErr <- srv.Start() }()
	select {
	case <-srv.ReadyCh():
	case err := <-startErr:
		t.Fatalf("server did not start: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start within 10s")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		assert.NoError(t, srv.Shutdown(ctx))
		if err := <-startErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("server stopped with an error: %v", err)
		}
	})
	return srv.BoundAddr().String()
}

func do(t *testing.T, method, url, body string) (status int, contentType, text string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(raw)
}

func TestAPhoneGetsAndAcknowledgesAnAlert(t *testing.T) {
	addr := startServer(t, &fakeStore{pending: []domain.Alert{{ID: 1, Title: "Payment received"}}})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	conn, resp, err := client.Dial(ctx, "ws://"+addr+basePath+"/devices/phone-1/live", nil) //nolint:bodyclose // a 101 has no body
	require.NoError(t, err)
	defer conn.CloseNow()
	assert.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)

	_, raw, err := conn.Read(ctx)
	require.NoError(t, err)
	assert.Equal(t, "Payment received", decode(t, string(raw)).Alert.Title)

	require.NoError(t, conn.Write(ctx, client.MessageText, []byte(`{"type":"ack","id":1}`)))
	_, raw, err = conn.Read(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.ServerMessage{Type: domain.TypeAcked, ID: 1}, decode(t, string(raw)))
}

func TestHandshakeIsRefusedWithAnHTTPAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		store  *fakeStore
		device string
		want   int
	}{
		"unknown_device": {store: &fakeStore{}, device: "stranger", want: http.StatusForbidden},
		"database_down":  {store: &fakeStore{err: errors.New("down")}, device: testDevice, want: http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			_, resp, err := client.Dial(t.Context(), "ws://"+startServer(t, tc.store)+basePath+"/devices/"+tc.device+"/live", nil)
			require.Error(t, err)
			require.NotNil(t, resp)
			defer resp.Body.Close()
			assert.Equal(t, tc.want, resp.StatusCode)
		})
	}
}

func TestCreateAlert(t *testing.T) {
	const valid = `{"title":"Hi","body":"there"}`
	for name, tc := range map[string]struct {
		store        *fakeStore
		device, body string
		want         int
	}{
		"created":        {store: &fakeStore{}, device: testDevice, body: valid, want: http.StatusCreated},
		"unknown_device": {store: &fakeStore{}, device: "stranger", body: valid, want: http.StatusNotFound},
		"missing_title":  {store: &fakeStore{}, device: testDevice, body: `{"body":"there"}`, want: http.StatusBadRequest},
		"database_down":  {store: &fakeStore{err: errors.New("down")}, device: testDevice, body: valid, want: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := do(t, http.MethodPost, "http://"+startServer(t, tc.store)+basePath+"/devices/"+tc.device+"/alerts", tc.body)
			assert.Equal(t, tc.want, status)
			if tc.want == http.StatusCreated {
				assert.Contains(t, body, `"id":1`)
			}
		})
	}
}

func TestPhonePageServesItsFiles(t *testing.T) {
	addr := startServer(t, &fakeStore{})
	for path, want := range map[string]string{
		PhonePath: "text/html", PhonePath + "/phone.js": "text/javascript", PhonePath + "/phone.css": "text/css",
	} {
		status, contentType, body := do(t, http.MethodGet, "http://"+addr+basePath+path, "")
		assert.Equal(t, http.StatusOK, status, path)
		assert.Contains(t, contentType, want, path)
		assert.NotEmpty(t, body, path)
	}
}
