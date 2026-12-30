package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func quietPhone(url string) *phone {
	return &phone{url: "ws" + strings.TrimPrefix(url, "http"), ack: true, reconnect: true,
		ackRetry: 10 * time.Millisecond, unconfirmed: map[int64]bool{}, print: func(string, ...any) {}}
}

func TestPhoneAcknowledgesThenStops(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		assert.NoError(t, conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"alert","id":3,"alert":{"id":3}}`)))
		_, raw, err := conn.Read(r.Context())
		assert.NoError(t, err)
		assert.JSONEq(t, `{"type":"ack","id":3}`, string(raw))
		assert.NoError(t, conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"acked","id":3}`)))
		_, _, _ = conn.Read(r.Context())
	}))
	defer srv.Close()

	p := quietPhone(srv.URL)
	p.count = 1
	require.NoError(t, p.serve(t.Context()))
	assert.Equal(t, 1, p.handled)
}

func TestPhoneRepeatsAnAcknowledgementUntilItIsConfirmed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		assert.NoError(t, conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"alert","id":3,"alert":{"id":3}}`)))
		for range 3 { // two are lost, as when the database is down
			_, raw, err := conn.Read(r.Context())
			assert.NoError(t, err)
			assert.JSONEq(t, `{"type":"ack","id":3}`, string(raw))
		}
		assert.NoError(t, conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"acked","id":3}`)))
		for err == nil {
			_, _, err = conn.Read(r.Context())
		}
	}))
	defer srv.Close()

	p := quietPhone(srv.URL)
	p.count = 1
	require.NoError(t, p.serve(t.Context()))
	assert.Equal(t, 1, p.handled)
}

func TestPhoneConfirmsAfterADropAnAcknowledgementTheServerStored(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		first := calls.Add(1) == 1
		if first {
			assert.NoError(t, conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"alert","id":3,"alert":{"id":3}}`)))
		}
		_, raw, err := conn.Read(r.Context())
		assert.NoError(t, err)
		assert.JSONEq(t, `{"type":"ack","id":3}`, string(raw))
		if first {
			return // dropped before "acked"; the alert is no longer pending
		}
		assert.NoError(t, conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"acked","id":3}`)))
		for err == nil {
			_, _, err = conn.Read(r.Context())
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p := quietPhone(srv.URL)
	p.count = 1
	require.NoError(t, p.serve(ctx))
	assert.Equal(t, 1, p.handled)
}

func TestPhoneComesBackAfterADropButNotAfterARefusal(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1: // a full server
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2: // a server that is shutting down
			conn, err := websocket.Accept(w, r, nil)
			if assert.NoError(t, err) {
				_ = conn.Close(websocket.StatusGoingAway, "")
			}
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()

	var refused *refusedError
	require.ErrorAs(t, quietPhone(srv.URL).serve(t.Context()), &refused)
	assert.Equal(t, http.StatusForbidden, refused.status)
	assert.Equal(t, int32(3), calls.Load())
}

func TestDialErrorTellsARefusalFromAServerThatNeverAnswered(t *testing.T) {
	var refused *refusedError

	require.ErrorAs(t, dialError(&http.Response{StatusCode: http.StatusForbidden}, assert.AnError), &refused)
	assert.Equal(t, http.StatusForbidden, refused.status)

	unanswered := dialError(nil, assert.AnError)
	require.ErrorIs(t, unanswered, assert.AnError)
	assert.NotErrorAs(t, unanswered, &refused)
}
