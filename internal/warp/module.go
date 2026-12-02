package warp

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/outbound"
	"mahiru/internal/protocol"
	"mahiru/pkg/secret"
)

// Tag is the WARP outbound's tag on every server.
const Tag = "warp"

type module struct {
	d   *deps.Deps
	api *client
}

// Register mounts the WARP endpoints under a server.
func Register(d *deps.Deps) {
	m := &module{d: d, api: newClient()}
	a := d.Admin
	a.GET("/servers/:id/warp", auth.Perm("outbounds:read"), httpx.Handler(m.status))
	a.POST("/servers/:id/warp", auth.Perm("outbounds:write"), httpx.Handler(m.install))
	a.PUT("/servers/:id/warp/license", auth.Perm("outbounds:write"), httpx.Handler(m.license))
	a.DELETE("/servers/:id/warp", auth.Perm("outbounds:write"), httpx.Handler(m.uninstall))
}

// Status is a server's WARP state.
type Status struct {
	Installed   bool   `json:"installed"`
	OutboundID  string `json:"outbound_id,omitempty"`
	AccountType string `json:"account_type,omitempty"`
	Plus        bool   `json:"plus"`
}

func (m *module) account(serverID string) (*model.WarpAccount, error) {
	var w model.WarpAccount
	err := m.d.DB.Where("server_id = ?", serverID).Take(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &w, err
}

func statusOf(w *model.WarpAccount) Status {
	if w == nil {
		return Status{}
	}
	return Status{Installed: true, OutboundID: w.OutboundID, AccountType: w.AccountType, Plus: w.AccountType == "unlimited" || w.License.IsSet()}
}

func (m *module) status(c *gin.Context) error {
	w, err := m.account(c.Param("id"))
	if err != nil {
		return err
	}
	httpx.OK(c, statusOf(w))
	return nil
}

func (m *module) install(c *gin.Context) error {
	var srv model.Server
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&srv).Error; err != nil {
		return err
	}
	if w, err := m.account(srv.ID); err != nil {
		return err
	} else if w != nil {
		return httpx.Conflict("WARP is already installed on this server")
	}
	var n int64
	m.d.DB.Model(&model.Outbound{}).Where("server_id = ? AND tag = ?", srv.ID, Tag).Count(&n)
	if n > 0 {
		return httpx.Conflict(`this server already has an outbound tagged "warp"`)
	}
	priv, pub, err := protocol.WireGuardKeyPair()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
	defer cancel()
	reg, err := m.api.register(ctx, pub)
	if err != nil {
		return httpx.Wrap(502, "warp_register_failed", err.Error(), err)
	}
	ob, acc := outboundFor(srv.ID, priv, reg), &model.WarpAccount{ServerID: srv.ID, AccountID: reg.ID, Token: secret.String(reg.Token), AccountType: reg.AccountType}
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(ob).Error; err != nil {
			return err
		}
		acc.OutboundID = ob.ID
		return tx.Create(acc).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "warp.install", ResourceType: "servers", ResourceID: srv.ID, Summary: "安装 Cloudflare WARP：" + srv.Name, Err: err})
	if err != nil {
		// compensation: do not leave an account behind that nothing refers to
		if derr := m.api.deregister(context.Background(), reg.ID, reg.Token); derr != nil {
			slog.Warn("WARP account left registered after a failed install", "server_id", srv.ID, "err", derr)
		}
		return err
	}
	m.d.Desired.Invalidate(srv.ID)
	httpx.Created(c, statusOf(acc))
	return nil
}

// outboundFor builds the server's WARP WireGuard outbound.
func outboundFor(serverID, privateKey string, r *Registration) *model.Outbound {
	addr := []string{r.AddrV4 + "/32"}
	if r.AddrV6 != "" {
		addr = append(addr, r.AddrV6+"/128")
	}
	sid := serverID
	return &model.Outbound{
		ServerID: &sid, Name: "Cloudflare WARP", Tag: Tag, Kind: model.OutboundWG, Enabled: true,
		// IPv4 first: WARP's IPv6 is the usual reason to want it, but IPv4 always works
		DomainStrategy: "prefer_ipv4",
		Proxy: secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "wireguard", Server: r.Endpoint, Port: 2408, UDP: true,
			WireGuard: &model.WireGuardSpec{PrivateKey: privateKey, PeerPublicKey: r.PeerPublicKey, Address: addr,
				AllowedIPs: []string{"0.0.0.0/0", "::/0"}, MTU: 1280, Reserved: r.Reserved}}},
		Remark: "由 Cloudflare WARP 一键安装创建",
	}
}

func (m *module) license(c *gin.Context) error {
	var in struct {
		License string `json:"license"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	in.License = strings.TrimSpace(in.License)
	if len(in.License) < 8 || len(in.License) > 64 {
		return httpx.InvalidField("license", "enter the WARP+ key")
	}
	w, err := m.account(c.Param("id"))
	if err != nil {
		return err
	}
	if w == nil {
		return httpx.BadRequest("WARP is not installed on this server")
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
	defer cancel()
	typ, err := m.api.setLicense(ctx, w.AccountID, w.Token.Plain(), in.License)
	if err == nil {
		err = m.d.DB.Model(w).Updates(map[string]any{"license": secret.String(in.License), "account_type": typ}).Error
		w.License, w.AccountType = secret.String(in.License), typ
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "warp.license", ResourceType: "servers", ResourceID: w.ServerID, Summary: "设置 WARP+ 密钥", Err: err})
	if err != nil {
		return httpx.Wrap(502, "warp_license_failed", err.Error(), err)
	}
	httpx.OK(c, statusOf(w))
	return nil
}

func (m *module) uninstall(c *gin.Context) error {
	w, err := m.account(c.Param("id"))
	if err != nil {
		return err
	}
	if w == nil {
		httpx.NoContent(c)
		return nil
	}
	refs, err := outbound.References(m.d.DB, w.OutboundID)
	if err != nil {
		return err
	}
	if len(refs) > 0 {
		return httpx.InUse("the WARP outbound is still used; remove these first", refs)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	if derr := m.api.deregister(ctx, w.AccountID, w.Token.Plain()); derr != nil {
		// the local removal goes ahead: an orphaned free account costs nothing
		slog.Warn("WARP account not deregistered", "server_id", w.ServerID, "err", derr)
	}
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", w.OutboundID).Delete(&model.Outbound{}).Error; err != nil {
			return err
		}
		return tx.Delete(w).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "warp.uninstall", ResourceType: "servers", ResourceID: w.ServerID, Summary: "卸载 Cloudflare WARP", Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.Invalidate(w.ServerID)
	httpx.NoContent(c)
	return nil
}
