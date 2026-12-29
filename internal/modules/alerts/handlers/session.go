package handlers

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/domain"
	"github.com/gaborage/go-bricks/server"
	"github.com/gaborage/go-bricks/websocket"
)

// maxUnacknowledged is how many alerts a device can hold without acknowledging before
// the server stops sending it more.
const maxUnacknowledged = 50

// session is one connected device. The framework runs one call at a time on it, so sent
// needs no lock, and releases the call's database handle before it sends the texts.
type session struct {
	store    Store
	deviceID string
	// sent holds the alerts already sent on THIS connection, so a poll does not repeat
	// them. A new connection starts empty and gets every unacknowledged alert again:
	// sending is not delivery, only an acknowledgement is.
	sent map[int64]bool
}

// open runs before the upgrade, so a refusal is an ordinary HTTP answer. It copies the
// device ID out of ctx, which the framework reuses once open returns.
//
// The ID identifies the device and proves nothing. A real service authenticates here,
// for example by mounting the route on a group with auth.Middleware.
func (h *Handler) open(ctx server.HandlerContext) (websocket.Session, server.IAPIError) {
	deviceID := ctx.Param("deviceId")
	known, err := h.store.DeviceExists(ctx.RequestContext(), deviceID)
	if err != nil {
		h.logger.WithContext(ctx.RequestContext()).Error().Err(err).Msg("Failed to look up device")
		return nil, server.NewServiceUnavailableError("Device lookup failed, try again")
	}
	if !known {
		return nil, server.NewForbiddenError("Unknown device")
	}
	return newSession(h.store, deviceID), nil
}

func newSession(store Store, deviceID string) *session {
	return &session{store: store, deviceID: deviceID, sent: map[int64]bool{}}
}

// Poll returns the pending alerts this connection has not been sent. The framework calls
// it on connect and then about every PollInterval. On an error it logs, keeps the
// connection open and tries again at the next poll.
func (s *session) Poll(ctx context.Context) ([]string, error) {
	pending, err := s.store.Pending(ctx, s.deviceID, maxUnacknowledged)
	if err != nil {
		return nil, err
	}
	var texts []string
	for i := range pending {
		if s.sent[pending[i].ID] {
			continue
		}
		text, err := encode(domain.ServerMessage{Type: domain.TypeAlert, ID: pending[i].ID, Alert: &pending[i]})
		if err != nil {
			return nil, err
		}
		texts = append(texts, text...)
	}
	// Marked only once nothing can fail: an error drops the texts returned beside it.
	for i := range pending {
		s.sent[pending[i].ID] = true
	}
	return texts, nil
}

// Receive handles one message from the device. A message it cannot read is the device's
// mistake: the device is told, and the call succeeds. A failed acknowledgement returns the
// error. The framework does not hand the message over again, so the device repeats it
// until it sees "acked".
func (s *session) Receive(ctx context.Context, text string) ([]string, error) {
	var msg domain.DeviceMessage
	if err := json.Unmarshal([]byte(text), &msg); err != nil {
		return encode(domain.ServerMessage{Type: domain.TypeError, Reason: "not a JSON message"})
	}
	switch msg.Type {
	case domain.TypeAck:
		if err := s.store.Acknowledge(ctx, s.deviceID, msg.ID); err != nil {
			return nil, err
		}
		delete(s.sent, msg.ID)
		return encode(domain.ServerMessage{Type: domain.TypeAcked, ID: msg.ID})
	case domain.TypeBye:
		texts, err := encode(domain.ServerMessage{Type: domain.TypeBye})
		if err != nil {
			return nil, err
		}
		return texts, websocket.ErrClose // the texts are sent, then the connection closes with 1000
	default:
		return encode(domain.ServerMessage{Type: domain.TypeError, Reason: "unknown message type"})
	}
}

func encode(msg domain.ServerMessage) ([]string, error) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("encode %s message: %w", msg.Type, err)
	}
	return []string{string(raw)}, nil
}
