package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/domain"
	"github.com/gaborage/go-bricks/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testDevice = "phone-1"

// fakeStore keeps pending alerts in memory. A non-nil err fails every call.
type fakeStore struct {
	pending []domain.Alert
	acked   []int64
	err     error
}

func (f *fakeStore) DeviceExists(_ context.Context, id string) (bool, error) {
	return id == testDevice, f.err
}

func (f *fakeStore) Create(_ context.Context, alert *domain.Alert) error {
	if f.err != nil {
		return f.err
	}
	alert.ID = int64(len(f.pending) + 1)
	f.pending = append(f.pending, *alert)
	return nil
}

func (f *fakeStore) Pending(context.Context, string, uint64) ([]domain.Alert, error) {
	return f.pending, f.err
}

func (f *fakeStore) Acknowledge(_ context.Context, _ string, id int64) error {
	if f.err == nil {
		f.acked = append(f.acked, id)
	}
	return f.err
}

func decode(t *testing.T, text string) domain.ServerMessage {
	t.Helper()
	var msg domain.ServerMessage
	require.NoError(t, json.Unmarshal([]byte(text), &msg))
	return msg
}

func TestPollSendsEachAlertOncePerConnection(t *testing.T) {
	store := &fakeStore{pending: []domain.Alert{{ID: 1, Title: "one"}, {ID: 2, Title: "two"}}}
	s := newSession(store, testDevice)

	texts, err := s.Poll(t.Context())
	require.NoError(t, err)
	require.Len(t, texts, 2)
	assert.Equal(t, "one", decode(t, texts[0]).Alert.Title)
	assert.Equal(t, int64(2), decode(t, texts[1]).ID)

	texts, err = s.Poll(t.Context())
	require.NoError(t, err)
	assert.Empty(t, texts, "the same connection is not sent an alert twice")

	texts, err = newSession(store, testDevice).Poll(t.Context())
	require.NoError(t, err)
	assert.Len(t, texts, 2, "a new connection gets every unacknowledged alert")
}

func TestPollRetriesAfterAnError(t *testing.T) {
	store := &fakeStore{pending: []domain.Alert{{ID: 1}}, err: errors.New("database down")}
	s := newSession(store, testDevice)

	_, err := s.Poll(t.Context())
	require.Error(t, err)

	store.err = nil
	texts, err := s.Poll(t.Context())
	require.NoError(t, err)
	assert.Len(t, texts, 1)
}

func TestReceiveStoresAnAcknowledgement(t *testing.T) {
	store := &fakeStore{}
	texts, err := newSession(store, testDevice).Receive(t.Context(), `{"type":"ack","id":7}`)
	require.NoError(t, err)
	assert.Equal(t, []int64{7}, store.acked)
	assert.Equal(t, domain.ServerMessage{Type: domain.TypeAcked, ID: 7}, decode(t, texts[0]))
}

func TestReceiveConfirmsNothingWhenTheStoreFails(t *testing.T) {
	texts, err := newSession(&fakeStore{err: errors.New("database down")}, testDevice).Receive(t.Context(), `{"type":"ack","id":7}`)
	require.Error(t, err)
	assert.Empty(t, texts)
}

func TestReceiveAnswersAMessageItCannotRead(t *testing.T) {
	for _, text := range []string{"hello", `{"type":"dance"}`} {
		texts, err := newSession(&fakeStore{}, testDevice).Receive(t.Context(), text)
		require.NoError(t, err, text)
		assert.Equal(t, domain.TypeError, decode(t, texts[0]).Type, text)
	}
}

func TestReceiveByeClosesTheConnection(t *testing.T) {
	texts, err := newSession(&fakeStore{}, testDevice).Receive(t.Context(), `{"type":"bye"}`)
	require.ErrorIs(t, err, websocket.ErrClose)
	assert.Equal(t, domain.TypeBye, decode(t, texts[0]).Type)
}
