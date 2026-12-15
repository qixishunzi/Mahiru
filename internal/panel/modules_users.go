package panel

import (
	"log/slog"

	"mahiru/internal/monitor"
	"mahiru/internal/traffic"
	"mahiru/internal/trafficmonitor"
	"mahiru/internal/user"
)

func init() {
	extraModules = append(extraModules, func(a *App) {
		user.Register(a.Deps)
		trafficmonitor.Register(a.Deps)
		ts := &traffic.Service{DB: a.DB, Bus: a.Bus}
		a.Hub.H.Traffic = ts.Ingest
		a.Hub.H.TrafficCommit = ts.IngestCommit
		a.Hub.H.Live = trafficmonitor.LiveRelay(a.DB, a.Bus)
		// an administrator is also a user: each has a linked user account
		if created, err := user.EnsureAdminUsers(a.DB); err != nil {
			slog.Error("linking administrators' user accounts", "err", err)
		} else if created {
			a.Bus.Publish("access.changed", nil)
		}
	})
}

func init() {
	extraModules = append(extraModules, func(a *App) { monitor.Register(a.Deps, LogRing) })
}
