// Package monitor provides the dashboard, traffic statistics queries, the
// realtime event stream (SSE), panel logs and data retention.
package monitor

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/quota"
	"mahiru/pkg/redact"
)

type module struct {
	d    *deps.Deps
	logs *Ring
}

// Ring is a bounded buffer of recent panel log lines (also an io.Writer).
type Ring struct {
	mu    sync.Mutex
	lines []string
	max   int
	part  strings.Builder
}

// NewRing creates a ring.
func NewRing(n int) *Ring { return &Ring{max: n} }

func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.part.Write(p)
	s := r.part.String()
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			break
		}
		r.lines = append(r.lines, redact.String(s[:i]))
		s = s[i+1:]
	}
	r.part.Reset()
	r.part.WriteString(s)
	if len(r.lines) > r.max {
		r.lines = r.lines[len(r.lines)-r.max:]
	}
	return len(p), nil
}

// Lines returns matching lines (most recent last).
func (r *Ring) Lines(level, q string, limit int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for i := len(r.lines) - 1; i >= 0 && len(out) < limit; i-- {
		l := r.lines[i]
		if level != "" && !strings.Contains(l, "level="+strings.ToUpper(level)) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(l), strings.ToLower(q)) {
			continue
		}
		out = append(out, l)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// Register mounts monitoring endpoints.
func Register(d *deps.Deps, logs *Ring) {
	m := &module{d: d, logs: logs}
	a := d.Admin
	a.GET("/dashboard/summary", auth.Perm("dashboard:read"), httpx.Handler(m.summary))
	a.GET("/dashboard/topology", auth.Perm("dashboard:read"), httpx.Handler(m.topology))
	a.GET("/user-stats", auth.Perm("users:read"), httpx.Handler(m.userStats))
	a.GET("/events/stream", m.stream)
	a.GET("/traffic/series", auth.Perm("traffic:read"), httpx.Handler(m.series))
	a.GET("/traffic/top", auth.Perm("traffic:read"), httpx.Handler(m.top))
	a.GET("/traffic/daily", auth.Perm("traffic:read"), httpx.Handler(m.daily))
	a.GET("/traffic/ledger", auth.Perm("traffic:read"), httpx.Handler(m.ledger))
	a.GET("/traffic/export", auth.Perm("traffic:read"), httpx.Handler(m.export))
	a.GET("/traffic/report/servers", auth.Perm("traffic:read"), httpx.Handler(m.reportServers))
	a.GET("/traffic/report/user", auth.Perm("traffic:read"), httpx.Handler(m.reportUser))
	a.GET("/traffic/report/node", auth.Perm("traffic:read"), httpx.Handler(m.reportNode))
	a.GET("/logs", auth.Perm("logs:read"), httpx.Handler(func(c *gin.Context) error {
		limit, _ := strconv.Atoi(c.DefaultQuery("limit", "500"))
		if limit <= 0 || limit > 5000 {
			limit = 500
		}
		httpx.OK(c, m.logs.Lines(c.Query("level"), c.Query("q"), limit))
		return nil
	}))
	d.Background(m.retention)
}

func parseRange(c *gin.Context, def time.Duration) (time.Time, time.Time) {
	to := time.Now().UTC()
	from := to.Add(-def)
	if v := c.Query("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			from = t.UTC()
		}
	}
	if v := c.Query("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			to = t.UTC()
		}
	}
	return from, to
}

type sums struct {
	Up, Down, Billed int64
}

func (m *module) sumAgg(bucket, dim, id string, from, to time.Time) sums {
	var s sums
	m.d.DB.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND dim_id = ? AND ts >= ? AND ts < ?", bucket, dim, id, from, to).
		Select("COALESCE(SUM(up),0) AS up, COALESCE(SUM(down),0) AS down, COALESCE(SUM(billed),0) AS billed").Scan(&s)
	return s
}

func (m *module) summary(c *gin.Context) error {
	db := m.d.DB
	now := time.Now().UTC()
	out := gin.H{}

	// Collapse per-status COUNT(*) queries into single-pass conditional aggregations.
	var uCnt struct {
		Total    int64
		Active   int64
		Disabled int64
		Banned   int64
	}
	db.Model(&model.User{}).Select(`
		COUNT(*) AS total,
		COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0) AS active,
		COALESCE(SUM(CASE WHEN status = 'disabled' THEN 1 ELSE 0 END), 0) AS disabled,
		COALESCE(SUM(CASE WHEN status = 'banned' THEN 1 ELSE 0 END), 0) AS banned
	`).Scan(&uCnt)
	var entState struct {
		Expired   int64
		Exhausted int64
	}
	db.Raw(`SELECT
		COALESCE(SUM(CASE WHEN EXISTS (SELECT 1 FROM user_entitlements e2 WHERE e2.user_id = u.id AND e2.status = 'expired') THEN 1 ELSE 0 END), 0) AS expired,
		COALESCE(SUM(CASE WHEN EXISTS (SELECT 1 FROM user_entitlements e2 WHERE e2.user_id = u.id AND e2.status = 'exhausted') THEN 1 ELSE 0 END), 0) AS exhausted
		FROM users u WHERE u.status = 'active' AND NOT EXISTS
		(SELECT 1 FROM user_entitlements e WHERE e.user_id = u.id AND e.status IN ('active','pending'))`).Scan(&entState)
	out["users"] = gin.H{"total": uCnt.Total, "active": uCnt.Active, "disabled": uCnt.Disabled, "banned": uCnt.Banned,
		"expired": entState.Expired, "exhausted": entState.Exhausted}

	var nCnt struct {
		Total       int64
		Available   int64
		Unhealthy   int64
		Maintenance int64
	}
	db.Model(&model.Node{}).Select(`
		COUNT(*) AS total,
		COALESCE(SUM(CASE WHEN enabled = ? AND maintenance = ? AND health <> 'unhealthy' THEN 1 ELSE 0 END), 0) AS available,
		COALESCE(SUM(CASE WHEN health = 'unhealthy' THEN 1 ELSE 0 END), 0) AS unhealthy,
		COALESCE(SUM(CASE WHEN maintenance = ? THEN 1 ELSE 0 END), 0) AS maintenance
	`, true, false, true).Scan(&nCnt)
	out["nodes"] = gin.H{"total": nCnt.Total, "available": nCnt.Available, "unhealthy": nCnt.Unhealthy, "maintenance": nCnt.Maintenance}

	var cCnt struct {
		Total  int64
		Active int64
		Failed int64
	}
	db.Model(&model.ForwardChain{}).Select(`
		COUNT(*) AS total,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS active,
		COALESCE(SUM(CASE WHEN status IN (?, ?) THEN 1 ELSE 0 END), 0) AS failed
	`, model.ChainActive, model.ChainPartialFail, model.ChainError).Scan(&cCnt)
	out["chains"] = gin.H{"total": cCnt.Total, "active": cCnt.Active, "failed": cCnt.Failed}

	// Single servers query feeds server counts, resources, live rates, server_quota and online.
	var servers []model.Server
	db.Select("id", "name", "status", "maintenance", "last_apply_error", "monthly_quota_bytes", "quota_used_bytes", "quota_mode", "quota_reset_day", "last_metrics").
		Order("name").Find(&servers)
	var srvOnline, srvOffline, srvPending, srvErr, srvMaint int64
	var rateUp, rateDown int64
	var resources []gin.H
	for _, s := range servers {
		switch s.Status {
		case model.ServerOnline:
			srvOnline++
		case model.ServerOffline:
			srvOffline++
		case model.ServerPending:
			srvPending++
		}
		if s.Status == model.ServerError || s.LastApplyError != "" {
			srvErr++
		}
		if s.Maintenance {
			srvMaint++
		}
		lm := s.LastMetrics.V
		r := gin.H{"server_id": s.ID, "name": s.Name, "status": s.Status}
		if lm != nil && s.Status == model.ServerOnline {
			rx, _ := lm["net_rx_rate"].(float64)
			tx, _ := lm["net_tx_rate"].(float64)
			// 速率 is what the users move: their proxy traffic, once each.
			// The network cards would count it twice and more: in and out of
			// every server it passes (a routed exit, a relay), and again on
			// tunnels such as WARP.
			if users, ok := lm["online"].(map[string]any); ok {
				for _, v := range users {
					u, _ := v.(map[string]any)
					up, _ := u["up_bps"].(float64)
					down, _ := u["down_bps"].(float64)
					rateUp += int64(up)
					rateDown += int64(down)
				}
			}
			r["cpu"] = lm["cpu"]
			r["rx_rate"], r["tx_rate"] = int64(rx), int64(tx)
			if mt, _ := lm["mem_total"].(float64); mt > 0 {
				mu, _ := lm["mem_used"].(float64)
				r["mem_pct"] = mu * 100 / mt
			}
			if dt, _ := lm["disk_total"].(float64); dt > 0 {
				du, _ := lm["disk_used"].(float64)
				r["disk_pct"] = du * 100 / dt
			}
			tc, _ := lm["tcp_conns"].(float64)
			uc, _ := lm["udp_conns"].(float64)
			r["conns"] = int64(tc + uc)
		}
		resources = append(resources, r)
	}
	out["servers"] = gin.H{"total": int64(len(servers)), "online": srvOnline, "offline": srvOffline, "pending": srvPending,
		"error": srvErr, "maintenance": srvMaint}
	out["resources"] = resources
	dayStart, monthStart := clock.DayStart(now), clock.MonthStart(now) // the panel's calendar (site time zone)
	today := m.sumAgg("day", model.DimTotal, "all", dayStart, now.Add(time.Hour))
	month := m.sumAgg("day", model.DimTotal, "all", monthStart, now.Add(time.Hour))
	total := m.sumAgg("day", model.DimTotal, "all", time.Unix(0, 0), now.Add(time.Hour))
	if m.d.Hub != nil {
		// the overview is open: agents report every 3 seconds, and the traffic
		// they counted but did not send in a batch yet is added live
		m.d.Hub.Watch()
		p, _ := m.d.Hub.Pending()
		today.Up, today.Down = today.Up+p.Up, today.Down+p.Down
		month.Up, month.Down = month.Up+p.Up, month.Down+p.Down
		total.Up, total.Down = total.Up+p.Up, total.Down+p.Down
	}
	out["traffic"] = gin.H{"rate_up": rateUp, "rate_down": rateDown, "today_up": today.Up, "today_down": today.Down,
		"month_up": month.Up, "month_down": month.Down, "total_up": total.Up, "total_down": total.Down}
	lite := c.Query("lite") == "1" || strings.EqualFold(c.Query("lite"), "true")
	if !lite {
		from := now.Add(-24 * time.Hour)
		if r := c.Query("range"); r == "7d" {
			from = now.Add(-7 * 24 * time.Hour)
		} else if r == "30d" {
			from = now.Add(-30 * 24 * time.Hour)
		}
		top := gin.H{}
		for key, dim := range map[string]string{"users": model.DimUser, "nodes": model.DimNode, "servers": model.DimServer,
			"outbounds": model.DimOutbound, "chains": model.DimChain} {
			top[key] = m.topRows(dim, from, now, 10)
		}
		out["top"] = top
		totals := gin.H{}
		for key, dim := range map[string]string{"users": model.DimUser, "nodes": model.DimNode, "servers": model.DimServer,
			"outbounds": model.DimOutbound, "chains": model.DimChain} {
			totals[key] = dimTotal(db, dim, from, now)
		}
		out["top_totals"] = totals
	}
	out["daily"] = dailyTraffic(db, now, 30)
	out["server_quota"] = serverQuotasFrom(servers, now)
	online := onlineUsersFrom(servers)
	devices := 0
	for _, n := range online {
		devices += n
	}
	out["online"] = gin.H{"users": len(online), "devices": devices}
	soon := now.Add(7 * 24 * time.Hour)
	var expiring []gin.H
	var exSrv []model.Server
	db.Select("id", "name", "expire_at").Where("expire_at IS NOT NULL AND expire_at < ?", soon).Order("expire_at").Limit(20).Find(&exSrv)
	for _, s := range exSrv {
		expiring = append(expiring, gin.H{"kind": "server", "id": s.ID, "name": s.Name, "expire_at": s.ExpireAt})
	}
	var certs []model.Certificate
	db.Select("id", "name", "not_after").Where("not_after IS NOT NULL AND not_after < ?", now.Add(30*24*time.Hour)).Order("not_after").Limit(20).Find(&certs)
	for _, ct := range certs {
		expiring = append(expiring, gin.H{"kind": "certificate", "id": ct.ID, "name": ct.Name, "expire_at": ct.NotAfter})
	}
	var ents []model.UserEntitlement
	db.Where("status = ? AND expires_at IS NOT NULL AND expires_at < ?", model.EntActive, soon).Order("expires_at").Limit(20).Find(&ents)
	for _, e := range ents {
		expiring = append(expiring, gin.H{"kind": "entitlement", "id": e.ID, "user_id": e.UserID, "name": e.Snapshot.V.Name, "expire_at": e.ExpiresAt})
	}
	out["expiring"] = expiring
	if !lite {
		var tasks []model.AgentTask
		db.Order("created_at desc").Limit(10).Find(&tasks)
		out["recent_tasks"] = tasks
	}
	var evs []model.AlertEvent
	db.Order("fired_at desc").Limit(10).Find(&evs)
	out["recent_events"] = evs
	httpx.OK(c, out)
	return nil
}

type topRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Up     int64  `json:"up"`
	Down   int64  `json:"down"`
	Billed int64  `json:"billed"`
}

func (m *module) topRows(dim string, from, to time.Time, limit int) []topRow {
	var rows []topRow
	bucket := "hour"
	if to.Sub(from) > 72*time.Hour {
		bucket = "day"
	}
	m.d.DB.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND ts >= ? AND ts < ?", bucket, dim, from, to).
		Select("dim_id AS id, SUM(up) AS up, SUM(down) AS down, SUM(billed) AS billed").Group("dim_id").
		Order("SUM(up)+SUM(down) DESC").Limit(limit).Scan(&rows)
	names := m.names(dim, rows)
	for i := range rows {
		rows[i].Name = names[rows[i].ID]
		if rows[i].Name == "" {
			rows[i].Name = rows[i].ID
		}
	}
	if rows == nil {
		rows = []topRow{}
	}
	return rows
}

func (m *module) names(dim string, rows []topRow) map[string]string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	out := map[string]string{}
	if len(ids) == 0 {
		return out
	}
	type nm struct{ ID, Name string }
	var list []nm
	switch dim {
	case model.DimUser:
		m.d.DB.Model(&model.User{}).Select("id, username AS name").Where("id IN ?", ids).Scan(&list)
	case model.DimNode:
		m.d.DB.Model(&model.Node{}).Select("id, name").Where("id IN ?", ids).Scan(&list)
	case model.DimServer:
		m.d.DB.Model(&model.Server{}).Select("id, name").Where("id IN ?", ids).Scan(&list)
	case model.DimOutbound:
		m.d.DB.Model(&model.Outbound{}).Select("id, name").Where("id IN ?", ids).Scan(&list)
	case model.DimChain:
		m.d.DB.Model(&model.ForwardChain{}).Select("id, name").Where("id IN ?", ids).Scan(&list)
	case model.DimForwardRule:
		m.d.DB.Model(&model.ForwardRule{}).Select("id, name").Where("id IN ?", ids).Scan(&list)
	case model.DimInbound:
		m.d.DB.Model(&model.Inbound{}).Select("id, name").Where("id IN ?", ids).Scan(&list)
	}
	for _, x := range list {
		out[x.ID] = x.Name
	}
	return out
}

var dims = map[string]bool{model.DimUser: true, model.DimNode: true, model.DimServer: true, model.DimInbound: true, model.DimOutbound: true,
	model.DimForwardRule: true, model.DimChain: true, model.DimIface: true, model.DimLink: true, model.DimPlan: true,
	model.DimEntitlement: true, model.DimTotal: true}

func (m *module) series(c *gin.Context) error {
	dim, id := c.Query("dim"), c.Query("id")
	if !dims[dim] {
		return httpx.InvalidField("dim", "unknown dimension")
	}
	if dim == model.DimTotal {
		id = "all"
	}
	bucket := c.DefaultQuery("bucket", "hour")
	if bucket != "hour" && bucket != "day" {
		return httpx.InvalidField("bucket", "hour or day")
	}
	from, to := parseRange(c, 24*time.Hour)
	var rows []model.TrafficAggregate
	if err := m.d.DB.Where("bucket = ? AND dim = ? AND dim_id = ? AND ts >= ? AND ts < ?", bucket, dim, id, from, to).Order("ts").Find(&rows).Error; err != nil {
		return err
	}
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

func (m *module) top(c *gin.Context) error {
	dim := c.Query("dim")
	if !dims[dim] {
		return httpx.InvalidField("dim", "unknown dimension")
	}
	from, to := parseRange(c, 24*time.Hour)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	httpx.OK(c, m.topRows(dim, from, to, limit))
	return nil
}

type ledgerRow struct {
	model.TrafficLedger
	NodeCount  int64 `json:"node_count,omitempty"`
	EntryCount int64 `json:"entry_count,omitempty"`
}

func (m *module) ledger(c *gin.Context) error {
	page, size := httpx.Page(c)
	base := m.d.DB.Model(&model.TrafficLedger{})
	for _, f := range []string{"user_id", "entitlement_id", "node_id", "server_id", "kind"} {
		if v := c.Query(f); v != "" {
			base = base.Where(f+" = ?", v)
		}
	}
	if v := c.Query("from"); v != "" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			base = base.Where("at >= ?", t.UTC())
		}
	}
	if v := c.Query("to"); v != "" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			base = base.Where("at < ?", t.UTC())
		}
	}

	if c.Query("group") == "hour" {
		grp := base.Group("at, user_id, kind, CASE WHEN kind = 'usage' THEN 0 ELSE id END")
		var total int64
		if err := m.d.DB.Table("(?) AS grouped_ledger", grp.Session(&gorm.Session{}).Select("1")).Count(&total).Error; err != nil {
			return err
		}
		var rows []ledgerRow
		err := grp.Session(&gorm.Session{}).Select(`
			MAX(id) AS id,
			at,
			user_id,
			CASE WHEN kind = 'usage' THEN '' ELSE MAX(entitlement_id) END AS entitlement_id,
			CASE WHEN kind = 'usage' THEN '' ELSE MAX(node_id) END AS node_id,
			CASE WHEN kind = 'usage' THEN '' ELSE MAX(server_id) END AS server_id,
			'' AS batch_id,
			kind,
			SUM(raw_up) AS raw_up,
			SUM(raw_down) AS raw_down,
			SUM(billed_up) AS billed_up,
			SUM(billed_down) AS billed_down,
			CASE WHEN kind = 'usage' THEN '' ELSE MAX(note) END AS note,
			CASE WHEN kind = 'usage' THEN '' ELSE MAX(actor_id) END AS actor_id,
			COUNT(DISTINCT CASE WHEN node_id <> '' THEN node_id END) AS node_count,
			COUNT(*) AS entry_count
		`).Order("at desc, MAX(id) desc").Offset((page - 1) * size).Limit(size).Scan(&rows).Error
		if err != nil {
			return err
		}
		if rows == nil {
			rows = []ledgerRow{}
		}
		httpx.List(c, rows, httpx.Meta{Page: page, PageSize: size, Total: total})
		return nil
	}

	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return err
	}
	order := "at desc, id desc"
	if c.Query("sort") == "traffic" {
		order = "(raw_up + raw_down) desc, (billed_up + billed_down) desc, id desc"
	}
	var rows []model.TrafficLedger
	if err := base.Session(&gorm.Session{}).Order(order).Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return err
	}
	httpx.List(c, rows, httpx.Meta{Page: page, PageSize: size, Total: total})
	return nil
}

func (m *module) export(c *gin.Context) error {
	dim := c.Query("dim")
	if !dims[dim] {
		return httpx.InvalidField("dim", "unknown dimension")
	}
	from, to := parseRange(c, 30*24*time.Hour)
	var rows []model.TrafficAggregate
	if err := m.d.DB.Where("bucket = ? AND dim = ? AND ts >= ? AND ts < ?", "day", dim, from, to).Order("ts, dim_id").Find(&rows).Error; err != nil {
		return err
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="mahiru-traffic-%s.csv"`, dim))
	w := csv.NewWriter(c.Writer)
	w.Write([]string{"date", "dim", "id", "up_bytes", "down_bytes", "billed_bytes"})
	for _, r := range rows {
		w.Write([]string{r.TS.Format("2006-01-02"), r.Dim, r.DimID, strconv.FormatInt(r.Up, 10), strconv.FormatInt(r.Down, 10), strconv.FormatInt(r.Billed, 10)})
	}
	w.Flush()
	return nil
}

func (m *module) topology(c *gin.Context) error {
	var servers []model.Server
	m.d.DB.Select("id", "name", "status", "region", "comm_address", "public_ipv4", "public_ipv6", "last_metrics").Find(&servers)
	var nodes []gin.H
	for _, s := range servers {
		n := gin.H{"id": s.ID, "kind": "server", "name": s.Name, "status": s.Status, "region": s.Region}
		if lm := s.LastMetrics.V; lm != nil {
			n["cpu"], n["rx_rate"], n["tx_rate"] = lm["cpu"], lm["net_rx_rate"], lm["net_tx_rate"]
			if mt, _ := lm["mem_total"].(float64); mt > 0 {
				mu, _ := lm["mem_used"].(float64)
				n["mem_pct"] = mu * 100 / mt
			}
		}
		nodes = append(nodes, n)
	}
	var edges []gin.H
	seen := map[string]bool{}
	var rules []model.ForwardRule
	m.d.DB.Where("chain_id IS NOT NULL AND enabled = ?", true).Find(&rules)
	// a chain link is unhealthy only when its chain failed
	chainBad := map[string]bool{}
	var chains []model.ForwardChain
	m.d.DB.Select("id", "status").Find(&chains)
	for _, ch := range chains {
		chainBad[ch.ID] = ch.Status == model.ChainError || ch.Status == model.ChainRollingBack
	}
	addrToServer := map[string]string{}
	for _, s := range servers {
		for _, a := range []string{s.CommAddress, s.PublicIPv4, s.PublicIPv6} {
			if a != "" {
				addrToServer[a] = s.ID
			}
		}
	}
	for _, r := range rules {
		for _, t := range r.Targets.V {
			to := addrToServer[t.Address]
			if to == "" {
				to = "ext:" + t.Address
				if !seen[to] {
					nodes = append(nodes, gin.H{"id": to, "kind": "external", "name": t.Address, "status": "unknown"})
					seen[to] = true
				}
			}
			key := r.ServerID + ">" + to
			if seen[key] {
				continue
			}
			seen[key] = true
			edges = append(edges, gin.H{"id": key, "from": r.ServerID, "to": to, "kind": "chain", "ref_id": model.Deref(r.ChainID),
				"healthy": !chainBad[model.Deref(r.ChainID)]})
		}
	}
	var outs []model.Outbound
	m.d.DB.Where("kind = ? AND landing_server_id IS NOT NULL", model.OutboundLanding).Find(&outs)
	for _, o := range outs {
		from := model.Deref(o.ServerID)
		to := model.Deref(o.LandingServerID)
		if from == "" || to == "" {
			continue
		}
		key := from + ">" + to + ":landing"
		if !seen[key] {
			seen[key] = true
			edges = append(edges, gin.H{"id": key, "from": from, "to": to, "kind": "landing", "ref_id": o.ID, "healthy": o.Enabled})
		}
	}
	var links []model.PrivateLink
	m.d.DB.Find(&links)
	for _, l := range links {
		edges = append(edges, gin.H{"id": l.ID, "from": l.ServerAID, "to": l.ServerBID, "kind": "private_link", "ref_id": l.ID, "healthy": l.Status == "up"})
	}
	// every node hangs from the server it runs on (external nodes have none)
	var ns []model.Node
	m.d.DB.Where("enabled = ? AND type <> ?", true, model.NodeExternal).Order("sort, name").Find(&ns)
	ibServer := map[string]string{}
	var ibs []model.Inbound
	m.d.DB.Select("id", "server_id", "protocol").Find(&ibs)
	ibProto := map[string]string{}
	for _, ib := range ibs {
		ibServer[ib.ID] = ib.ServerID
		ibProto[ib.ID] = ib.Protocol
	}
	known := map[string]bool{}
	for _, s := range servers {
		known[s.ID] = true
	}
	for _, n := range ns {
		sid := model.Deref(n.ServerID)
		if sid == "" {
			sid = ibServer[model.Deref(n.InboundID)]
		}
		if !known[sid] {
			continue
		}
		status := n.Health
		if n.Maintenance {
			status = "maintenance"
		}
		nodes = append(nodes, gin.H{"id": n.ID, "kind": "node", "name": n.Name, "status": status, "server_id": sid,
			"protocol": ibProto[model.Deref(n.InboundID)], "latency_ms": n.LatencyMs})
		edges = append(edges, gin.H{"id": "node:" + n.ID, "from": sid, "to": n.ID, "kind": "node", "ref_id": n.ID, "healthy": n.Health != "unhealthy"})
	}
	if nodes == nil {
		nodes = []gin.H{}
	}
	if edges == nil {
		edges = []gin.H{}
	}
	httpx.OK(c, gin.H{"nodes": nodes, "edges": edges})
	return nil
}

var streamTopics = []string{"server.", "task.", "deploy", "chain.", "alert", "traffic.", "live_conns", "access.changed", "resource."}

var resourcePerms = map[string]string{
	"roles":                  "roles:read",
	"admins":                 "admins:read",
	"api-tokens":             "api_tokens:read",
	"backups":                "backups:read",
	"certificates":           "certificates:read",
	"dns-providers":          "dns:read",
	"dns-policies":           "dns:read",
	"domains":                "domains:read",
	"dns-records":            "domains:read",
	"external-subscriptions": "external:read",
	"external-nodes":         "external:read",
	"forward-rules":          "forwards:read",
	"forward-chains":         "chains:read",
	"inbounds":               "inbounds:read",
	"private-links":          "private_links:read",
	"wireguard-interfaces":   "wireguard:read",
	"wireguard-peers":        "wireguard:read",
	"nginx-services":         "nginx:read",
	"nodes":                  "nodes:read",
	"node-groups":            "node_groups:read",
	"notification-channels":  "notifications:read",
	"alert-rules":            "alerts:read",
	"alert-events":           "alerts:read",
	"announcements":          "announcements:read",
	"outbounds":              "outbounds:read",
	"routing-policies":       "routing:read",
	"routing-rules":          "routing:read",
	"user-exits":             "user_exits:read",
	"lb-policies":            "lb_policies:read",
	"rule-sets":              "rule_sets:read",
	"server-groups":          "servers:read",
	"servers":                "servers:read",
	"server-addresses":       "servers:read",
	"core-instances":         "cores:read",
	"tasks":                  "tasks:read",
	"speedtest-tasks":        "speedtests:read",
	"speedtest-results":      "speedtests:read",
	"subscriptions":          "subscriptions:read",
	"subscription-templates": "sub_templates:read",
	"users":                  "users:read",
	"plans":                  "plans:read",
}

func resourceReadPerm(res string) string {
	if p, ok := resourcePerms[res]; ok {
		return p
	}
	if res == "" {
		return ""
	}
	return strings.ReplaceAll(res, "-", "_") + ":read"
}

// allowStreamTopic reports whether principal p may receive an SSE event on topic.
func allowStreamTopic(p *auth.Principal, topic string) bool {
	if p == nil {
		return false
	}
	matched := false
	for _, prefix := range streamTopics {
		if strings.HasPrefix(topic, prefix) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	switch {
	case topic == "traffic.monitor" || topic == "traffic.live" || topic == "live_conns" || strings.HasPrefix(topic, "live_conns."):
		// what users visit is only for admins allowed to monitor traffic
		return p.Has("traffic:monitor")
	case strings.HasPrefix(topic, "traffic."):
		return p.Has("traffic:read") || p.Has("traffic:monitor") || p.Has("dashboard:read")
	case strings.HasPrefix(topic, "server."):
		return p.Has("servers:read") || p.Has("dashboard:read")
	case strings.HasPrefix(topic, "task."):
		return p.Has("tasks:read") || p.Has("dashboard:read")
	case topic == "deploy" || strings.HasPrefix(topic, "deploy.") || strings.HasPrefix(topic, "chain."):
		if strings.HasPrefix(topic, "deploy.chain") || strings.HasPrefix(topic, "chain.") {
			return p.Has("chains:read") || p.Has("dashboard:read")
		}
		return p.Has("chains:read") || p.Has("servers:read") || p.Has("dashboard:read")
	case topic == "alert" || strings.HasPrefix(topic, "alert."):
		return p.Has("alerts:read") || p.Has("dashboard:read")
	case strings.HasPrefix(topic, "resource."):
		res := strings.TrimPrefix(topic, "resource.")
		if perm := resourceReadPerm(res); perm != "" && p.Has(perm) {
			return true
		}
		return p.Has("dashboard:read")
	default:
		return p.Has("dashboard:read")
	}
}

// stream pushes realtime events to the browser (SSE).
func (m *module) stream(c *gin.Context) {
	principal := auth.FromGin(c)
	ch, cancel := m.d.Bus.Subscribe("", 256)
	defer cancel()
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	fmt.Fprint(c.Writer, ": connected\n\n")
	c.Writer.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	c.Stream(func(w io.Writer) bool {
		select {
		case <-c.Request.Context().Done():
			return false
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			return true
		case ev := <-ch:
			if !allowStreamTopic(principal, ev.Topic) {
				return true
			}
			b, err := json.Marshal(map[string]any{"topic": ev.Topic, "at": ev.At, "data": ev.Data})
			if err != nil {
				return true
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
			return true
		}
	})
}

// retention compacts and prunes historical data hourly.
func (m *module) retention(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		site := m.d.Settings.Site()
		now := time.Now().UTC()
		db := m.d.DB
		// a new quota cycle may have begun on a server without traffic
		quota.RefreshAll(db, now)
		// compact raw metrics older than 48h into hourly averages, then drop raw
		cut := now.Add(-48 * time.Hour).Truncate(time.Hour)
		_ = rollupMetrics(db, cut)
		mdays := site.MetricsRetainDays
		if mdays <= 0 {
			mdays = 7
		}
		db.Where("ts < ?", now.AddDate(0, 0, -mdays)).Delete(&model.ServerMetric{})
		db.Where("at < ?", now.AddDate(0, 0, -7)).Delete(&model.HealthCheckResult{})
		db.Where("bucket = ? AND ts < ?", "hour", now.AddDate(0, 0, -31)).Delete(&model.TrafficAggregate{})
		if d := site.TrafficRetainDays; d > 0 {
			db.Where("at < ?", now.AddDate(0, 0, -d)).Delete(&model.TrafficLedger{})
			db.Where("hour < ?", now.AddDate(0, 0, -d)).Delete(&model.TrafficIPRecord{})
			db.Where("bucket = ? AND ts < ?", "day", now.AddDate(0, 0, -max(d, 730))).Delete(&model.TrafficAggregate{})
		}
		db.Where("received_at < ?", now.AddDate(0, 0, -30)).Delete(&model.TrafficBatch{})
		if d := site.AuditRetainDays; d > 0 {
			db.Where("created_at < ?", now.AddDate(0, 0, -d)).Delete(&model.AuditLog{})
			db.Where("at < ?", now.AddDate(0, 0, -d)).Delete(&model.LoginLog{})
		}
		db.Where("expires_at < ?", now).Delete(&model.Session{})
		db.Where("expires_at < ?", now.Add(-24*time.Hour)).Delete(&model.RegistrationToken{})
		db.Where("expires_at < ?", now.AddDate(0, 0, -7)).Delete(&model.UserInvite{})
		mon := site.MonitorRetainDays
		if mon <= 0 {
			mon = 7
		}
		db.Where("hour < ?", now.AddDate(0, 0, -mon)).Delete(&model.TrafficMonitorRecord{})
		db.Where("finished_at IS NOT NULL AND finished_at < ?", now.AddDate(0, 0, -90)).Delete(&model.AgentTask{})
	}
}

func rollupMetrics(db *gorm.DB, cut time.Time) error {
	err := db.Exec(`INSERT INTO server_metrics (server_id, ts, cpu, load1, mem_used, mem_total, swap_used, swap_total, disk_used, disk_total, net_rx_rate, net_tx_rate, tcp_conns, udp_conns, bucket)
		SELECT server_id, MIN(ts), AVG(cpu), AVG(load1), CAST(AVG(mem_used) AS BIGINT), MAX(mem_total), CAST(AVG(swap_used) AS BIGINT), MAX(swap_total),
		CAST(AVG(disk_used) AS BIGINT), MAX(disk_total), CAST(AVG(net_rx_rate) AS BIGINT), CAST(AVG(net_tx_rate) AS BIGINT),
		CAST(AVG(tcp_conns) AS BIGINT), CAST(AVG(udp_conns) AS BIGINT), '1h'
		FROM server_metrics WHERE bucket = 'raw' AND ts < ? GROUP BY server_id, `+hourExpr(db.Dialector.Name()), cut).Error
	if err != nil {
		slog.Error("metrics rollup failed; raw metrics retained", "err", err)
		return err
	}
	return db.Where("bucket = ? AND ts < ?", "raw", cut).Delete(&model.ServerMetric{}).Error
}

func hourExpr(dialect string) string {
	if dialect == "postgres" {
		return "date_trunc('hour', ts)"
	}
	return "strftime('%Y-%m-%d %H', ts)"
}
