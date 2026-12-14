// Package inbound manages real listening proxy services on core instances.
package inbound

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/cascade"
	"mahiru/internal/certificate"
	"mahiru/internal/core"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/nodespec"
	"mahiru/internal/portalloc"
	"mahiru/internal/protocol"
	"mahiru/internal/server"
	"mahiru/pkg/id"
	"mahiru/pkg/secret"
)

func secretOf(s string) secret.String { return secret.String(s) }

type module struct{ d *deps.Deps }

// Fields of the inbound resource.
var Fields = []crud.Field{
	{Name: "server_id", Type: crud.TRef, Ref: "servers", Required: true, List: true, Filter: true, Immutable: true, Group: "basic"},
	{Name: "core_instance_id", Type: crud.TRef, Ref: "core-instances", List: true, Filter: true, Group: "advanced"}, // empty: the server's Xray (auto)
	{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true, Group: "basic"},
	{Name: "tag", Type: crud.TString, List: true, ReadOnly: true},
	{Name: "protocol", Type: crud.TEnum, Enum: protocolIDs(), Required: true, List: true, Filter: true, Group: "protocol"},
	{Name: "listen", Type: crud.TString, Group: "listen"},
	{Name: "extra_listen", Type: crud.TTags, Group: "listen"},
	{Name: "port", Type: crud.TInt, Min: crud.I64(0), Max: crud.I64(65535), List: true, Sort: true, Group: "listen"},
	{Name: "transport", Type: crud.TJSON, Group: "transport"},
	{Name: "security", Type: crud.TJSON, Group: "security"},
	{Name: "settings", Type: crud.TJSON, Group: "protocol"},
	{Name: "reality_private_key", Type: crud.TSecret, Group: "security"},
	{Name: "ss_server_key", Type: crud.TSecret, Group: "protocol"},
	{Name: "sniffing", Type: crud.TBool, Group: "advanced"},
	{Name: "enabled", Type: crud.TBool, List: true, Filter: true, Group: "basic"},
	{Name: "allow_anonymous", Type: crud.TBool, Group: "advanced"},
	{Name: "source_acl", Type: crud.TJSON, Group: "advanced"},
	{Name: "internal", Type: crud.TBool, List: true, Filter: true, Group: "advanced"},
	{Name: "remark", Type: crud.TText, Group: "basic"},
}

func protocolIDs() []string {
	var out []string
	for _, p := range protocol.Get().Protocols {
		out = append(out, p.ID)
	}
	return out
}

// Register mounts inbound endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Inbound]{
		Name: "inbounds", Perm: "inbounds", Fields: Fields,
		Defaults: func(c *crud.Ctx, ib *model.Inbound) {
			ib.Enabled, ib.Sniffing = true, true
			ib.Transport = model.J(model.TransportSpec{Type: "raw"})
			ib.Security = model.J(model.SecuritySpec{Type: "none"})
			ib.Settings = model.J(map[string]any{})
		},
		Validate:     m.validate,
		AfterSave:    m.afterSave,
		References:   References,
		BeforeDelete: m.beforeDelete,
		Present: func(c *crud.Ctx, ib *model.Inbound) any {
			// expose the REALITY public key for convenience (derived, not secret)
			if ib.Security.V.Type == "reality" && ib.RealityPrivateKey.IsSet() {
				if pub, err := protocol.RealityPublicKey(ib.RealityPrivateKey.Plain()); err == nil {
					cp := *ib
					sec := cp.Security.V
					r := *sec.Reality
					r.PublicKey = pub
					sec.Reality = &r
					cp.Security = model.J(sec)
					return &cp
				}
			}
			return ib
		},
		Batch: map[string]func(c *crud.Ctx, ids []string, payload json.RawMessage) (any, error){
			"enable":  func(c *crud.Ctx, ids []string, _ json.RawMessage) (any, error) { return m.setEnabled(c, ids, true) },
			"disable": func(c *crud.Ctx, ids []string, _ json.RawMessage) (any, error) { return m.setEnabled(c, ids, false) },
		},
	})
	a := d.Admin
	a.POST("/inbounds/preview", auth.Perm("inbounds:read"), httpx.Handler(m.previewUnsaved))
	a.GET("/inbounds/:id/preview", auth.Perm("inbounds:read"), httpx.Handler(m.preview))
	a.POST("/inbounds/:id/clone", auth.Perm("inbounds:write"), httpx.Handler(m.clone))
	a.POST("/inbounds/allocate-port", auth.Perm("inbounds:write"), httpx.Handler(m.allocate))
	a.POST("/inbounds/auto-certificate", auth.Perm("inbounds:write"), httpx.Handler(m.autoCertificate))
	a.POST("/inbounds/reality-targets", auth.Perm("inbounds:write"), httpx.Handler(m.realityTargets))
	a.POST("/inbounds/generate-reality-keys", auth.Perm("inbounds:write"), httpx.Handler(func(c *gin.Context) error {
		priv, pub, err := protocol.RealityKeyPair()
		if err != nil {
			return err
		}
		httpx.OK(c, gin.H{"private_key": priv, "public_key": pub, "short_id": protocol.NewShortID()})
		return nil
	}))
	a.GET("/capabilities/protocols", func(c *gin.Context) { httpx.OK(c, protocol.Get()) })
}

func (m *module) setEnabled(c *crud.Ctx, ids []string, on bool) (any, error) {
	res := c.DB.Model(&model.Inbound{}).Where("id IN ?", ids).Update("enabled", on)
	audit.Record(c.Context(), c.DB, audit.Entry{Action: "inbounds.batch_enable", ResourceType: "inbounds", Summary: fmt.Sprintf("%s %d 个入站", map[bool]string{true: "启用", false: "停用"}[on], len(ids))})
	m.d.Desired.InvalidateAll()
	return gin.H{"updated": res.RowsAffected}, res.Error
}

// prepare fills generated values (tag, port, keys) and validates.
func (m *module) validate(c *crud.Ctx, ib *model.Inbound, old *model.Inbound) error {
	if ib.CoreInstanceID == "" && ib.ServerID != "" {
		x, err := server.EnsureXray(c.DB, ib.ServerID)
		if err != nil {
			return err
		}
		ib.CoreInstanceID = x.ID
	}
	var ci model.CoreInstance
	if err := c.DB.Where("id = ?", ib.CoreInstanceID).Take(&ci).Error; err != nil {
		return httpx.InvalidField("core_instance_id", "core instance not found")
	}
	if ci.ServerID != ib.ServerID {
		return httpx.InvalidField("core_instance_id", "core instance belongs to another server")
	}
	var srv model.Server
	if err := c.DB.Where("id = ?", ib.ServerID).Take(&srv).Error; err != nil {
		return httpx.InvalidField("server_id", "server not found")
	}
	if ib.Tag == "" {
		ib.Tag = "in-" + strings.ToLower(id.Token(5))
	}
	if ib.Settings.V == nil {
		ib.Settings = model.J(map[string]any{})
	}
	sec := ib.Security.V
	if sec.Type == "" {
		sec.Type = "none"
	}
	if sec.Type == "reality" {
		if !ib.RealityPrivateKey.IsSet() {
			priv, _, err := protocol.RealityKeyPair()
			if err != nil {
				return err
			}
			ib.RealityPrivateKey = secretOf(priv)
		} else if _, err := protocol.RealityPublicKey(ib.RealityPrivateKey.Plain()); err != nil {
			return httpx.InvalidField("reality_private_key", "invalid X25519 private key")
		}
		if sec.Reality != nil && len(sec.Reality.ShortIDs) == 0 {
			sec.Reality.ShortIDs = []string{protocol.NewShortID()}
		}
		if sec.Reality != nil {
			sec.Reality.PublicKey = "" // derived at read time
			if sec.Reality.Guard == nil {
				on := true // stored explicitly so forms show the switch as it is
				sec.Reality.Guard = &on
			}
		}
	}
	ib.Security = model.J(sec)
	if ib.Protocol == "shadowsocks" {
		method, _ := ib.Settings.V["method"].(string)
		if protocol.SS2022KeyLen(method) > 0 {
			if !ib.SSServerKey.IsSet() || (old != nil && oldMethod(old) != method) {
				k, err := protocol.NewSS2022ServerKey(method)
				if err != nil {
					return err
				}
				ib.SSServerKey = secretOf(k)
			}
		}
	}
	sec.PinnedCertSHA256 = ""
	if sec.Type == "tls" && sec.CertificateID != "" {
		var cert model.Certificate
		if err := c.DB.Where("id = ?", sec.CertificateID).Take(&cert).Error; err != nil {
			return httpx.InvalidField("security.certificate_id", "certificate not found")
		}
		// clients cannot verify a self-signed certificate: they pin it
		if cert.Source == "self_signed" {
			sec.PinnedCertSHA256 = certificate.PinSHA256(cert.CertPEM)
		}
	}
	ib.Security = model.J(sec)
	capb := srv.Capabilities.V.Cores[ci.Kind]
	probs := protocol.ValidateInbound(protocol.InboundCheck{Core: ci.Kind, CoreVersion: capb.Version, Protocol: ib.Protocol, Loopback: loopbackOnly(ib),
		Transport: ib.Transport.V, Security: ib.Security.V, Settings: ib.Settings.V, AllowAnonymous: ib.AllowAnonymous,
		SourceACL: ib.SourceACL.V, HasRealityKey: ib.RealityPrivateKey.IsSet(), Internal: ib.Internal})
	if len(probs) > 0 {
		var fe []httpx.FieldError
		for _, p := range probs {
			fe = append(fe, httpx.FieldError{Field: p.Field, Message: p.Message})
		}
		return httpx.Invalid(fe...)
	}
	network := protocol.ListenNetwork(ib.Protocol, ib.Transport.V.Type)
	if ib.Port == 0 {
		p, err := portalloc.Allocate(c.DB, &srv, network, 1)
		if err != nil {
			return httpx.InvalidField("port", err.Error())
		}
		ib.Port = p
	}
	exclude := ""
	if old != nil {
		exclude = old.ID
	}
	usage, err := portalloc.Load(c.DB, ib.ServerID, "inbound", exclude)
	if err != nil {
		return err
	}
	if cf := usage.Conflicts(network, ib.Port, 1); len(cf) > 0 {
		return httpx.InvalidField("port", "port conflicts with "+portalloc.Describe(cf))
	}
	if ph, _ := ib.Settings.V["port_hopping"].(string); ph != "" {
		lo, hi, _ := protocol.ParsePortRange(ph)
		if cf := usage.Conflicts("udp", lo, hi-lo+1); len(cf) > 0 {
			return httpx.InvalidField("settings.port_hopping", "port range conflicts with "+portalloc.Describe(cf))
		}
	}
	// static compile check with a probe user: rejects anything the core adapter cannot express
	if _, err := m.compileOne(c.DB, ib, &ci); err != nil {
		return httpx.Wrap(400, "validation_failed", err.Error(), nil)
	}
	return nil
}

func oldMethod(ib *model.Inbound) string { s, _ := ib.Settings.V["method"].(string); return s }

func (m *module) compileOne(db *gorm.DB, ib *model.Inbound, ci *model.CoreInstance) (*core.Output, error) {
	ad, err := core.Get(ci.Kind)
	if err != nil {
		return nil, err
	}
	ii := core.InboundInput{Inbound: *ib, RealityPrivateKey: ib.RealityPrivateKey.Plain(), SSServerKey: ib.SSServerKey.Plain(),
		CertPath: "/probe/fullchain.pem", KeyPath: "/probe/privkey.pem"}
	method, _ := ib.Settings.V["method"].(string)
	cred := protocol.DeriveCredential(ib.Protocol, method, "u.preview.user", "00000000-0000-4000-8000-000000000000", protocol.NewSecret())
	ii.Users = []core.UserCred{{Identity: "u.preview.user", UUID: cred.UUID, Password: cred.Password, Username: cred.Username}}
	return ad.Compile(&core.CompileInput{Instance: *ci, Inbounds: []core.InboundInput{ii},
		Outbounds: []core.OutboundInput{{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock}}, FinalTag: "direct"})
}

func (m *module) afterSave(c *crud.Ctx, tx *gorm.DB, ib *model.Inbound, old *model.Inbound) error {
	if old != nil || ib.Internal {
		return nil
	}
	// a new public inbound gets a direct logical node so it can be offered immediately
	n := &model.Node{Name: ib.Name, Type: model.NodeDirect, ServerID: &ib.ServerID, InboundID: &ib.ID, Enabled: true, Visible: true,
		BillingPoint: true, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1, Health: "unknown"}
	var srv model.Server
	if tx.Where("id = ?", ib.ServerID).Take(&srv).Error == nil {
		n.Region, n.CountryCode = srv.Region, srv.CountryCode
	}
	return tx.Create(n).Error
}

// References lists objects depending on an inbound.
func References(db *gorm.DB, id string) ([]httpx.Reference, error) {
	// the inbound's nodes go with it; what is built on them, or a landing
	// outbound using the inbound, blocks
	var nodes []model.Node
	if err := db.Where("inbound_id = ?", id).Find(&nodes).Error; err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, n := range nodes {
		skip[n.ID] = true
	}
	var out []httpx.Reference
	for _, n := range nodes {
		refs, err := cascade.NodeBlockersErr(db, n.ID, skip)
		if err != nil {
			return nil, err
		}
		out = append(out, refs...)
	}
	var outs []model.Outbound
	if err := db.Where("landing_inbound_id = ?", id).Limit(20).Find(&outs).Error; err != nil {
		return nil, err
	}
	for _, o := range outs {
		out = append(out, httpx.Reference{Type: "outbounds", ID: o.ID, Name: o.Name})
	}
	return out, nil
}

func (m *module) beforeDelete(c *crud.Ctx, tx *gorm.DB, ib *model.Inbound) error {
	var nodes []model.Node
	if err := tx.Where("inbound_id = ?", ib.ID).Find(&nodes).Error; err != nil {
		return err
	}
	for i := range nodes {
		servers, err := cascade.DeleteNode(tx, &nodes[i])
		if err != nil {
			return err
		}
		m.d.Desired.Invalidate(servers...)
	}
	return cascade.DeleteInbound(tx, ib)
}

func (m *module) previewUnsaved(c *gin.Context) error {
	var ib model.Inbound
	if err := httpx.Bind(c, &ib); err != nil {
		return err
	}
	var ci model.CoreInstance
	switch {
	case ib.CoreInstanceID != "":
		if err := m.d.DB.Where("id = ?", ib.CoreInstanceID).Take(&ci).Error; err != nil {
			return httpx.InvalidField("core_instance_id", "core instance not found")
		}
	case ib.ServerID != "":
		// the server's embedded Xray; previews never create it
		if err := m.d.DB.Where("server_id = ?", ib.ServerID).Order("created_at").Take(&ci).Error; err != nil {
			ci = model.CoreInstance{ServerID: ib.ServerID, Name: "xray", Kind: "xray", LogLevel: "warning", Enabled: true}
		}
	default:
		return httpx.InvalidField("server_id", "is required")
	}
	if ib.Tag == "" {
		ib.Tag = "in-preview"
	}
	if ib.Security.V.Type == "reality" && !ib.RealityPrivateKey.IsSet() {
		priv, _, _ := protocol.RealityKeyPair()
		ib.RealityPrivateKey = secretOf(priv)
	}
	if method, _ := ib.Settings.V["method"].(string); protocol.SS2022KeyLen(method) > 0 && !ib.SSServerKey.IsSet() {
		k, _ := protocol.NewSS2022ServerKey(method)
		ib.SSServerKey = secretOf(k)
	}
	return m.respondPreview(c, &ib, &ci)
}

func (m *module) preview(c *gin.Context) error {
	var ib model.Inbound
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&ib).Error; err != nil {
		return err
	}
	var ci model.CoreInstance
	if err := m.d.DB.Where("id = ?", ib.CoreInstanceID).Take(&ci).Error; err != nil {
		return err
	}
	return m.respondPreview(c, &ib, &ci)
}

func (m *module) respondPreview(c *gin.Context, ib *model.Inbound, ci *model.CoreInstance) error {
	out, err := m.compileOne(m.d.DB, ib, ci)
	if err != nil {
		return httpx.Wrap(400, "validation_failed", err.Error(), nil)
	}
	var cfg map[string]any
	json.Unmarshal(out.Config, &cfg)
	httpx.OK(c, gin.H{"core": ci.Kind, "config": desired.Redact(cfg), "listen": out.Listen})
	return nil
}

func (m *module) clone(c *gin.Context) error {
	var ib model.Inbound
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&ib).Error; err != nil {
		return err
	}
	var srv model.Server
	if err := m.d.DB.Where("id = ?", ib.ServerID).Take(&srv).Error; err != nil {
		return err
	}
	p, err := portalloc.Allocate(m.d.DB, &srv, protocol.ListenNetwork(ib.Protocol, ib.Transport.V.Type), 1)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	cp := ib
	cp.ID, cp.Tag, cp.Port, cp.Name = "", "in-"+strings.ToLower(id.Token(5)), p, ib.Name+" copy"
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&cp).Error; err != nil {
			return err
		}
		return m.afterSave(nil, tx, &cp, nil)
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "inbounds.clone", ResourceType: "inbounds", ResourceID: cp.ID, Summary: "复制自 " + ib.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.Invalidate(ib.ServerID)
	httpx.Created(c, cp)
	return nil
}

func (m *module) allocate(c *gin.Context) error {
	var in struct {
		ServerID string `json:"server_id"`
		Network  string `json:"network"`
		Count    int    `json:"count"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var srv model.Server
	if err := m.d.DB.Where("id = ?", in.ServerID).Take(&srv).Error; err != nil {
		return httpx.InvalidField("server_id", "server not found")
	}
	if in.Network == "" {
		in.Network = "tcp"
	}
	p, err := portalloc.Allocate(m.d.DB, &srv, in.Network, in.Count)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	httpx.OK(c, gin.H{"port": p})
	return nil
}

// autoCertificate returns a certificate for a TLS inbound on a server with no
// certificate chosen (quick node creation): a valid trusted certificate that
// covers the server's public address, else the server's earlier automatic
// self-signed one, else a new self-signed one (10 years). Clients pin
// self-signed certificates through the node's share link and subscription.
func (m *module) autoCertificate(c *gin.Context) error {
	var in struct {
		ServerID string `json:"server_id"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var srv model.Server
	if err := m.d.DB.Where("id = ?", in.ServerID).Take(&srv).Error; err != nil {
		return httpx.InvalidField("server_id", "server not found")
	}
	addr := nodespec.ServerAddress(&srv)
	if addr == "" {
		return httpx.InvalidField("server_id", "the server has no public address yet")
	}
	var certs []model.Certificate
	if err := m.d.DB.Where("status IN ?", []string{"valid", "expiring"}).Order("not_after desc").Find(&certs).Error; err != nil {
		return err
	}
	soon := time.Now().Add(7 * 24 * time.Hour)
	var reuse *model.Certificate
	for i := range certs {
		ct := &certs[i]
		if ct.NotAfter == nil || ct.NotAfter.Before(soon) || !covers(ct.Domains.V, addr) {
			continue
		}
		if ct.Source != "self_signed" {
			httpx.OK(c, gin.H{"certificate_id": ct.ID, "name": ct.Name, "self_signed": false, "created": false})
			return nil
		}
		if reuse == nil {
			reuse = ct
		}
	}
	if reuse != nil {
		httpx.OK(c, gin.H{"certificate_id": reuse.ID, "name": reuse.Name, "self_signed": true, "created": false})
		return nil
	}
	ct, err := certificate.NewSelfSigned(srv.Name+" · "+addr+"（自签名）", []string{addr}, 3650)
	if err != nil {
		return err
	}
	err = certificate.SaveSelfSigned(m.d.DB, ct)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "certificates.self_signed", ResourceType: "certificates", ResourceID: ct.ID,
		Summary: "自动生成证书：" + srv.Name, Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"certificate_id": ct.ID, "name": ct.Name, "self_signed": true, "created": true})
	return nil
}

// covers reports whether a certificate's names include host ("*.a.b" covers
// one label below a.b; IP addresses must match exactly).
func covers(names []string, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	isIP := net.ParseIP(host) != nil
	for _, n := range names {
		n = strings.ToLower(strings.TrimSuffix(n, "."))
		if n == host {
			return true
		}
		if !isIP && strings.HasPrefix(n, "*.") {
			if i := strings.IndexByte(host, '.'); i > 0 && host[i+1:] == n[2:] {
				return true
			}
		}
	}
	return false
}

// loopbackOnly reports whether an inbound listens only on the loopback address
// (it is reached through a TLS-terminating front on the same machine).
func loopbackOnly(ib *model.Inbound) bool {
	if len(ib.ExtraListen.V) > 0 {
		return false
	}
	ip := net.ParseIP(strings.Trim(ib.Listen, "[]"))
	return ip != nil && ip.IsLoopback()
}
