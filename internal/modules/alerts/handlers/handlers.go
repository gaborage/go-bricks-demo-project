// Package handlers serves the alerts module: the WebSocket a device listens on, the
// endpoint that queues an alert for it, and a phone-like test page.
package handlers

import (
	"context"
	"embed"
	"net/http"
	"time"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/domain"
	"github.com/gaborage/go-bricks/logger"
	"github.com/gaborage/go-bricks/server"
	"github.com/gaborage/go-bricks/websocket"
)

// Route paths, relative to the API base path.
const (
	LivePath   = "/devices/:deviceId/live"
	AlertsPath = "/devices/:deviceId/alerts"
	PhonePath  = "/phone"
)

// PollInterval is how often each connected device's session looks for new alerts. Every
// connection polls, so it sets both the delay a user sees and the load: 5,000 devices at
// 2s are 2,500 queries a second.
const PollInterval = 2 * time.Second

// Store is the data access the handlers need.
type Store interface {
	DeviceExists(ctx context.Context, deviceID string) (bool, error)
	Create(ctx context.Context, alert *domain.Alert) error
	Pending(ctx context.Context, deviceID string, limit uint64) ([]domain.Alert, error)
	Acknowledge(ctx context.Context, deviceID string, alertID int64) error
}

// Handler serves the module's routes.
type Handler struct {
	store  Store
	logger logger.Logger
}

// New returns a Handler over store.
func New(store Store, l logger.Logger) *Handler {
	return &Handler{store: store, logger: l}
}

// RegisterRoutes attaches the WebSocket and the endpoint that queues alerts.
func (h *Handler) RegisterRoutes(hr *server.HandlerRegistry, r server.RouteRegistrar) {
	websocket.Handle(hr, r, LivePath, websocket.Options{PollInterval: PollInterval}, h.open)
	server.POST(hr, r, AlertsPath, h.CreateAlert, server.WithTags("alerts"))
}

// CreateAlertRequest is an alert for the device named in the path.
type CreateAlertRequest struct {
	DeviceID string `param:"deviceId" validate:"required,max=64"`
	Title    string `json:"title" validate:"required,max=100"`
	Body     string `json:"body" validate:"required,max=500"`
}

// CreateAlert handles POST /devices/:deviceId/alerts. It only writes the row: whichever
// replica holds the device's connection finds it at the next poll, so replicas need no
// channel between them, and an alert for a phone that is offline waits.
func (h *Handler) CreateAlert(req CreateAlertRequest, ctx server.HandlerContext) (server.Result[domain.Alert], server.IAPIError) {
	var none server.Result[domain.Alert]
	log := h.logger.WithContext(ctx.RequestContext())

	known, err := h.store.DeviceExists(ctx.RequestContext(), req.DeviceID)
	if err != nil {
		log.Error().Err(err).Msg("Failed to look up device")
		return none, server.NewInternalServerError("Failed to queue alert")
	}
	if !known {
		return none, server.NewNotFoundError("Device")
	}
	alert := domain.Alert{DeviceID: req.DeviceID, Title: req.Title, Body: req.Body, CreatedAt: time.Now().UTC()}
	if err := h.store.Create(ctx.RequestContext(), &alert); err != nil {
		log.Error().Err(err).Msg("Failed to store alert")
		return none, server.NewInternalServerError("Failed to queue alert")
	}
	return server.Created(alert), nil
}

//go:embed phone
var phoneFiles embed.FS

// RegisterPhonePage attaches a page that acts as a phone. The caller decides whether it
// exists: the module registers it in development only. It is served by this app because
// the framework refuses a WebSocket from another origin's page, and its script and style
// are separate files because the default Content-Security-Policy allows no inline ones.
func RegisterPhonePage(r server.RouteRegistrar) {
	r.Add(http.MethodGet, PhonePath, phoneFile("phone/phone.html", "text/html; charset=utf-8"))
	r.Add(http.MethodGet, PhonePath+"/phone.js", phoneFile("phone/phone.js", "text/javascript; charset=utf-8"))
	r.Add(http.MethodGet, PhonePath+"/phone.css", phoneFile("phone/phone.css", "text/css; charset=utf-8"))
}

func phoneFile(name, contentType string) server.Handler {
	return func(ctx server.HandlerContext) error {
		raw, err := phoneFiles.ReadFile(name)
		if err != nil {
			return err
		}
		w := ctx.ResponseWriter()
		w.Header().Set("Content-Type", contentType)
		_, err = w.Write(raw)
		return err
	}
}
