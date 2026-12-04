package agentaddr

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/httpx"
)

// 已配置外部反代: the panel was installed without a domain and a reverse
// proxy was set up afterwards; its address becomes the panel address.

func (m *module) proxyInfo(c *gin.Context) error {
	httpx.OK(c, gin.H{"public_url": m.d.Settings.Site().PublicURL, "target": "http://127.0.0.1:" + panelPort(m.d.Cfg.Listen)})
	return nil
}

func (m *module) proxyApply(c *gin.Context) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	base, _, err := Normalize(in.URL)
	if err != nil {
		return httpx.InvalidField("url", err.Error())
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	if err := m.reaches(ctx, base); err != nil {
		return httpx.Wrap(422, "unreachable", err.Error(), nil)
	}
	site := m.d.Settings.Site()
	old := site.PublicURL
	site.PublicURL = base
	err = m.d.Settings.SetSite(site)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "settings.panel_proxy", ResourceType: "settings", ResourceID: "site",
		Summary: "面板地址 " + old + " → " + base, RequestID: httpx.RequestID(c), Err: err})
	if err != nil {
		return err
	}
	m.d.Bus.Publish("settings.site", site)
	httpx.OK(c, gin.H{"public_url": base})
	return nil
}

func registerProxy(m *module) {
	a := m.d.Admin
	a.GET("/panel-proxy", auth.Perm("settings:read"), httpx.Handler(m.proxyInfo))
	a.POST("/panel-proxy", auth.Perm("settings:write"), httpx.Handler(m.proxyApply))
}
