// Package user manages end users, user groups, plans and entitlements.
package user

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/monitor"
	"mahiru/internal/node"
	"mahiru/internal/plan"
	"mahiru/internal/protocol"
	"mahiru/pkg/secret"
)

type module struct{ d *deps.Deps }

var planTypes = []string{model.PlanPeriodic, model.PlanOneTime, model.PlanTime, model.PlanUnlimited, model.PlanPermanent, model.PlanDedicated}

// Register mounts user, plan and entitlement endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.User]{
		Name: "users", Perm: "users", NoCreate: true,
		// list cards show the user's active plans and traffic at a glance
		Present:     func(c *crud.Ctx, u *model.User) any { return presentUser(c.DB, u) },
		PresentMany: func(c *crud.Ctx, items []model.User) []any { return presentUsers(c.DB, items) },
		// ?state=online|over|near|expiring|expired: the users page's summary chips
		Scope: func(c *crud.Ctx, q *gorm.DB) *gorm.DB {
			if st := c.Gin.Query("state"); st != "" && c.Gin.Request.Method == "GET" {
				q = q.Where("id IN ?", append(monitor.UsersInState(c.DB, st), ""))
			}
			return q
		},
		Fields: []crud.Field{
			{Name: "username", Type: crud.TString, Required: true, List: true, Search: true, Sort: true, Immutable: true},
			{Name: "email", Type: crud.TString, List: true, Search: true},
			{Name: "status", Type: crud.TEnum, Enum: []string{"active", "disabled", "banned"}, List: true, Filter: true},
			{Name: "banned_reason", Type: crud.TString},
			{Name: "speed_up_bps", Type: crud.TBps, Min: crud.I64(0), Group: "limits"},
			{Name: "speed_down_bps", Type: crud.TBps, Min: crud.I64(0), Group: "limits"},
			{Name: "conn_limit", Type: crud.TInt, Min: crud.I64(0), Group: "limits"},
			{Name: "device_limit", Type: crud.TInt, Min: crud.I64(0), Group: "limits"},
			{Name: "node_limits", Type: crud.TJSON, Group: "limits"},
			{Name: "ratio_num", Type: crud.TInt, Min: crud.I64(0), Group: "limits"},
			{Name: "ratio_den", Type: crud.TInt, Min: crud.I64(1), Group: "limits"},
			{Name: "telegram_id", Type: crud.TInt, ReadOnly: true},
			{Name: "remark", Type: crud.TText, List: true, Search: true},
			{Name: "last_login_at", Type: crud.TTime, List: true, ReadOnly: true, Sort: true},
			{Name: "last_active_at", Type: crud.TTime, List: true, ReadOnly: true, Sort: true},
		},
		Validate: func(c *crud.Ctx, u *model.User, old *model.User) error {
			if u.RatioDen == 0 {
				return httpx.InvalidField("ratio_den", "must be > 0")
			}
			if err := validNodeLimits(u.NodeLimits.V); err != nil {
				return err
			}
			if u.Email != nil && *u.Email == "" {
				u.Email = nil
			}
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, u *model.User, old *model.User) error {
			if old != nil && old.Status != u.Status && u.Status != model.StatusActive {
				// revoke sessions of disabled / banned users
				return tx.Where("subject_kind = ? AND subject_id = ?", auth.KindUser, u.ID).Delete(&model.Session{}).Error
			}
			return nil
		},
		BeforeDelete: cascadeUser,
		Batch: map[string]func(c *crud.Ctx, ids []string, payload json.RawMessage) (any, error){
			"assign_plan": m.batchAssign,
		},
	})
	d.Admin.POST("/users", auth.Perm("users:write"), httpx.Handler(m.create))
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Plan]{
		Name: "plans", Perm: "plans", DefaultSort: "sort asc",
		// users_count: users who currently hold the plan (shown on plan cards)
		Present:     func(c *crud.Ctx, p *model.Plan) any { return presentPlan(c.DB, p) },
		PresentMany: func(c *crud.Ctx, items []model.Plan) []any { return presentPlans(c.DB, items) },
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true, Group: "basic"},
			{Name: "description", Type: crud.TText, Group: "basic"},
			{Name: "type", Type: crud.TEnum, Enum: planTypes, Required: true, List: true, Filter: true, Group: "basic"},
			{Name: "traffic_bytes", Type: crud.TBytes, Min: crud.I64(0), List: true, Group: "quota"},
			{Name: "unlimited", Type: crud.TBool, List: true, Group: "quota"},
			{Name: "traffic_mode", Type: crud.TEnum, Enum: []string{model.TrafficBoth, model.TrafficUp, model.TrafficDown}, Group: "quota"},
			{Name: "duration_days", Type: crud.TInt, Min: crud.I64(0), List: true, Group: "validity"},
			{Name: "fixed_expire_at", Type: crud.TTime, Group: "validity"},
			{Name: "permanent", Type: crud.TBool, Group: "validity"},
			{Name: "reset", Type: crud.TJSON, Group: "quota"},
			{Name: "speed_up_bps", Type: crud.TBps, Min: crud.I64(0), Group: "limits"},
			{Name: "speed_down_bps", Type: crud.TBps, Min: crud.I64(0), Group: "limits"},
			{Name: "device_limit", Type: crud.TInt, Min: crud.I64(0), Group: "limits"},
			{Name: "conn_limit", Type: crud.TInt, Min: crud.I64(0), Group: "limits"},
			{Name: "auto_limits", Type: crud.TJSON, Group: "limits"},
			{Name: "node_ids", Type: crud.TRefs, Ref: "nodes", Group: "scope"},
			{Name: "node_group_ids", Type: crud.TRefs, Ref: "node-groups", Group: "scope"},
			{Name: "node_limits", Type: crud.TJSON, Group: "scope"},
			{Name: "permissions", Type: crud.TJSON, Group: "scope"},
			{Name: "ratio_num", Type: crud.TInt, Min: crud.I64(0), Group: "quota"},
			{Name: "ratio_den", Type: crud.TInt, Min: crud.I64(1), Group: "quota"},
			{Name: "template_id", Type: crud.TRef, Ref: "subscription-templates", Group: "basic"},
			{Name: "group_name", Type: crud.TString, Filter: true, Group: "basic"},
			{Name: "status", Type: crud.TEnum, Enum: []string{"active", "disabled"}, List: true, Filter: true, Group: "basic"},
			{Name: "sort", Type: crud.TInt, List: true, Sort: true, Group: "basic"},
			{Name: "version", Type: crud.TInt, ReadOnly: true},
		},
		Defaults: func(c *crud.Ctx, p *model.Plan) {
			p.Status, p.RatioNum, p.RatioDen, p.Version, p.Type = model.StatusActive, 1, 1, 1, model.PlanPeriodic
			p.TrafficMode = model.TrafficBoth
			p.Reset = model.J(model.ResetPolicy{Kind: "monthly", Day: 1})
		},
		Validate: func(c *crud.Ctx, p *model.Plan, old *model.Plan) error {
			if p.RatioDen == 0 {
				return httpx.InvalidField("ratio_den", "must be > 0")
			}
			if err := validNodeLimits(p.NodeLimits.V); err != nil {
				return err
			}
			if p.TrafficMode == "" {
				p.TrafficMode = model.TrafficBoth
			}
			if f, msg := access.ValidAutoLimits(p.AutoLimits.V); f != "" {
				return httpx.InvalidField(f, msg)
			}
			if !p.Unlimited && p.Type != model.PlanUnlimited && p.TrafficBytes <= 0 && p.Type != model.PlanTime {
				return httpx.InvalidField("traffic_bytes", "set a traffic quota or mark the plan unlimited")
			}
			if p.Type == model.PlanUnlimited || (p.Type == model.PlanTime && p.TrafficBytes <= 0) {
				p.Unlimited = true
			}
			switch p.Reset.V.Kind {
			case "", "daily", "weekly", "monthly", "anniversary", "custom", "never", "manual":
			default:
				return httpx.InvalidField("reset.kind", "invalid reset policy")
			}
			if p.Reset.V.Kind == "custom" && p.Reset.V.IntervalDays <= 0 {
				return httpx.InvalidField("reset.interval_days", "must be > 0")
			}
			if !p.Permanent && p.Type != model.PlanPermanent && p.DurationDays == 0 && p.FixedExpireAt == nil {
				return httpx.InvalidField("duration_days", "set a duration, a fixed expiry date or mark the plan permanent")
			}
			if old != nil {
				p.Version = old.Version + 1
			}
			return nil
		},
		// Nodes added to or removed from a plan (and their per-node limits)
		// reach its current users at once; quota, limits and validity stay as
		// assigned until the admin syncs them (POST /plans/{id}/sync).
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, p *model.Plan, old *model.Plan) error {
			if !planNodesChanged(old, p) {
				return nil
			}
			return syncPlanNodes(tx, p)
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var n int64
			db.Model(&model.UserEntitlement{}).Where("plan_id = ? AND status IN ?", id, []string{model.EntActive, model.EntExhausted, model.EntPending}).Count(&n)
			if n > 0 {
				return []httpx.Reference{{Type: "user-entitlements", Name: fmt.Sprintf("%d active entitlements", n)}}, nil
			}
			return nil, nil
		},
	})
	a := d.Admin
	a.POST("/plans/:id/sync", auth.Perm("plans:write"), httpx.Handler(m.syncPlan))
	a.GET("/users/:id/entitlements", auth.Perm("users:read"), httpx.Handler(m.entitlements))
	a.POST("/users/:id/entitlements", auth.Perm("users:write"), httpx.Handler(m.assign))
	a.GET("/entitlements/expiring", auth.Perm("users:read"), httpx.Handler(m.expiring))
	a.POST("/entitlements/:eid/:action", auth.Perm("users:write"), httpx.Handler(m.entitlementAction))
	a.PATCH("/entitlements/:eid", auth.Perm("users:write"), httpx.Handler(m.patchEntitlement))
	a.POST("/users/:id/reset-password", auth.Perm("users:write"), httpx.Handler(m.resetPassword))
	a.GET("/user-invites", auth.Perm("users:read"), httpx.Handler(m.listInvites))
	a.POST("/user-invites", auth.Perm("users:write"), httpx.Handler(m.createInvite))
	a.DELETE("/user-invites/:id", auth.Perm("users:write"), httpx.Handler(m.deleteInvite))
	a.POST("/users/:id/rotate-credentials", auth.Perm("users:write"), httpx.Handler(m.rotateCredentials))
	a.POST("/users/:id/reset-subscription", auth.Perm("users:write"), httpx.Handler(m.resetSubscription))
	a.GET("/users/:id/nodes", auth.Perm("users:credentials"), httpx.Handler(m.userNodes))
	a.POST("/users/import", auth.Perm("users:write"), httpx.Handler(m.importUsers))
	a.GET("/users/export", auth.Perm("users:read"), httpx.Handler(m.exportUsers))
	sched := &plan.Scheduler{DB: d.DB, Bus: d.Bus}
	d.Background(sched.Run)
}

// cascadeUser removes everything owned by a user.
func cascadeUser(c *crud.Ctx, tx *gorm.DB, u *model.User) error {
	if u.AdminID != nil && *u.AdminID != "" {
		return httpx.Conflict("this is an administrator's own account; it goes with the administrator")
	}
	var subs []model.Subscription
	tx.Where("owner_kind = ? AND owner_id = ?", "user", u.ID).Find(&subs)
	for _, s := range subs {
		tx.Where("subscription_id = ?", s.ID).Delete(&model.SubscriptionToken{})
		tx.Delete(&s)
	}
	for _, t := range []struct {
		m    any
		cond string
	}{
		{&model.UserCredential{}, "user_id = ?"}, {&model.UserEntitlement{}, "user_id = ?"},
		{&model.ForwardRule{}, "owner_user_id = ?"}, {&model.ExternalNode{}, "owner_user_id = ?"},
		{&model.ExternalSubscription{}, "owner_user_id = ?"}, {&model.Node{}, "owner_user_id = ?"},
	} {
		if err := tx.Where(t.cond, u.ID).Delete(t.m).Error; err != nil {
			return err
		}
	}
	tx.Where("subject_kind = ? AND subject_id = ?", "user", u.ID).Delete(&model.UserExitBinding{})
	tx.Where("subject_kind = ? AND subject_id = ?", auth.KindUser, u.ID).Delete(&model.Session{})
	tx.Where("subject_kind = ? AND subject_id = ?", auth.KindUser, u.ID).Delete(&model.AccountAvatar{})
	return nil
}

type createInput struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
	GroupID  string `json:"group_id"`
	PlanID   string `json:"plan_id"`
	Remark   string `json:"remark"`
}

// CreateUser creates a user (shared by admin, registration and import).
func CreateUser(tx *gorm.DB, in createInput, actor string) (*model.User, error) {
	in.Username = strings.TrimSpace(in.Username)
	if len(in.Username) < 3 || len(in.Username) > 64 || strings.ContainsAny(in.Username, " \t@/") {
		return nil, httpx.InvalidField("username", "3-64 characters, no spaces, @ or /")
	}
	if in.Password == "" {
		in.Password = auth.RandomToken(12)
	} else if err := auth.ValidatePasswordPolicy(in.Password); err != nil {
		return nil, httpx.InvalidField("password", err.Error())
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	u := &model.User{Username: in.Username, PasswordHash: hash, Status: model.StatusActive, RatioNum: 1, RatioDen: 1, Remark: in.Remark}
	if e := strings.TrimSpace(in.Email); e != "" {
		if !strings.Contains(e, "@") {
			return nil, httpx.InvalidField("email", "invalid email")
		}
		u.Email = &e
	}
	if in.GroupID != "" {
		u.GroupID = &in.GroupID
	}
	if err := tx.Create(u).Error; err != nil {
		return nil, err
	}
	if in.PlanID != "" {
		var p model.Plan
		if err := tx.Where("id = ?", in.PlanID).Take(&p).Error; err != nil {
			return nil, httpx.InvalidField("plan_id", "plan not found")
		}
		if _, err := plan.Assign(tx, u.ID, &p, plan.AssignInput{ActorID: actor}); err != nil {
			return nil, httpx.BadRequest(err.Error())
		}
	}
	return u, nil
}

func (m *module) create(c *gin.Context) error {
	var in createInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var u *model.User
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		u, err = CreateUser(tx, in, auth.FromGin(c).ID)
		return err
	})
	if err != nil {
		audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.create", ResourceType: "users", Summary: in.Username, Err: err})
		return err
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.create", ResourceType: "users", ResourceID: u.ID, Summary: u.Username})
	m.d.Bus.Publish("access.changed", map[string]any{"reason": "user created"})
	m.d.Bus.Publish(EventUserCreated, map[string]any{"user_id": u.ID})
	httpx.Created(c, u)
	return nil
}

func (m *module) batchAssign(c *crud.Ctx, ids []string, payload json.RawMessage) (any, error) {
	var in struct {
		PlanID string `json:"plan_id"`
	}
	if json.Unmarshal(payload, &in) != nil || in.PlanID == "" {
		return nil, httpx.InvalidField("plan_id", "is required")
	}
	var p model.Plan
	if err := c.DB.Where("id = ?", in.PlanID).Take(&p).Error; err != nil {
		return nil, httpx.InvalidField("plan_id", "plan not found")
	}
	n := 0
	err := c.DB.Transaction(func(tx *gorm.DB) error {
		for _, id := range ids {
			if _, err := plan.Assign(tx, id, &p, plan.AssignInput{ActorID: c.P.ID}); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	audit.Record(c.Context(), c.DB, audit.Entry{Action: "users.batch_assign", ResourceType: "users", Summary: fmt.Sprintf("套餐 %s → %d 个用户", p.Name, n), Err: err})
	if err == nil {
		m.d.Bus.Publish("access.changed", map[string]any{"reason": "plan assigned"})
	}
	return gin.H{"assigned": n}, err
}

type entView struct {
	model.UserEntitlement
	PlanName  string `json:"plan_name"`
	Remaining int64  `json:"remaining"`
	Usable    bool   `json:"usable"`
}

// EntitlementViews returns entitlements with derived fields.
func EntitlementViews(db *gorm.DB, userID string) ([]entView, error) {
	var ents []model.UserEntitlement
	if err := db.Where("user_id = ?", userID).Order("priority, created_at").Find(&ents).Error; err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	out := make([]entView, len(ents))
	for i := range ents {
		e := &ents[i]
		out[i] = entView{UserEntitlement: *e, PlanName: e.Snapshot.V.Name, Remaining: e.Remaining(), Usable: access.EntitlementUsable(e, now)}
	}
	return out, nil
}

func (m *module) entitlements(c *gin.Context) error {
	v, err := EntitlementViews(m.d.DB, c.Param("id"))
	if err != nil {
		return err
	}
	httpx.OK(c, v)
	return nil
}

// expiringRow is one entitlement in the renewal list.
type expiringRow struct {
	EntitlementID string     `json:"entitlement_id"`
	UserID        string     `json:"user_id"`
	Username      string     `json:"username"`
	PlanName      string     `json:"plan_name"`
	Status        string     `json:"status"`
	ExpiresAt     *time.Time `json:"expires_at"`
}

// expiring lists entitlements that end within ?days (default 7) or ended in
// the last 30 days and were not replaced, soonest first: the renewal list.
func (m *module) expiring(c *gin.Context) error {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "7"))
	if days < 0 || days > 365 {
		return httpx.InvalidField("days", "must be 0..365")
	}
	out, err := expiringEntitlements(m.d.DB, time.Now().UTC(), days)
	if err != nil {
		return err
	}
	httpx.OK(c, out)
	return nil
}

func expiringEntitlements(db *gorm.DB, now time.Time, days int) ([]expiringRow, error) {
	var ents []model.UserEntitlement
	if err := db.Where("expires_at IS NOT NULL AND expires_at <= ? AND expires_at >= ? AND status IN ?",
		now.AddDate(0, 0, days), now.AddDate(0, 0, -30), []string{model.EntActive, model.EntExhausted, model.EntExpired}).
		Order("expires_at").Limit(500).Find(&ents).Error; err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(ents))
	for _, e := range ents {
		ids = append(ids, e.UserID)
	}
	names := map[string]string{}
	if len(ids) > 0 {
		var us []model.User
		db.Select("id", "username").Where("id IN ?", ids).Find(&us)
		for _, u := range us {
			names[u.ID] = u.Username
		}
	}
	out := make([]expiringRow, 0, len(ents))
	for _, e := range ents {
		name, ok := names[e.UserID]
		if !ok {
			continue // user deleted
		}
		out = append(out, expiringRow{EntitlementID: e.ID, UserID: e.UserID, Username: name, PlanName: e.Snapshot.V.Name, Status: e.Status, ExpiresAt: e.ExpiresAt})
	}
	return out, nil
}

func (m *module) assign(c *gin.Context) error {
	var in struct {
		PlanID   string     `json:"plan_id"`
		StartsAt *time.Time `json:"starts_at"`
		Priority *int       `json:"priority"`
		Remark   string     `json:"remark"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var u model.User
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&u).Error; err != nil {
		return err
	}
	var p model.Plan
	if err := m.d.DB.Where("id = ?", in.PlanID).Take(&p).Error; err != nil {
		return httpx.InvalidField("plan_id", "plan not found")
	}
	var e *model.UserEntitlement
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		e, err = plan.Assign(tx, u.ID, &p, plan.AssignInput{StartsAt: in.StartsAt, Priority: in.Priority, Remark: in.Remark, ActorID: auth.FromGin(c).ID})
		return err
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "entitlements.assign", ResourceType: "users", ResourceID: u.ID, Summary: u.Username + " ← " + p.Name, Err: err})
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	m.d.Bus.Publish("access.changed", map[string]any{"reason": "plan assigned", "user_id": u.ID})
	httpx.Created(c, e)
	return nil
}

func (m *module) entitlementAction(c *gin.Context) error {
	var e model.UserEntitlement
	if err := m.d.DB.Where("id = ?", c.Param("eid")).Take(&e).Error; err != nil {
		return err
	}
	var in struct {
		Days  int    `json:"days"`
		Bytes int64  `json:"bytes"`
		Note  string `json:"note"`
	}
	if c.Request.ContentLength > 0 {
		if err := httpx.Bind(c, &in); err != nil {
			return err
		}
	}
	actor := auth.FromGin(c).ID
	now := time.Now().UTC()
	action := c.Param("action")
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		switch action {
		case "renew":
			if in.Days <= 0 || in.Days > 36500 {
				return httpx.InvalidField("days", "must be 1..36500")
			}
			base := now
			if e.ExpiresAt != nil && e.ExpiresAt.After(now) {
				base = *e.ExpiresAt
			}
			t := base.AddDate(0, 0, in.Days)
			upd := map[string]any{"expires_at": t}
			if e.Status == model.EntExpired {
				upd["status"] = model.EntActive
				if !e.Unlimited && e.Used() >= e.TrafficLimit {
					upd["status"] = model.EntExhausted
				}
			}
			if err := tx.Model(&e).Updates(upd).Error; err != nil {
				return err
			}
			return tx.Create(&model.TrafficLedger{At: now, UserID: e.UserID, EntitlementID: e.ID, Kind: model.LedgerAdjust, Note: strings.TrimSpace(fmt.Sprintf("续期 %d 天 %s", in.Days, in.Note)), ActorID: actor}).Error
		case "add-traffic":
			if in.Bytes == 0 {
				return httpx.InvalidField("bytes", "must not be 0")
			}
			limit := e.TrafficLimit + in.Bytes
			if limit < 0 {
				limit = 0
			}
			upd := map[string]any{"traffic_limit": limit}
			if e.Status == model.EntExhausted && e.Used() < limit {
				upd["status"] = model.EntActive
			}
			if err := tx.Model(&e).Updates(upd).Error; err != nil {
				return err
			}
			return tx.Create(&model.TrafficLedger{At: now, UserID: e.UserID, EntitlementID: e.ID, Kind: model.LedgerAdjust, Note: strings.TrimSpace(fmt.Sprintf("流量额度 %s%s %s", sign(in.Bytes), plan.HumanBytes(abs64(in.Bytes)), in.Note)), ActorID: actor}).Error
		case "reset-traffic":
			return plan.Reset(tx, &e, now, actor, strings.TrimSpace("手动重置 "+in.Note))
		case "cancel":
			return tx.Model(&e).Update("status", model.EntCancelled).Error
		case "suspend":
			if e.Status != model.EntActive && e.Status != model.EntExhausted {
				return httpx.Conflict("only active entitlements can be suspended")
			}
			return tx.Model(&e).Update("status", model.EntSuspended).Error
		case "resume":
			if e.Status != model.EntSuspended {
				return httpx.Conflict("entitlement is not suspended")
			}
			st := model.EntActive
			if !e.Unlimited && e.Used() >= e.TrafficLimit {
				st = model.EntExhausted
			}
			return tx.Model(&e).Update("status", st).Error
		}
		return httpx.NotFound("action")
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "entitlements." + action, ResourceType: "users", ResourceID: e.UserID, Summary: entitlementLabel(m.d.DB, &e), Err: err})
	if err != nil {
		return err
	}
	m.d.Bus.Publish("access.changed", map[string]any{"reason": "entitlement " + action, "user_id": e.UserID})
	m.d.DB.Where("id = ?", e.ID).Take(&e)
	httpx.OK(c, e)
	return nil
}

// patchEntitlement edits priority, overrides and remark (user-level overrides
// take precedence over the plan snapshot).
func (m *module) patchEntitlement(c *gin.Context) error {
	var e model.UserEntitlement
	if err := m.d.DB.Where("id = ?", c.Param("eid")).Take(&e).Error; err != nil {
		return err
	}
	var in struct {
		Priority  *int                        `json:"priority"`
		Overrides *model.EntitlementOverrides `json:"overrides"`
		Remark    *string                     `json:"remark"`
		Reset     *model.ResetPolicy          `json:"reset"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	upd := map[string]any{}
	if in.Priority != nil {
		upd["priority"] = *in.Priority
	}
	if in.Overrides != nil {
		if in.Overrides.RatioNum > 0 && in.Overrides.RatioDen == 0 {
			return httpx.InvalidField("overrides.ratio_den", "must be > 0")
		}
		upd["overrides"] = model.J(*in.Overrides)
	}
	if in.Remark != nil {
		upd["remark"] = *in.Remark
	}
	if in.Reset != nil {
		upd["reset"] = model.J(*in.Reset)
		upd["next_reset_at"] = plan.NextReset(*in.Reset, time.Now().UTC(), e.StartsAt)
	}
	err := m.d.DB.Model(&e).Updates(upd).Error
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "entitlements.update", ResourceType: "users", ResourceID: e.UserID, Summary: entitlementLabel(m.d.DB, &e), Before: e, After: upd, Err: err})
	if err != nil {
		return err
	}
	m.d.Bus.Publish("access.changed", map[string]any{"reason": "entitlement updated"})
	m.d.DB.Where("id = ?", e.ID).Take(&e)
	httpx.OK(c, e)
	return nil
}

// syncPlan pushes plan changes to existing entitlements (usage is kept).
func (m *module) syncPlan(c *gin.Context) error {
	var p model.Plan
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&p).Error; err != nil {
		return err
	}
	var in struct {
		Mode string `json:"mode"` // new_only | existing
	}
	httpx.Bind(c, &in)
	if in.Mode != "existing" {
		httpx.OK(c, gin.H{"updated": 0, "note": "plan changes apply to new assignments only"})
		return nil
	}
	snap := plan.Snapshot(&p)
	var ents []model.UserEntitlement
	m.d.DB.Where("plan_id = ? AND status IN ?", p.ID, []string{model.EntActive, model.EntExhausted, model.EntPending, model.EntSuspended}).Find(&ents)
	n := 0
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		for _, e := range ents {
			upd := map[string]any{"snapshot": model.J(snap), "plan_version": p.Version, "traffic_limit": p.TrafficBytes,
				"unlimited": snap.Unlimited, "reset": p.Reset, "next_reset_at": plan.NextReset(p.Reset.V, time.Now().UTC(), e.StartsAt)}
			if e.Status == model.EntExhausted && (snap.Unlimited || e.Used() < p.TrafficBytes) {
				upd["status"] = model.EntActive
			}
			if e.Status == model.EntActive && !snap.Unlimited && e.Used() >= p.TrafficBytes {
				upd["status"] = model.EntExhausted
			}
			if err := tx.Model(&model.UserEntitlement{}).Where("id = ?", e.ID).Updates(upd).Error; err != nil {
				return err
			}
			n++
		}
		return nil
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "plans.sync", ResourceType: "plans", ResourceID: p.ID, Summary: fmt.Sprintf("同步 %d 个用户套餐", n), Err: err})
	if err != nil {
		return err
	}
	m.d.Bus.Publish("access.changed", map[string]any{"reason": "plan synced"})
	httpx.OK(c, gin.H{"updated": n})
	return nil
}

func (m *module) resetPassword(c *gin.Context) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if err := auth.ValidatePasswordPolicy(in.Password); err != nil {
		return httpx.InvalidField("password", err.Error())
	}
	h, err := auth.HashPassword(in.Password)
	if err != nil {
		return err
	}
	uid := c.Param("id")
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.User{}).Where("id = ?", uid).Update("password_hash", h)
		if res.RowsAffected == 0 {
			return httpx.NotFound("user")
		}
		return tx.Where("subject_kind = ? AND subject_id = ?", auth.KindUser, uid).Delete(&model.Session{}).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.reset_password", ResourceType: "users", ResourceID: uid, Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

// RotateCredentials replaces every proxy credential of a user (subscriptions
// must be refreshed by the client).
func RotateCredentials(db *gorm.DB, userID string) (int64, error) {
	var creds []model.UserCredential
	if err := db.Where("user_id = ?", userID).Find(&creds).Error; err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	for _, c := range creds {
		if err := db.Model(&model.UserCredential{}).Where("id = ?", c.ID).Updates(map[string]any{
			"uuid": secret.String(protocol.NewUUID()), "secret": secret.String(protocol.NewSecret()), "rotated_at": now}).Error; err != nil {
			return 0, err
		}
	}
	return int64(len(creds)), nil
}

func (m *module) rotateCredentials(c *gin.Context) error {
	n, err := RotateCredentials(m.d.DB, c.Param("id"))
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.rotate_credentials", ResourceType: "users", ResourceID: c.Param("id"), Summary: fmt.Sprintf("%d 个凭据", n), Err: err})
	if err != nil {
		return err
	}
	m.d.Bus.Publish("access.changed", map[string]any{"reason": "credentials rotated"})
	m.d.Bus.Publish("subscription.invalidate", map[string]any{"user_id": c.Param("id")})
	httpx.OK(c, gin.H{"rotated": n})
	return nil
}

func (m *module) resetSubscription(c *gin.Context) error {
	uid := c.Param("id")
	m.d.Bus.Publish("subscription.reset", map[string]any{"user_id": uid, "actor": auth.FromGin(c).ID})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.reset_subscription", ResourceType: "users", ResourceID: uid})
	httpx.NoContent(c)
	return nil
}

func (m *module) userNodes(c *gin.Context) error {
	uid := c.Param("id")
	snap, err := access.LoadForUser(m.d.DB, uid, time.Now().UTC())
	if err != nil {
		return err
	}
	grants := snap.UserNodes(uid)
	nodeIDs := make([]string, 0, len(grants))
	for nid := range grants {
		nodeIDs = append(nodeIDs, nid)
	}
	cache := node.PreloadUserBuildCache(m.d.DB, snap, uid, nodeIDs)
	type row struct {
		Node     *model.Node `json:"node"`
		Identity string      `json:"identity"`
		ShareURI string      `json:"share_uri"`
		Error    string      `json:"error,omitempty"`
	}
	var out []row
	for _, nid := range nodeIDs {
		n := snap.Nodes[nid]
		r := row{Node: n, Identity: access.Identity(uid, nid)}
		if spec, name, err := node.BuildForUserWithSnapshot(m.d.DB, snap, uid, nid, cache); err != nil {
			r.Error = err.Error()
		} else if node.ShareURI != nil {
			r.ShareURI, _ = node.ShareURI(name, spec)
		}
		out = append(out, r)
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.view_credentials", ResourceType: "users", ResourceID: uid})
	httpx.OK(c, out)
	return nil
}

// importUsers accepts JSON [{username,email,password,plan_id,group_id,remark}].
func (m *module) importUsers(c *gin.Context) error {
	var rows []createInput
	if err := httpx.Bind(c, &rows); err != nil {
		return err
	}
	if len(rows) == 0 || len(rows) > 5000 {
		return httpx.BadRequest("between 1 and 5000 users")
	}
	type res struct {
		Username string `json:"username"`
		ID       string `json:"id,omitempty"`
		Error    string `json:"error,omitempty"`
	}
	var out []res
	actor := auth.FromGin(c).ID
	for _, r := range rows {
		var u *model.User
		err := m.d.DB.Transaction(func(tx *gorm.DB) error {
			var err error
			u, err = CreateUser(tx, r, actor)
			return err
		})
		if err != nil {
			out = append(out, res{Username: r.Username, Error: err.Error()})
		} else {
			out = append(out, res{Username: r.Username, ID: u.ID})
			m.d.Bus.Publish(EventUserCreated, map[string]any{"user_id": u.ID})
		}
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.import", ResourceType: "users", Summary: fmt.Sprintf("%d 行", len(rows))})
	m.d.Bus.Publish("access.changed", map[string]any{"reason": "users imported"})
	httpx.OK(c, out)
	return nil
}

func (m *module) exportUsers(c *gin.Context) error {
	var users []model.User
	if err := m.d.DB.Order("created_at").Find(&users).Error; err != nil {
		return err
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="mahiru-users.csv"`)
	w := csv.NewWriter(c.Writer)
	w.Write([]string{"id", "username", "email", "status", "group_id", "created_at", "last_active_at", "remark"})
	for _, u := range users {
		la := ""
		if u.LastActiveAt != nil {
			la = u.LastActiveAt.Format(time.RFC3339)
		}
		w.Write([]string{u.ID, u.Username, model.Deref(u.Email), u.Status, model.Deref(u.GroupID), u.CreatedAt.Format(time.RFC3339), la, u.Remark})
	}
	w.Flush()
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "users.export", ResourceType: "users", Summary: strconv.Itoa(len(users)) + " 个用户"})
	return nil
}

// EventUserCreated is published with {"user_id"} after a user is created
// (by an administrator, an import or an invite link).
const EventUserCreated = "user.created"

// CreateUserPublic creates a self-registered user without a plan.
func CreateUserPublic(tx *gorm.DB, username, email, password string) (*model.User, error) {
	return CreateUser(tx, createInput{Username: username, Email: email, Password: password}, "")
}

// userSummary is a user with what the admin list shows about their active
// entitlements: plan names, billed traffic (limit -1 = unlimited) and the
// nearest expiry.
type userSummary struct {
	*model.User
	Plans        []string   `json:"plans"`
	TrafficUsed  int64      `json:"traffic_used"`
	TrafficLimit int64      `json:"traffic_limit"`
	ExpiresAt    *time.Time `json:"plan_expires_at"`
	MonthUp      int64      `json:"month_up"` // traffic this calendar month (the panel's time zone)
	MonthDown    int64      `json:"month_down"`
	// live presence: connections, IPs and speed now (absent = offline)
	Online *monitor.OnlineUser `json:"online,omitempty"`
}

func presentUser(db *gorm.DB, u *model.User) any {
	out := userSummary{User: u, Plans: []string{}}
	var ents []model.UserEntitlement
	db.Where("user_id = ? AND status = ?", u.ID, "active").Order("priority, created_at").Find(&ents)
	for i := range ents {
		e := &ents[i]
		out.Plans = append(out.Plans, e.Snapshot.V.Name)
		out.TrafficUsed += e.Used()
		switch {
		case out.TrafficLimit < 0:
		case e.Unlimited:
			out.TrafficLimit = -1
		default:
			out.TrafficLimit += e.TrafficLimit
		}
		if e.ExpiresAt != nil && (out.ExpiresAt == nil || e.ExpiresAt.Before(*out.ExpiresAt)) {
			out.ExpiresAt = e.ExpiresAt
		}
	}
	month := clock.MonthStart(time.Now())
	var sum struct{ Up, Down int64 }
	db.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND dim_id = ? AND ts >= ?", "day", model.DimUser, u.ID, month).
		Select("COALESCE(SUM(up),0) AS up, COALESCE(SUM(down),0) AS down").Scan(&sum)
	out.MonthUp, out.MonthDown = sum.Up, sum.Down
	out.Online = monitor.OnlineDetail(db)[u.ID]
	return out
}

func presentUsers(db *gorm.DB, items []model.User) []any {
	if len(items) == 0 {
		return []any{}
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	var ents []model.UserEntitlement
	db.Select("id", "user_id", "snapshot", "priority", "traffic_limit", "unlimited", "used_up", "used_down", "expires_at", "created_at").
		Where("user_id IN ? AND status = ?", ids, model.EntActive).Order("priority, created_at").Find(&ents)
	entsByUser := map[string][]*model.UserEntitlement{}
	for i := range ents {
		e := &ents[i]
		entsByUser[e.UserID] = append(entsByUser[e.UserID], e)
	}
	month := clock.MonthStart(time.Now())
	type trafficRow struct {
		DimID string
		Up    int64
		Down  int64
	}
	var tRows []trafficRow
	db.Model(&model.TrafficAggregate{}).
		Where("bucket = ? AND dim = ? AND dim_id IN ? AND ts >= ?", "day", model.DimUser, ids, month).
		Select("dim_id, COALESCE(SUM(up),0) AS up, COALESCE(SUM(down),0) AS down").
		Group("dim_id").
		Scan(&tRows)
	trafficByUser := make(map[string]trafficRow, len(tRows))
	for _, r := range tRows {
		trafficByUser[r.DimID] = r
	}
	online := monitor.OnlineDetail(db)
	out := make([]any, len(items))
	for i := range items {
		u := &items[i]
		s := userSummary{User: u, Plans: []string{}}
		for _, e := range entsByUser[u.ID] {
			s.Plans = append(s.Plans, e.Snapshot.V.Name)
			s.TrafficUsed += e.Used()
			switch {
			case s.TrafficLimit < 0:
			case e.Unlimited:
				s.TrafficLimit = -1
			default:
				s.TrafficLimit += e.TrafficLimit
			}
			if e.ExpiresAt != nil && (s.ExpiresAt == nil || e.ExpiresAt.Before(*s.ExpiresAt)) {
				s.ExpiresAt = e.ExpiresAt
			}
		}
		tr := trafficByUser[u.ID]
		s.MonthUp, s.MonthDown = tr.Up, tr.Down
		s.Online = online[u.ID]
		out[i] = s
	}
	return out
}

// planSummary is a plan with how many users currently hold it (active or
// used-up entitlements, counted once per user).
type planSummary struct {
	*model.Plan
	UsersCount int64 `json:"users_count"`
}

func presentPlan(db *gorm.DB, p *model.Plan) any {
	out := planSummary{Plan: p}
	db.Model(&model.UserEntitlement{}).Where("plan_id = ? AND status IN ?", p.ID, []string{model.EntActive, model.EntExhausted}).
		Distinct("user_id").Count(&out.UsersCount)
	return out
}

func presentPlans(db *gorm.DB, items []model.Plan) []any {
	if len(items) == 0 {
		return []any{}
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	var rows []struct {
		PlanID string
		Count  int64
	}
	db.Model(&model.UserEntitlement{}).
		Where("plan_id IN ? AND status IN ?", ids, []string{model.EntActive, model.EntExhausted}).
		Select("plan_id, COUNT(DISTINCT user_id) AS count").
		Group("plan_id").
		Scan(&rows)
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.PlanID] = r.Count
	}
	out := make([]any, len(items))
	for i := range items {
		out[i] = planSummary{Plan: &items[i], UsersCount: counts[items[i].ID]}
	}
	return out
}

// planNodesChanged reports whether a plan update changed its node scope or
// per-node limits, which must propagate immediately to existing entitlements.
func planNodesChanged(old, cur *model.Plan) bool {
	if old == nil {
		return false
	}
	return !slices.Equal(old.NodeIDs.V, cur.NodeIDs.V) ||
		!slices.Equal(old.NodeGroupIDs.V, cur.NodeGroupIDs.V) ||
		!nodeLimitsEqual(old.NodeLimits.V, cur.NodeLimits.V)
}

func nodeLimitsEqual(a, b map[string]model.NodeLimitOverride) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// syncPlanNodes copies a plan's node list, node groups and per-node limits
// into the snapshot of its current entitlements (everything else in the
// snapshot is kept).
func syncPlanNodes(tx *gorm.DB, p *model.Plan) error {
	var ents []model.UserEntitlement
	if err := tx.Where("plan_id = ? AND status IN ?", p.ID, []string{model.EntActive, model.EntExhausted, model.EntPending, model.EntSuspended}).
		Find(&ents).Error; err != nil {
		return err
	}
	for _, e := range ents {
		snap := e.Snapshot.V
		snap.NodeIDs, snap.NodeGroupIDs, snap.NodeLimits = p.NodeIDs.V, p.NodeGroupIDs.V, p.NodeLimits.V
		if err := tx.Model(&model.UserEntitlement{}).Where("id = ?", e.ID).Update("snapshot", model.J(snap)).Error; err != nil {
			return err
		}
	}
	return nil
}

func sign(n int64) string {
	if n < 0 {
		return "-"
	}
	return "+"
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// entitlementLabel names a user's plan for audit summaries: "alice · Basic 100G".
func entitlementLabel(db *gorm.DB, e *model.UserEntitlement) string {
	var u model.User
	name := "（已删除）"
	if db.Select("username").Where("id = ?", e.UserID).Take(&u).Error == nil && u.Username != "" {
		name = u.Username
	}
	return name + " · " + e.Snapshot.V.Name
}

// validNodeLimits checks per-node limits (节点限速): no negative values;
// entries that set nothing are dropped.
func validNodeLimits(m map[string]model.NodeLimitOverride) error {
	for id, o := range m {
		if (o.SpeedBps != nil && *o.SpeedBps < 0) || (o.ConnLimit != nil && *o.ConnLimit < 0) {
			return httpx.InvalidField("node_limits", "limits cannot be negative")
		}
		if o.SpeedBps == nil && o.ConnLimit == nil {
			delete(m, id)
		}
	}
	return nil
}
