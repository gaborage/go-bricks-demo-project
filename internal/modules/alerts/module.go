// Package alerts demonstrates WebSocket routes (websocket.Handle, ADR-203): a phone keeps
// one connection open and alerts reach it within seconds.
//
//	POST /devices/:deviceId/alerts  → a row in device_alert
//	GET  /devices/:deviceId/live    → the phone's WebSocket; Poll sends pending rows,
//	                                  Receive stores the phone's acknowledgements
//
// The framework owns the connection (handshake, pings, limits, write timeouts, shutdown);
// this module only says what to send. See handlers/session.go, and make live-alerts-demo.
package alerts

import (
	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/handlers"
	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/repository"
	"github.com/gaborage/go-bricks/app"
	"github.com/gaborage/go-bricks/server"
)

const moduleName = "alerts"

// Module implements app.Module and app.RouteRegisterer.
type Module struct {
	handler   *handlers.Handler
	phonePage bool
}

var _ app.RouteRegisterer = (*Module)(nil)

// NewModule returns an unwired Module. Init populates dependencies.
func NewModule() *Module { return &Module{} }

// Name implements app.Module.
func (m *Module) Name() string { return moduleName }

// Init stores the deps.DB accessor, not a connection: a WebSocket outlives any handle, so
// each call on it borrows its own.
func (m *Module) Init(deps *app.ModuleDeps) error {
	log := deps.Logger.WithFields(map[string]any{"module": moduleName})
	m.handler = handlers.New(repository.New(deps.DB), log)
	m.phonePage = deps.Config != nil && deps.Config.App.IsDevelopment()
	log.Info().Bool("phone_page", m.phonePage).Msg("Alerts module initialized")
	return nil
}

// RegisterRoutes attaches the module's routes, and the test page in development.
func (m *Module) RegisterRoutes(hr *server.HandlerRegistry, r server.RouteRegistrar) {
	m.handler.RegisterRoutes(hr, r)
	if m.phonePage {
		handlers.RegisterPhonePage(r)
	}
}

// Shutdown is a no-op: the framework closes the open connections.
func (m *Module) Shutdown() error { return nil }
