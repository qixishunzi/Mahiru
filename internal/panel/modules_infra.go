package panel

import (
	"mahiru/internal/certificate"
	"mahiru/internal/dns"
	"mahiru/internal/network"
)

func init() {
	extraModules = append(extraModules, func(a *App) {
		network.Register(a.Deps)
		certificate.Register(a.Deps)
		dns.Register(a.Deps)
	})
}
