// Package domain holds the alerts module's entity and the messages a device and the
// server exchange over the WebSocket.
package domain

import "time"

// Alert is one notification queued for a device. It stays pending until the device
// acknowledges it.
type Alert struct {
	ID        int64     `json:"id"`
	DeviceID  string    `json:"deviceId"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

// Message types. The framework carries text and knows none of these: the protocol
// belongs to the application.
const (
	TypeAlert = "alert" // server: a pending alert
	TypeAcked = "acked" // server: the acknowledgement is stored
	TypeError = "error" // server: the message was not understood
	TypeAck   = "ack"   // device: alert ID was shown to the user
	TypeBye   = "bye"   // device: close; the server echoes it, then closes with 1000
)

// ServerMessage is what the server sends.
type ServerMessage struct {
	Type   string `json:"type"`
	ID     int64  `json:"id,omitempty"`
	Alert  *Alert `json:"alert,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// DeviceMessage is what a device sends.
type DeviceMessage struct {
	Type string `json:"type"`
	ID   int64  `json:"id,omitempty"`
}
