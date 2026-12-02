package panel

import (
	"mahiru/internal/subscription"
	"mahiru/internal/telegram"
	"mahiru/internal/usercenter"
)

func init() {
	extraModules = append(extraModules, func(a *App) {
		s := subscription.Register(a.Deps)
		usercenter.Register(a.Deps, s)
		telegram.Register(a.Deps, s)
	})
}
