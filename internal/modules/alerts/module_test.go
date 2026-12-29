package alerts

import (
	"testing"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/handlers"
	"github.com/gaborage/go-bricks/app"
	"github.com/gaborage/go-bricks/config"
	"github.com/gaborage/go-bricks/logger"
	"github.com/gaborage/go-bricks/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The test page is a development tool; the module's own routes exist everywhere.
func TestPhonePageRegistersOnlyInDevelopment(t *testing.T) {
	for env, want := range map[string]bool{config.EnvDevelopment: true, config.EnvProduction: false} {
		t.Run(env, func(t *testing.T) {
			cfg, err := config.LoadFromMap(map[string]any{"app.name": "test", "app.version": "1.0.0", "app.env": env})
			require.NoError(t, err)
			log := logger.New("disabled", false)
			m := NewModule()
			require.NoError(t, m.Init(&app.ModuleDeps{Config: cfg, Logger: log}))

			// A real server's group: websocket.Handle takes no other RouteRegistrar.
			start := server.DefaultRouteRegistry.Count()
			m.RegisterRoutes(server.NewHandlerRegistry(cfg), server.New(cfg, log).ModuleGroup())
			paths := map[string]bool{}
			for _, route := range server.DefaultRouteRegistry.Routes()[start:] {
				paths[route.Path] = true
			}
			assert.True(t, paths[handlers.LivePath])
			assert.True(t, paths[handlers.AlertsPath])
			assert.Equal(t, want, paths[handlers.PhonePath])
		})
	}
}
