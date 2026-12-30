// Command phone-demo is a dummy phone app for the alerts module: a native WebSocket
// client, with no browser involved. It connects, prints each alert, acknowledges it, and
// reconnects after a drop.
//
//	go run ./cmd/phone-demo -device phone-1
//	go run ./cmd/phone-demo -device phone-1 -ack=false      # leave alerts pending
//	go run ./cmd/phone-demo -device phone-1 -phones 50      # many connections at once
//	go run ./cmd/phone-demo -device phone-1 -send 'hello'   # send one raw message
//
// Output is one event per line. It exits 0 after -count alerts, on Ctrl-C, or when the
// server closes with 1000; and 1 when the server refuses the connection.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/domain"
)

const handshakeTimeout = 10 * time.Second

// ackRetry is how long the phone waits for "acked" before it repeats an acknowledgement.
const ackRetry = 2 * time.Second

// errDone ends a phone that has nothing left to do.
var errDone = errors.New("done")

// refusedError is an HTTP answer to the handshake. Asking again would get the same one,
// except for a full or unavailable server.
type refusedError struct{ status int }

func (e *refusedError) Error() string { return fmt.Sprintf("refused status=%d", e.status) }

func (e *refusedError) retryable() bool {
	return e.status == http.StatusTooManyRequests || e.status >= http.StatusInternalServerError
}

type phone struct {
	url       string
	ack       bool
	count     int    // stop after this many alerts; 0 means never
	send      string // raw message sent once connected
	reconnect bool
	wait      time.Duration
	ackRetry  time.Duration
	print     func(format string, args ...any)

	handled     int            // alerts acknowledged, or only shown when ack is off
	unconfirmed map[int64]bool // acknowledged, not yet answered with "acked"; kept across a drop
}

func main() {
	if !run() {
		os.Exit(1)
	}
}

// run reads the flags, serves every phone, and reports whether all of them ended well.
func run() bool {
	var (
		base      = flag.String("url", "ws://localhost:8080/api/v1", "API base, ws:// or wss://")
		device    = flag.String("device", "phone-1", "device ID")
		ack       = flag.Bool("ack", true, "acknowledge each alert")
		count     = flag.Int("count", 0, "exit after this many alerts (0 = keep listening)")
		send      = flag.String("send", "", "send this raw text once connected")
		reconnect = flag.Bool("reconnect", true, "connect again after a drop")
		wait      = flag.Duration("wait", 5*time.Second, "longest wait before connecting again; the wait is random")
		phones    = flag.Int("phones", 1, "how many connections to open")
	)
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var (
		printing sync.Mutex
		wg       sync.WaitGroup
	)
	errs := make([]error, *phones)
	for i := range *phones {
		p := &phone{
			url: strings.TrimSuffix(*base, "/") + "/devices/" + url.PathEscape(*device) + "/live",
			ack: *ack, count: *count, send: *send, reconnect: *reconnect, wait: *wait, ackRetry: ackRetry,
			unconfirmed: map[int64]bool{},
			print: func(format string, args ...any) {
				printing.Lock()
				defer printing.Unlock()
				fmt.Printf("%s #%d %s\n", time.Now().Format("15:04:05.000"), i+1, fmt.Sprintf(format, args...))
			},
		}
		wg.Go(func() { errs[i] = p.serve(ctx) })
	}
	wg.Wait()
	return errors.Join(errs...) == nil
}

// serve keeps the phone connected until it is done, stopped, or refused for good.
func (p *phone) serve(ctx context.Context) error {
	for {
		err := p.connect(ctx)
		if ctx.Err() != nil || errors.Is(err, errDone) {
			return nil
		}
		p.print("%v", err)
		var refused *refusedError
		switch isRefused := errors.As(err, &refused); {
		case isRefused && (!p.reconnect || !refused.retryable()):
			return err
		case !p.reconnect || websocket.CloseStatus(err) == websocket.StatusNormalClosure:
			return nil
		}
		// A random wait, so phones dropped together do not come back together.
		wait := time.Duration(rand.Float64() * float64(p.wait)) //nolint:gosec // spreads reconnects, not a secret
		p.print("reconnecting in=%s", wait.Round(time.Millisecond))
		if !pause(ctx, wait) {
			return nil
		}
	}
}

// pause waits for d and reports whether it did: false means ctx ended first.
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// connect opens one connection and serves it until it ends.
func (p *phone) connect(ctx context.Context) error {
	dialCtx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	conn, resp, err := websocket.Dial(dialCtx, p.url, nil)
	if err != nil {
		return dialError(resp, err)
	}
	defer func() { _ = conn.CloseNow() }()
	p.print("connected")

	if p.send != "" {
		if err := conn.Write(ctx, websocket.MessageText, []byte(p.send)); err != nil {
			return fmt.Errorf("send: %w", err)
		}
	}
	messages := make(chan []byte)
	lost := make(chan error, 1)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { lost <- read(ctx, conn, messages) }()

	retry := time.NewTicker(p.ackRetry)
	defer retry.Stop()
	for {
		select {
		case raw := <-messages:
			if err := p.handle(ctx, conn, raw); err != nil {
				return err
			}
		case err := <-lost:
			return err
		case <-retry.C:
			// The server does not answer an acknowledgement it failed to store.
			for id := range p.unconfirmed {
				if err := acknowledge(ctx, conn, id); err != nil {
					return err
				}
			}
		}
	}
}

// dialError explains a failed Dial: a refusal when the server answered with another
// status, otherwise the error itself. resp is nil when the server never answered.
func dialError(resp *http.Response, err error) error {
	if resp == nil || resp.StatusCode == http.StatusSwitchingProtocols {
		return fmt.Errorf("connect: %w", err)
	}
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	return &refusedError{status: resp.StatusCode}
}

// read passes on every message until the connection ends, and says why it ended.
func read(ctx context.Context, conn *websocket.Conn, messages chan<- []byte) error {
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			if code := websocket.CloseStatus(err); code != -1 {
				return fmt.Errorf("closed code=%d: %w", code, err)
			}
			return fmt.Errorf("connection lost: %w", err)
		}
		select {
		case messages <- raw:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func acknowledge(ctx context.Context, conn *websocket.Conn, id int64) error {
	ack, err := json.Marshal(domain.DeviceMessage{Type: domain.TypeAck, ID: id})
	if err != nil {
		return err
	}
	if err := conn.Write(ctx, websocket.MessageText, ack); err != nil {
		return fmt.Errorf("acknowledge: %w", err)
	}
	return nil
}

// handle answers one message from the server.
func (p *phone) handle(ctx context.Context, conn *websocket.Conn, raw []byte) error {
	var msg domain.ServerMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return fmt.Errorf("unreadable message: %w", err)
	}
	switch msg.Type {
	case domain.TypeAlert:
		if msg.Alert == nil {
			return errors.New("alert message without an alert")
		}
		p.print("alert id=%d title=%q body=%q", msg.ID, msg.Alert.Title, msg.Alert.Body)
		if p.ack {
			p.unconfirmed[msg.ID] = true
			return acknowledge(ctx, conn, msg.ID)
		}
		p.handled++
	case domain.TypeAcked:
		p.print("acked id=%d", msg.ID)
		if p.unconfirmed[msg.ID] { // a repeated acknowledgement is answered twice
			delete(p.unconfirmed, msg.ID)
			p.handled++
		}
	default:
		p.print("%s", raw)
	}
	if p.count > 0 && p.handled >= p.count {
		_ = conn.Close(websocket.StatusNormalClosure, "")
		return errDone
	}
	return nil
}
