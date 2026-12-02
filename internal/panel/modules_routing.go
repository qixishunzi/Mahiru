package panel

import "mahiru/internal/routingapi"

func init() {
	extraModules = append(extraModules, func(a *App) { routingapi.Register(a.Deps) })
}
