package panel

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/admin"
	"mahiru/internal/agentaddr"
	"mahiru/internal/agenthub"
	"mahiru/internal/branding"
	"mahiru/internal/captcha"
	"mahiru/internal/desired"
	"mahiru/internal/geodata"
	"mahiru/internal/hostguard"
	"mahiru/internal/realip"
	"mahiru/internal/server"
)

// registerModules mounts every domain module. Order matters only for modules
// that subscribe to events published by others during startup.
func (a *App) registerModules() {
	d := a.Deps
	// agent hub + desired state
	a.Hub = agenthub.New(a.DB, a.Bus)
	a.Hub.OfflineAfter = a.Cfg.Agent.OfflineAfter
	a.Hub.TransportOK = func(c *gin.Context) bool {
		// the connection itself (not the visitor a proxy names) decides
		if realip.HTTPS(c) {
			return true
		}
		if ip := realip.Peer(c); ip != nil && ip.IsLoopback() {
			return true
		}
		return a.Settings.Site().AllowInsecureAgent
	}
	a.Desired = desired.New(a.DB, a.Settings)
	a.Desired.Pusher = a.Hub
	a.Desired.Watch(a.Bus)
	a.Hub.H = agenthub.Handlers{
		Latest: a.Desired.Latest,
		Access: func(serverID string) (*agentproto.Access, error) {
			b, _, err := a.Desired.Build(context.Background(), serverID)
			if err != nil {
				return nil, err
			}
			return &b.Access, nil
		},
		Rebuild: func(serverID string) { a.Desired.Invalidate(serverID) },
	}
	d.Hub, d.Desired = a.Hub, a.Desired
	d.Background = a.OnBackground
	a.Hub.Register(a.Engine)
	geo := geodata.New(filepath.Join(a.Cfg.DataDir, "geodata"), a.Cfg.Agent.GeoDataURL)
	d.Geo = geo
	a.OnBackground(func(ctx context.Context) {
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				geo.RefreshStale()
			}
		}
	})
	a.Hub.MountRegistration(a.Engine, agenthub.RegisterOptions{BinaryDir: a.Cfg.Agent.BinaryDir, Geo: geo, PanelURL: func() string {
		s := a.Settings.Site()
		if s.AgentURL != "" {
			return s.AgentURL
		}
		if s.PublicURL != "" {
			return s.PublicURL
		}
		return "http://" + strings.TrimPrefix(a.Cfg.Listen, ":")
	}})
	a.OnBackground(a.Hub.MonitorOffline)
	a.OnBackground(a.RealIP.RefreshCloudflare)
	a.OnBackground(a.Hub.MonitorTasks)
	a.OnBackground(func(ctx context.Context) {
		// initial reconciliation and periodic budget refresh for online agents
		a.Desired.InvalidateAll()
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.Desired.InvalidateAll()
			}
		}
	})

	a.registerCoreRoutes()
	admin.Register(d)
	server.Register(d)
	agentaddr.Register(d)
	captcha.Register(d)
	hostguard.Register(d)
	branding.Register(d)
	for _, fn := range extraModules {
		fn(a)
	}
}

// extraModules are registered by other files of this package.
var extraModules []func(a *App)
