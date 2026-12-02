package panel

import (
	"mahiru/internal/forward"
	"mahiru/internal/inbound"
	"mahiru/internal/node"
	"mahiru/internal/outbound"
	"mahiru/internal/warp"
)

func init() {
	extraModules = append(extraModules, func(a *App) {
		inbound.Register(a.Deps)
		outbound.Register(a.Deps)
		node.Register(a.Deps)
		warp.Register(a.Deps)
		forward.Register(a.Deps)
	})
}
