// Package usercenter is the end-user API (/api/v1/user). Every handler is
// scoped to the authenticated user; advanced self-service features require
// permissions granted by an active plan and stay within plan quotas.
package usercenter

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/avatar"
	"mahiru/internal/deps"
	"mahiru/internal/forward"
	"mahiru/internal/hostguard"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/routingapi"
	"mahiru/internal/subscription"
	"mahiru/internal/subscription/format"
	"mahiru/internal/user"
	"mahiru/pkg/ratelimit"
)

type module struct {
	d   *deps.Deps
	sub *subscription.Service
}

// Register mounts user-center endpoints.
func Register(d *deps.Deps, sub *subscription.Service) {
	m := &module{d: d, sub: sub}
	pub := d.Public.Group("/user/auth")
	pub.POST("/login", httpx.Handler(m.login))
	pub.GET("/invites/:token", httpx.Handler(m.invite))
	pub.POST("/invites/:token", httpx.Handler(m.acceptInvite))
	u := d.User
	u.POST("/auth/logout", httpx.Handler(m.logout))
	u.GET("/me", httpx.Handler(m.me))
	u.GET("/avatar", httpx.Handler(m.avatarGet))
	u.POST("/avatar", httpx.Handler(m.avatarUpload))
	u.POST("/avatar-url", httpx.Handler(m.avatarFromURL))
	u.DELETE("/avatar", httpx.Handler(m.avatarReset))
	u.POST("/password", httpx.Handler(m.password))
	u.GET("/entitlements", httpx.Handler(m.entitlements))
	u.GET("/nodes", httpx.Handler(m.nodes))
	u.GET("/subscriptions", httpx.Handler(m.subscriptions))
	u.POST("/subscriptions", httpx.Handler(m.createSubscription))
	u.PATCH("/subscriptions/:id", httpx.Handler(m.renameSubscription))
	u.DELETE("/subscriptions/:id", httpx.Handler(m.deleteSubscription))
	u.POST("/subscriptions/:id/reset", httpx.Handler(m.resetSubscription))
	u.PUT("/subscriptions/:id/templates", httpx.Handler(m.setSubscriptionTemplates))
	gc, pc, dc, gg, pg := m.sub.ConfigHandlers(func(c *gin.Context) (*model.Subscription, error) {
		return m.sub.UserSub(auth.FromGin(c).ID, c.Param("id"))
	})
	u.GET("/subscriptions/:id/config", gc)
	u.PUT("/subscriptions/:id/config", pc)
	u.DELETE("/subscriptions/:id/config", dc)
	u.GET("/subscriptions/:id/groups", gg)
	u.PUT("/subscriptions/:id/groups", pg)
	u.GET("/templates", httpx.Handler(m.listTemplates))
	u.POST("/templates", httpx.Handler(m.createTemplate))
	u.POST("/templates/preview", httpx.Handler(m.previewTemplate))
	u.GET("/templates/:id", httpx.Handler(m.getTemplate))
	u.PUT("/templates/:id", httpx.Handler(m.updateTemplate))
	u.DELETE("/templates/:id", httpx.Handler(m.deleteTemplate))
	u.GET("/traffic/series", httpx.Handler(m.traffic))
	u.GET("/traffic/ips", httpx.Handler(m.trafficIPs))
	u.GET("/announcements", httpx.Handler(m.announcements))
	u.POST("/announcements/read", httpx.Handler(m.readAnnouncements))
	u.POST("/telegram/bind-code", httpx.Handler(m.bindCode))
	u.GET("/permissions", httpx.Handler(m.permissions))
	u.GET("/forward-servers", httpx.Handler(m.forwardServers))
	u.GET("/forward-rules", httpx.Handler(m.listForwards))
	u.POST("/forward-rules", httpx.Handler(m.createForward))
	u.DELETE("/forward-rules/:id", httpx.Handler(m.deleteForward))
	u.GET("/exit-bindings", httpx.Handler(m.listExits))
	u.POST("/exit-bindings", httpx.Handler(m.createExit))
	u.DELETE("/exit-bindings/:id", httpx.Handler(m.deleteExit))
	u.GET("/external-nodes", httpx.Handler(m.listExternal))
	u.POST("/external-nodes", httpx.Handler(m.importExternal))
	u.DELETE("/external-nodes/:id", httpx.Handler(m.deleteExternal))
}

func (m *module) login(c *gin.Context) error {
	var in auth.LoginInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	u, sess, tok, err := m.d.Auth.LoginUser(c, in)
	if err != nil {
		return err
	}
	m.d.Auth.SetSessionCookie(c, auth.UserCookie, tok, m.d.Auth.UserTTL)
	httpx.OK(c, gin.H{"user": u.Self(), "csrf_token": sess.CSRFToken, "traffic_monitor": m.monitored(u.ID)})
	return nil
}

// inviteLimiter slows down guessing of invite tokens (per client IP).
var inviteLimiter = ratelimit.NewKeyed(20, 10)

// invite tells the sign-up page whether an invite link can still be used.
func (m *module) invite(c *gin.Context) error {
	if !inviteLimiter.Allow(c.ClientIP()) {
		return httpx.RateLimited()
	}
	iv, err := user.FindInvite(m.d.DB, c.Param("token"), time.Now())
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"expires_at": iv.ExpiresAt, "site_name": m.d.Settings.Site().Name})
	return nil
}

// acceptInvite creates the invited user with the name, email and password
// they chose; the link cannot be used again.
func (m *module) acceptInvite(c *gin.Context) error {
	if !inviteLimiter.Allow(c.ClientIP()) {
		return httpx.RateLimited()
	}
	if err := auth.RequireJSON(c); err != nil {
		return err
	}
	var in struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	created, err := user.AcceptInvite(m.d.DB, c.Param("token"), in.Username, in.Email, in.Password)
	ctx := auth.WithPrincipal(c.Request.Context(), &auth.Principal{Kind: auth.KindUser, Name: in.Username, IP: c.ClientIP()})
	audit.Record(ctx, m.d.DB, audit.Entry{Action: "users.register", ResourceType: "users", Summary: in.Username + "（邀请注册）", Err: err})
	if err != nil {
		return err
	}
	if m.d.Bus != nil {
		m.d.Bus.Publish(user.EventUserCreated, map[string]any{"user_id": created.ID})
	}
	resp := gin.H{
		"id":        created.ID,
		"username":  created.Username,
		"user":      created.Self(),
		"logged_in": false,
	}
	usersAllowed := true
	if m.d.Settings != nil {
		_, usersAllowed = hostguard.LoginKinds(m.d.Settings.Site(), c.Request.Host)
	}
	if usersAllowed && m.d.Auth != nil {
		if sess, tok, err := m.d.Auth.CreateUserSession(c, created, "invite"); err == nil {
			m.d.Auth.SetSessionCookie(c, auth.UserCookie, tok, m.d.Auth.UserTTL)
			resp["user"] = created.Self()
			resp["csrf_token"] = sess.CSRFToken
			resp["traffic_monitor"] = m.monitored(created.ID)
			resp["logged_in"] = true
		}
	}
	httpx.Created(c, resp)
	return nil
}

func (m *module) logout(c *gin.Context) error {
	p := auth.FromGin(c)
	_ = m.d.Auth.Logout(p.SessionID)
	m.d.Auth.ClearSessionCookie(c, auth.UserCookie)
	httpx.NoContent(c)
	return nil
}

func (m *module) me(c *gin.Context) error {
	p := auth.FromGin(c)
	var u model.User
	if err := m.d.DB.Where("id = ?", p.ID).Take(&u).Error; err != nil {
		return err
	}
	httpx.OK(c, gin.H{"user": u.Self(), "csrf_token": p.CSRF, "traffic_monitor": m.monitored(u.ID)})
	return nil
}

func (m *module) avatarGet(c *gin.Context) error {
	return avatar.Serve(c, m.d.DB, auth.KindUser, auth.FromGin(c).ID)
}

func (m *module) avatarUpload(c *gin.Context) error {
	return avatar.Upload(c, m.d.DB, auth.KindUser, auth.FromGin(c).ID)
}

func (m *module) avatarFromURL(c *gin.Context) error {
	return avatar.FromURL(c, m.d.DB, auth.KindUser, auth.FromGin(c).ID)
}

func (m *module) avatarReset(c *gin.Context) error {
	return avatar.Reset(c, m.d.DB, auth.KindUser, auth.FromGin(c).ID)
}

// monitored tells whether traffic monitoring is on for a server where this
// user authenticates (the landing server of each of their nodes), so the
// user center can say so. Off when the notice is disabled in settings.
func (m *module) monitored(userID string) bool {
	if m.d.Settings == nil {
		return false
	}
	return access.UserMonitored(m.d.DB, m.d.Settings.Site().MonitorNotice, userID, time.Now().UTC())
}

func (m *module) password(c *gin.Context) error {
	p := auth.FromGin(c)
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var u model.User
	if err := m.d.DB.Where("id = ?", p.ID).Take(&u).Error; err != nil {
		return err
	}
	if _, err := auth.VerifyPassword(u.PasswordHash, in.Current); err != nil {
		return httpx.InvalidField("current_password", "incorrect password")
	}
	if err := auth.ValidatePasswordPolicy(in.New); err != nil {
		return httpx.InvalidField("new_password", err.Error())
	}
	h, err := auth.HashPassword(in.New)
	if err != nil {
		return err
	}
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&u).Update("password_hash", h).Error; err != nil {
			return err
		}
		// revoke other sessions
		return tx.Where("subject_kind = ? AND subject_id = ? AND id <> ?", auth.KindUser, u.ID, p.SessionID).Delete(&model.Session{}).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{
		Action:       "user.password_change",
		ResourceType: "users",
		ResourceID:   u.ID,
		Summary:      u.Username,
		RequestID:    httpx.RequestID(c),
		Err:          err,
	})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) entitlements(c *gin.Context) error {
	v, err := selfEntitlements(m.d.DB, auth.FromGin(c).ID)
	if err != nil {
		return err
	}
	httpx.OK(c, v)
	return nil
}

func (m *module) nodes(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	snap, err := access.LoadForUser(m.d.DB, uid, time.Now().UTC())
	if err != nil {
		return err
	}
	type row struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Region      string   `json:"region"`
		CountryCode string   `json:"country_code"`
		Protocol    string   `json:"protocol"`
		Health      string   `json:"health"`
		LatencyMs   int      `json:"latency_ms"`
		Tags        []string `json:"tags"`
		Maintenance bool     `json:"maintenance"`
		Type        string   `json:"type"`
	}
	grants := snap.UserNodes(uid)
	// external nodes have no inbound: their protocol is the external node's
	extIDs := []string{}
	extSeen := map[string]bool{}
	for nid := range grants {
		n := snap.Nodes[nid]
		if n != nil && n.Visible && n.Type == model.NodeExternal {
			if eid := model.Deref(n.ExternalNodeID); eid != "" && !extSeen[eid] {
				extSeen[eid] = true
				extIDs = append(extIDs, eid)
			}
		}
	}
	extProto := map[string]string{}
	if len(extIDs) > 0 {
		var exts []model.ExternalNode
		m.d.DB.Select("id", "protocol").Where("id IN ?", extIDs).Find(&exts)
		for _, e := range exts {
			extProto[e.ID] = e.Protocol
		}
	}
	var out []row
	for nid := range grants {
		n := snap.Nodes[nid]
		if n == nil || !n.Visible {
			continue
		}
		proto := snap.NodeProtocol(n)
		if proto == "" && n.Type == model.NodeExternal {
			proto = extProto[model.Deref(n.ExternalNodeID)]
		}
		out = append(out, row{ID: n.ID, Name: n.Name, Region: n.Region, CountryCode: n.CountryCode, Protocol: proto,
			Health: n.Health, LatencyMs: n.LatencyMs, Tags: n.Tags.V, Maintenance: n.Maintenance, Type: n.Type})
	}
	if out == nil {
		out = []row{}
	}
	httpx.OK(c, out)
	return nil
}

func (m *module) subscriptions(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	if _, err := m.sub.EnsureUserSubscription(uid); err != nil {
		return err
	}
	var subs []model.Subscription
	m.d.DB.Where("owner_kind = ? AND owner_id = ? AND enabled = ?", "user", uid, true).Order("created_at").Find(&subs)
	var out []gin.H
	for i := range subs {
		t, err := m.sub.ActiveToken(subs[i].ID)
		if err != nil {
			return err
		}
		urls := m.sub.URLs(&subs[i], t)
		choice := subs[i].TemplateIDs.V
		if choice == nil {
			choice = map[string]string{}
		}
		out = append(out, gin.H{"id": subs[i].ID, "name": subs[i].Name, "profile_name": m.sub.ProfileName(&subs[i]), "own_config": m.sub.HasOwnConfig(subs[i].ID), "url": urls["auto"], "urls": urls, "short_url": urls["short"],
			"clients": format.Clients, "template_ids": choice, "max": subscription.MaxUserSubscriptions,
			"created_at": subs[i].CreatedAt})
	}
	httpx.OK(c, out)
	return nil
}

func (m *module) resetSubscription(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	var sub model.Subscription
	if err := m.d.DB.Where("id = ? AND owner_kind = ? AND owner_id = ?", c.Param("id"), "user", uid).Take(&sub).Error; err != nil {
		return httpx.NotFound("subscription")
	}
	now := time.Now().UTC()
	if err := m.d.DB.Model(&model.SubscriptionToken{}).
		Where("subscription_id = ? AND revoked_at IS NULL", sub.ID).
		Update("revoked_at", now).Error; err != nil {
		return err
	}
	if _, err := m.sub.ActiveToken(sub.ID); err != nil {
		return err
	}
	if m.d.Bus != nil {
		m.d.Bus.Publish("subscription.token_reset", map[string]any{"subscription_id": sub.ID})
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "subscriptions.user_reset", ResourceType: "subscriptions", ResourceID: sub.ID})
	httpx.NoContent(c)
	return nil
}

func (m *module) traffic(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	bucket := c.DefaultQuery("bucket", "day")
	if bucket != "hour" && bucket != "day" {
		bucket = "day"
	}
	to := time.Now().UTC()
	from := to.AddDate(0, 0, -30)
	if v := c.Query("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			from = t
		}
	}
	var rows []model.TrafficAggregate
	m.d.DB.Where("bucket = ? AND dim = ? AND dim_id = ? AND ts >= ? AND ts < ?", bucket, model.DimUser, uid, from, to).Order("ts").Find(&rows)
	type pt struct {
		TS     time.Time `json:"ts"`
		Up     int64     `json:"up"`
		Down   int64     `json:"down"`
		Billed int64     `json:"billed"`
	}
	out := make([]pt, 0, len(rows))
	for _, r := range rows {
		out = append(out, pt{r.TS, r.Up, r.Down, r.Billed})
	}
	httpx.OK(c, out)
	return nil
}

// visibleAnnouncements returns the currently published, non-expired, visible
// announcements applicable to uid, ordered pinned and newest first.
func (m *module) visibleAnnouncements(uid string, now time.Time, limit int) ([]model.Announcement, error) {
	var anns []model.Announcement
	q := m.d.DB.Where("visible = ? AND (published_at IS NULL OR published_at <= ?) AND (expires_at IS NULL OR expires_at > ?)", true, now, now).
		Order("pinned desc, COALESCE(published_at, created_at) desc, created_at desc")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&anns).Error; err != nil {
		return nil, err
	}
	var u model.User
	m.d.DB.Where("id = ?", uid).Take(&u)
	var plans []string
	m.d.DB.Model(&model.UserEntitlement{}).Where("user_id = ? AND status = ?", uid, model.EntActive).Pluck("plan_id", &plans)
	out := make([]model.Announcement, 0, len(anns))
	for _, a := range anns {
		switch a.Audience {
		case "plan":
			if !overlap(a.AudienceIDs.V, plans) {
				continue
			}
		case "group":
			if !contains(a.AudienceIDs.V, model.Deref(u.GroupID)) {
				continue
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func (m *module) announcements(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	now := time.Now().UTC()
	anns, err := m.visibleAnnouncements(uid, now, 50)
	if err != nil {
		return err
	}
	type row struct {
		model.Announcement
		Read bool `json:"read"`
	}
	var readIDs []string
	m.d.DB.Model(&model.AnnouncementRead{}).Where("user_id = ?", uid).Pluck("announcement_id", &readIDs)
	read := map[string]bool{}
	for _, id := range readIDs {
		read[id] = true
	}
	out := make([]row, 0, len(anns))
	for _, a := range anns {
		out = append(out, row{Announcement: a, Read: read[a.ID]})
	}
	httpx.OK(c, out)
	return nil
}

// readAnnouncements marks announcements read for the signed-in user (ids;
// none = every currently visible announcement for this user).
func (m *module) readAnnouncements(c *gin.Context) error {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	uid := auth.FromGin(c).ID
	now := time.Now().UTC()
	ids := in.IDs
	if len(ids) == 0 {
		anns, err := m.visibleAnnouncements(uid, now, 0)
		if err != nil {
			return err
		}
		ids = make([]string, 0, len(anns))
		for _, a := range anns {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) > 200 {
		ids = ids[:200]
	}
	marked := 0
	for _, id := range ids {
		if id == "" {
			continue
		}
		r := model.AnnouncementRead{UserID: uid, AnnouncementID: id, ReadAt: now}
		if err := m.d.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&r).Error; err != nil {
			return err
		}
		marked++
	}
	httpx.OK(c, gin.H{"read": marked})
	return nil
}

func overlap(a, b []string) bool {
	for _, x := range a {
		if contains(b, x) {
			return true
		}
	}
	return false
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func (m *module) bindCode(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	code := strings.ToUpper(auth.RandomToken(6))[:8]
	exp := time.Now().UTC().Add(10 * time.Minute)
	m.d.DB.Where("subject_kind = ? AND subject_id = ? AND used_at IS NULL", "user", uid).Delete(&model.TelegramBindCode{})
	if err := m.d.DB.Create(&model.TelegramBindCode{SubjectKind: "user", SubjectID: uid, CodeHash: auth.HashToken(code), ExpiresAt: exp}).Error; err != nil {
		return err
	}
	var tg struct {
		BotName string `json:"bot_name"`
	}
	_ = m.d.Settings.Get("telegram", &tg)
	link := ""
	if tg.BotName != "" {
		// opens the bot and sends /start CODE
		link = "https://t.me/" + strings.TrimPrefix(tg.BotName, "@") + "?start=" + code
	}
	httpx.OK(c, gin.H{"code": code, "command": "/start " + code, "bot_name": tg.BotName, "link": link, "expires_at": exp})
	return nil
}

// Permissions are the union of active entitlements' self-service rights.
type Permissions struct {
	DedicatedExit       bool  `json:"dedicated_exit"`
	ChainUse            bool  `json:"chain_use"`
	SelfForwardQuota    int   `json:"self_forward_quota"`
	SelfRouteNodeQuota  int   `json:"self_route_node_quota"`
	ExternalImportQuota int   `json:"external_import_quota"`
	UsedForwards        int64 `json:"used_forwards"`
	UsedExits           int64 `json:"used_exits"`
	UsedExternal        int64 `json:"used_external"`
}

func (m *module) perms(uid string) Permissions {
	var p Permissions
	var ents []model.UserEntitlement
	m.d.DB.Where("user_id = ? AND status = ?", uid, model.EntActive).Find(&ents)
	now := time.Now().UTC()
	for i := range ents {
		if !access.EntitlementUsable(&ents[i], now) {
			continue
		}
		pp := ents[i].Snapshot.V.Permissions
		p.DedicatedExit = p.DedicatedExit || pp.DedicatedExit
		p.ChainUse = p.ChainUse || pp.ChainUse
		p.SelfForwardQuota = max(p.SelfForwardQuota, pp.SelfForwardQuota)
		p.SelfRouteNodeQuota = max(p.SelfRouteNodeQuota, pp.SelfRouteNodeQuota)
		p.ExternalImportQuota = max(p.ExternalImportQuota, pp.ExternalImportQuota)
	}
	m.d.DB.Model(&model.ForwardRule{}).Where("owner_user_id = ?", uid).Count(&p.UsedForwards)
	m.d.DB.Model(&model.UserExitBinding{}).Where("subject_kind = ? AND subject_id = ? AND created_by_user = ?", "user", uid, true).Count(&p.UsedExits)
	m.d.DB.Model(&model.ExternalNode{}).Where("owner_user_id = ?", uid).Count(&p.UsedExternal)
	return p
}

func (m *module) permissions(c *gin.Context) error {
	httpx.OK(c, m.perms(auth.FromGin(c).ID))
	return nil
}

// userForward is a self-service forward rule plus what the user needs to
// connect to it (the server's client-facing address).
type userForward struct {
	model.ForwardRule
	ServerName  string `json:"server_name"`
	ConnectHost string `json:"connect_host"`
}

func (m *module) listForwards(c *gin.Context) error {
	var rows []model.ForwardRule
	if err := m.d.DB.Where("owner_user_id = ?", auth.FromGin(c).ID).Order("created_at").Find(&rows).Error; err != nil {
		return err
	}
	out := make([]userForward, 0, len(rows))
	servers := map[string]*model.Server{}
	for _, r := range rows {
		srv, ok := servers[r.ServerID]
		if !ok {
			srv = &model.Server{}
			if m.d.DB.Select("id", "name", "comm_address", "public_ipv4", "public_ipv6").Where("id = ?", r.ServerID).Take(srv).Error != nil {
				srv = nil
			}
			servers[r.ServerID] = srv
		}
		f := userForward{ForwardRule: r}
		if srv != nil {
			f.ServerName = srv.Name
			// the client-facing address, in the same order chains and nodes use
			f.ConnectHost = srv.CommAddress
			if f.ConnectHost == "" {
				f.ConnectHost = srv.PublicIPv4
			}
			if f.ConnectHost == "" {
				f.ConnectHost = srv.PublicIPv6
			}
		}
		out = append(out, f)
	}
	httpx.OK(c, out)
	return nil
}

// offersForwarding reports whether users may create self-service forwards on
// a server: it must have the entry or relay role and not be in maintenance.
func offersForwarding(s *model.Server) bool {
	if s.Maintenance {
		return false
	}
	for _, r := range s.Roles.V {
		if r == "entry" || r == "relay" {
			return true
		}
	}
	return false
}

// forwardServers lists the servers the user may create self-service forwards
// on. Only the name and region are exposed (no addresses or other server
// details); users whose plans grant no forward quota get an empty list.
func (m *module) forwardServers(c *gin.Context) error {
	out := []gin.H{}
	if m.perms(auth.FromGin(c).ID).SelfForwardQuota > 0 {
		var rows []model.Server
		if err := m.d.DB.Select("id", "name", "region", "country_code", "roles", "maintenance").Order("name").Find(&rows).Error; err != nil {
			return err
		}
		for i := range rows {
			if offersForwarding(&rows[i]) {
				out = append(out, gin.H{"id": rows[i].ID, "name": rows[i].Name, "region": rows[i].Region, "country_code": rows[i].CountryCode})
			}
		}
	}
	httpx.OK(c, out)
	return nil
}

// createForward lets a user forward a port of a server they may use to one of
// their own nodes. Only node targets are allowed (no arbitrary destinations,
// so no open relays can be created).
func (m *module) createForward(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	p := m.perms(uid)
	if p.SelfForwardQuota <= 0 || p.UsedForwards >= int64(p.SelfForwardQuota) {
		return httpx.Forbidden("your plan does not allow (more) self-service forwards")
	}
	var in struct {
		Name     string `json:"name"`
		ServerID string `json:"server_id"`
		NodeID   string `json:"node_id"`
		Protocol string `json:"protocol"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	snap, err := access.LoadForUser(m.d.DB, uid, time.Now().UTC())
	if err != nil {
		return err
	}
	if _, ok := snap.UserNodes(uid)[in.NodeID]; !ok {
		return httpx.Forbidden("you can only forward to nodes included in your plan")
	}
	var srv model.Server
	if err := m.d.DB.Where("id = ?", in.ServerID).Take(&srv).Error; err != nil {
		return httpx.InvalidField("server_id", "server not found")
	}
	if !offersForwarding(&srv) {
		return httpx.Forbidden("this server does not offer self-service forwarding")
	}
	if in.Protocol == "" {
		in.Protocol = "tcp"
	}
	r := model.ForwardRule{ServerID: srv.ID, Name: in.Name, Protocol: in.Protocol, Targets: model.J([]model.ForwardTarget{{Kind: "node", NodeID: in.NodeID}}),
		Strategy: "round_robin", Engine: "userspace", Enabled: true, PortCount: 1, IdleTimeoutSec: 300, ConnectTimeoutMs: 5000, OwnerUserID: &uid, Managed: "user"}
	if r.Name == "" {
		r.Name = "self-service"
	}
	if err := forward.ValidateRule(m.d.DB, &r, nil); err != nil {
		return err
	}
	if err := m.d.DB.Create(&r).Error; err != nil {
		return err
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "forward-rules.user_create", ResourceType: "forward-rules", ResourceID: r.ID, Summary: r.Name})
	m.d.Desired.Invalidate(srv.ID)
	httpx.Created(c, r)
	return nil
}

func (m *module) deleteForward(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	var r model.ForwardRule
	if err := m.d.DB.Where("id = ? AND owner_user_id = ?", c.Param("id"), uid).Take(&r).Error; err != nil {
		return httpx.NotFound("forward rule")
	}
	m.d.DB.Delete(&r)
	m.d.Desired.Invalidate(r.ServerID)
	httpx.NoContent(c)
	return nil
}

func (m *module) listExits(c *gin.Context) error {
	var rows []model.UserExitBinding
	m.d.DB.Where("subject_kind = ? AND subject_id = ?", "user", auth.FromGin(c).ID).Order("priority").Find(&rows)
	httpx.OK(c, rows)
	return nil
}

// createExit binds one of the user's own external nodes (imported as an
// outbound) as their dedicated exit.
func (m *module) createExit(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	p := m.perms(uid)
	if !p.DedicatedExit || p.SelfRouteNodeQuota <= 0 || p.UsedExits >= int64(p.SelfRouteNodeQuota) {
		return httpx.Forbidden("your plan does not allow (more) dedicated exits")
	}
	var in struct {
		Name           string           `json:"name"`
		ExternalNodeID string           `json:"external_node_id"`
		Scope          string           `json:"scope"`
		Match          model.RouteMatch `json:"match"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var en model.ExternalNode
	if err := m.d.DB.Where("id = ? AND owner_user_id = ?", in.ExternalNodeID, uid).Take(&en).Error; err != nil {
		return httpx.Forbidden("you can only bind your own external nodes")
	}
	var out model.Outbound
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("external_node_id = ? AND kind = ?", en.ID, model.OutboundExternal).Take(&out).Error; err != nil {
			out = model.Outbound{Name: "user exit · " + en.Name, Tag: "o-ux" + strings.ToLower(en.ID[len(en.ID)-6:]), Kind: model.OutboundExternal, ExternalNodeID: &en.ID, Enabled: true,
				Remark: "created by user " + uid}
			if err := tx.Create(&out).Error; err != nil {
				return err
			}
		}
		if in.Scope == "" {
			in.Scope = "all"
		}
		e := model.UserExitBinding{SubjectKind: "user", SubjectID: uid, Name: in.Name, ExitKind: "outbound", ExitRefID: out.ID, Scope: in.Scope,
			Match: model.J(in.Match), Enabled: true, CreatedByUser: true}
		if e.Name == "" {
			e.Name = en.Name
		}
		if err := routingapi.ValidateExit(tx, &e); err != nil {
			return err
		}
		return tx.Create(&e).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "user-exits.user_create", ResourceType: "user-exits", Summary: in.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.InvalidateAll()
	httpx.Created(c, gin.H{"ok": true})
	return nil
}

func (m *module) deleteExit(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	var binding model.UserExitBinding
	if err := m.d.DB.Where("id = ? AND subject_kind = ? AND subject_id = ? AND created_by_user = ?", c.Param("id"), "user", uid, true).Take(&binding).Error; err != nil {
		return httpx.NotFound("exit binding")
	}
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&binding).Error; err != nil {
			return err
		}
		if binding.ExitKind == "outbound" && binding.ExitRefID != "" {
			var out model.Outbound
			if tx.Where("id = ?", binding.ExitRefID).Take(&out).Error == nil && isUserAutoExitOutbound(tx, &out, uid) {
				var exitRefs, nodeRefs, viaRefs int64
				tx.Model(&model.UserExitBinding{}).
					Where("(exit_kind = ? AND exit_ref_id = ?) OR fallback_outbound_id = ?", "outbound", out.ID, out.ID).
					Count(&exitRefs)
				tx.Model(&model.Node{}).Where("outbound_id = ?", out.ID).Count(&nodeRefs)
				tx.Model(&model.Outbound{}).Where("via_outbound_id = ? OR fallback_id = ? OR CAST(members AS TEXT) LIKE ?", out.ID, out.ID, "%\""+out.ID+"\"%").Count(&viaRefs)
				if exitRefs == 0 && nodeRefs == 0 && viaRefs == 0 {
					if err := tx.Delete(&out).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if m.d.Desired != nil {
		m.d.Desired.InvalidateAll()
	}
	httpx.NoContent(c)
	return nil
}

func isUserAutoExitOutbound(tx *gorm.DB, out *model.Outbound, uid string) bool {
	if out == nil || out.Kind != model.OutboundExternal {
		return false
	}
	if strings.HasPrefix(out.Tag, "uexit-") || strings.HasPrefix(out.Tag, "o-ux") || strings.HasPrefix(out.Remark, "created by user ") {
		return true
	}
	if out.ExternalNodeID != nil && *out.ExternalNodeID != "" {
		var n int64
		tx.Model(&model.ExternalNode{}).Where("id = ? AND owner_user_id = ?", *out.ExternalNodeID, uid).Count(&n)
		return n > 0
	}
	return false
}

func (m *module) listExternal(c *gin.Context) error {
	var rows []model.ExternalNode
	m.d.DB.Where("owner_user_id = ?", auth.FromGin(c).ID).Order("created_at").Find(&rows)
	for i := range rows {
		rows[i].Spec.V.Password, rows[i].Spec.V.UUID = "", ""
	}
	httpx.OK(c, rows)
	return nil
}

func (m *module) importExternal(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	p := m.perms(uid)
	var in struct {
		Text string `json:"text"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	nodes, errs := format.ParseSubscription([]byte(in.Text))
	if len(nodes) == 0 {
		msg := "no nodes found"
		if len(errs) > 0 {
			msg = errs[0].Error()
		}
		return httpx.BadRequest(msg)
	}
	if p.ExternalImportQuota <= 0 {
		return httpx.Forbidden("your plan's external node quota would be exceeded")
	}
	var existingKeys []string
	if err := m.d.DB.Model(&model.ExternalNode{}).Where("owner_user_id = ?", uid).Pluck("stable_key", &existingKeys).Error; err != nil {
		return err
	}
	existing := make(map[string]bool, len(existingKeys))
	for _, k := range existingKeys {
		existing[k] = true
	}
	seen := make(map[string]bool, len(nodes))
	toCreate := make([]model.ExternalNode, 0, len(nodes))
	skipped := 0
	for _, n := range nodes {
		baseKey := format.StableKey(n.Spec)
		key := baseKey + ":" + uid
		if existing[key] || existing[baseKey] || seen[key] {
			skipped++
			continue
		}
		seen[key] = true
		en := model.ExternalNode{StableKey: key, Name: n.Name, Protocol: n.Spec.Protocol, Server: n.Spec.Server,
			Port: n.Spec.Port, Region: n.Region, CountryCode: n.CountryCode, Enabled: true, OwnerUserID: &uid}
		en.Spec.V = n.Spec
		toCreate = append(toCreate, en)
	}
	if p.UsedExternal+int64(len(toCreate)) > int64(p.ExternalImportQuota) {
		return httpx.Forbidden("your plan's external node quota would be exceeded")
	}
	created := 0
	for i := range toCreate {
		if err := m.d.DB.Create(&toCreate[i]).Error; err != nil {
			skipped++
			continue
		}
		created++
	}
	httpx.Created(c, gin.H{"created": created, "skipped": skipped})
	return nil
}

func (m *module) deleteExternal(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	var en model.ExternalNode
	if err := m.d.DB.Where("id = ? AND owner_user_id = ?", c.Param("id"), uid).Take(&en).Error; err != nil {
		return httpx.NotFound("external node")
	}
	var refs int64
	m.d.DB.Model(&model.Outbound{}).Where("external_node_id = ?", en.ID).Count(&refs)
	if refs > 0 {
		return httpx.Conflict("remove the exit binding that uses this node first")
	}
	m.d.DB.Delete(&en)
	httpx.NoContent(c)
	return nil
}

// ---------------------------------------------------------------------------
// Subscription templates: users choose among the offered templates and keep
// up to subscription.MaxUserTemplates of their own.
// ---------------------------------------------------------------------------

// previewLimiter bounds template previews (each renders the user's nodes).
var previewLimiter = ratelimit.NewKeyed(30, 10)

func (m *module) listTemplates(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	httpx.OK(c, gin.H{"templates": m.sub.UserTemplates(uid), "formats": subscription.FileFormatInfo(), "max_own": subscription.MaxUserTemplates})
	return nil
}

func (m *module) getTemplate(c *gin.Context) error {
	t, err := m.sub.UserTemplate(auth.FromGin(c).ID, c.Param("id"))
	if err != nil {
		return err
	}
	httpx.OK(c, t)
	return nil
}

func (m *module) saveTemplate(c *gin.Context, id string) error {
	uid := auth.FromGin(c).ID
	var in subscription.UserTemplateInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	t, err := m.sub.SaveUserTemplate(uid, id, in)
	action := "sub_templates.user_update"
	if id == "" {
		action = "sub_templates.user_create"
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: action, ResourceType: "subscription-templates", ResourceID: t.ID, Summary: in.Name, Err: err})
	if err != nil {
		return err
	}
	if id == "" {
		httpx.Created(c, t)
	} else {
		httpx.OK(c, t)
	}
	return nil
}

func (m *module) createTemplate(c *gin.Context) error { return m.saveTemplate(c, "") }

func (m *module) updateTemplate(c *gin.Context) error { return m.saveTemplate(c, c.Param("id")) }

func (m *module) deleteTemplate(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	err := m.sub.DeleteUserTemplate(uid, c.Param("id"))
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "sub_templates.user_delete", ResourceType: "subscription-templates", ResourceID: c.Param("id"), Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) previewTemplate(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	if !previewLimiter.Allow(uid) {
		return httpx.RateLimited()
	}
	var in struct {
		Format  string `json:"format"`
		Client  string `json:"client"`
		Content string `json:"content"`
		ID      string `json:"id"` // preview a saved template instead of content
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if in.ID != "" {
		t, err := m.sub.UserTemplate(uid, in.ID)
		if err != nil {
			return err
		}
		in.Format, in.Content = t.Format, t.Content
	}
	out, err := m.sub.PreviewUserTemplate(uid, in.Format, in.Client, in.Content)
	if err != nil {
		return err
	}
	httpx.OK(c, out)
	return nil
}

func (m *module) createSubscription(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	var in struct {
		Name        string            `json:"name"`
		TemplateIDs map[string]string `json:"template_ids"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	sub, err := m.sub.CreateUserSubscription(uid, in.Name, in.TemplateIDs)
	id := ""
	if sub != nil {
		id = sub.ID
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "subscriptions.user_create", ResourceType: "subscriptions", ResourceID: id, Summary: in.Name, Err: err})
	if err != nil {
		return err
	}
	httpx.Created(c, gin.H{"id": sub.ID, "name": sub.Name})
	return nil
}

func (m *module) renameSubscription(c *gin.Context) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if err := m.sub.RenameUserSubscription(auth.FromGin(c).ID, c.Param("id"), in.Name); err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) deleteSubscription(c *gin.Context) error {
	err := m.sub.DeleteUserSubscription(auth.FromGin(c).ID, c.Param("id"))
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "subscriptions.user_delete", ResourceType: "subscriptions", ResourceID: c.Param("id"), Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) setSubscriptionTemplates(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	var in struct {
		TemplateIDs map[string]string `json:"template_ids"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	out, err := m.sub.SetUserSubscriptionTemplates(uid, c.Param("id"), in.TemplateIDs)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "subscriptions.user_templates", ResourceType: "subscriptions", ResourceID: c.Param("id"), Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"template_ids": out})
	return nil
}
