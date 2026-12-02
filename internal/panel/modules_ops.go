package panel

import (
	"mahiru/internal/backup"
	"mahiru/internal/external"
	"mahiru/internal/mcp"
	"mahiru/internal/nginx"
	"mahiru/internal/notification"
	"mahiru/internal/ruleset"
	"mahiru/internal/speedtest"
	"mahiru/internal/update"
)

func init() {
	extraModules = append(extraModules, func(a *App) {
		ruleset.Register(a.Deps)
		nginx.Register(a.Deps)
	})
}

func init() {
	extraModules = append(extraModules, func(a *App) { a.Alerts = notification.Register(a.Deps) })
}

func init() {
	extraModules = append(extraModules, func(a *App) {
		external.Register(a.Deps)
		speedtest.Register(a.Deps)
	})
}

func init() {
	extraModules = append(extraModules, func(a *App) { backup.Register(a.Deps) })
}

func init() {
	extraModules = append(extraModules, func(a *App) { update.Register(a.Deps) })
}

func init() {
	extraModules = append(extraModules, func(a *App) {
		mcp.Register(a.Deps)
		a.mountOpenAPI()
	})
}
