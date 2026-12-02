package monitor

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/clock"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
)

// 流量统计, like miaomiaowux's 流量明细: what each server's network moved
// and what that was (users' node traffic, internal links, forwarding, speed
// tests, the rest), one user's traffic over a plan period (servers, nodes,
// days, client IPs) and one node's (days, users). Days are the browser's:
// ?tz= is its offset from UTC in minutes, ?from= and ?to= are its dates
// (YYYY-MM-DD, both included).

// reportRange is a span of local days.
type reportRange struct {
	loc      *time.Location
	from, to time.Time // [from, to) in UTC
	days     []string  // YYYY-MM-DD, local
}

func newRange(loc *time.Location, from, to time.Time) reportRange {
	r := reportRange{loc: loc, from: from.UTC(), to: to.UTC()}
	for d := from.In(loc); d.Before(to); d = d.AddDate(0, 0, 1) {
		r.days = append(r.days, d.Format("2006-01-02"))
	}
	return r
}

func (r reportRange) day(t time.Time) string { return t.In(r.loc).Format("2006-01-02") }

// parseDays reads ?tz, ?from, ?to; the default is the last 30 days up to today.
func parseDays(c *gin.Context) reportRange {
	// the browser's offset, else the panel's time zone
	loc := clock.Loc()
	if tz, err := strconv.Atoi(c.Query("tz")); err == nil && tz >= -14*60 && tz <= 14*60 {
		loc = time.FixedZone("", tz*60)
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	from, to := today.AddDate(0, 0, -29), today.AddDate(0, 0, 1)
	if t, err := time.ParseInLocation("2006-01-02", c.Query("from"), loc); err == nil {
		from = t
	}
	if t, err := time.ParseInLocation("2006-01-02", c.Query("to"), loc); err == nil {
		to = t.AddDate(0, 0, 1)
	}
	if !to.After(from) {
		to = from.AddDate(0, 0, 1)
	}
	if to.Sub(from) > 400*24*time.Hour {
		from = to.AddDate(0, 0, -400)
	}
	return newRange(loc, from, to)
}

// aggRows are a dimension's counters in r: hourly ones while they are kept
// (so days follow the browser's time zone), daily ones (the panel's
// calendar days) before that.
func aggRows(db *gorm.DB, r reportRange, dim string, ids []string) []model.TrafficAggregate {
	q := func(bucket string, from, to time.Time) []model.TrafficAggregate {
		var rows []model.TrafficAggregate
		if !to.After(from) {
			return nil
		}
		w := db.Select("dim_id", "ts", "up", "down", "billed").Where("bucket = ? AND dim = ? AND ts >= ? AND ts < ?", bucket, dim, from, to)
		if ids != nil {
			w = w.Where("dim_id IN ?", append(ids, ""))
		}
		w.Find(&rows)
		return rows
	}
	hourly := clock.DayStart(time.Now().AddDate(0, 0, -30))
	if !r.from.Before(hourly) {
		return q("hour", r.from, r.to)
	}
	split := hourly
	if r.to.Before(split) {
		split = r.to
	}
	return append(q("day", r.from, split), q("hour", split, r.to)...)
}

// trafficParts is traffic split by what it was (bytes, up + down).
type trafficParts struct {
	Iface   int64 `json:"iface"`   // the server's network interfaces
	Node    int64 `json:"node"`    // users through nodes
	Link    int64 `json:"link"`    // internal links (landing, chains)
	Forward int64 `json:"forward"` // port forwarding
	Probe   int64 `json:"probe"`   // speed tests
	Other   int64 `json:"other"`   // the rest of the interface traffic
}

func (p *trafficParts) add(o trafficParts) {
	p.Iface += o.Iface
	p.Node += o.Node
	p.Link += o.Link
	p.Forward += o.Forward
	p.Probe += o.Probe
	p.Other += o.Other
}

// settle derives Other; without interface counters the interface total is
// what is known.
func (p *trafficParts) settle() {
	known := p.Node + p.Link + p.Forward + p.Probe
	if p.Iface < known {
		p.Iface = known
	}
	p.Other = p.Iface - known
}

type rankItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Up     int64  `json:"up"`
	Down   int64  `json:"down"`
	Billed int64  `json:"billed"`
}

func (it *rankItem) add(up, down, billed int64) {
	it.Up += up
	it.Down += down
	it.Billed += billed
}

func ranked(m map[string]*rankItem, names map[string]string, limit int) []rankItem {
	out := make([]rankItem, 0, len(m))
	for id, it := range m {
		it.ID = id
		if it.Name == "" {
			it.Name = names[id]
		}
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].Up+out[i].Down, out[j].Up+out[j].Down; a != b {
			return a > b
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func nameMap(db *gorm.DB, mdl any, col string, ids []string) map[string]string {
	out := map[string]string{}
	if len(ids) == 0 {
		return out
	}
	var rows []struct{ ID, Name string }
	db.Model(mdl).Select("id, "+col+" AS name").Where("id IN ?", ids).Scan(&rows)
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- servers ----------------------------------------------------------------

type serverReport struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Deleted    bool         `json:"deleted,omitempty"`
	QuotaBytes int64        `json:"quota_bytes"`
	QuotaUsed  int64        `json:"quota_used"`
	CycleStart *time.Time   `json:"cycle_start,omitempty"`
	Parts      trafficParts `json:"parts"`
	Days       []dayParts   `json:"days"`
	Nodes      []rankItem   `json:"nodes"`
	Users      []rankItem   `json:"users"`
}

type dayParts struct {
	Day string `json:"day"`
	trafficParts
}

func (m *module) reportServers(c *gin.Context) error {
	db := m.d.DB
	r := parseDays(c)
	// server -> day -> parts
	acc := map[string]map[string]*trafficParts{}
	at := func(sid, day string) *trafficParts {
		d := acc[sid]
		if d == nil {
			d = map[string]*trafficParts{}
			acc[sid] = d
		}
		p := d[day]
		if p == nil {
			p = &trafficParts{}
			d[day] = p
		}
		return p
	}
	for _, a := range aggRows(db, r, model.DimServer, nil) {
		at(a.DimID, r.day(a.TS)).Node += a.Up + a.Down
	}
	for _, a := range aggRows(db, r, model.DimIface, nil) {
		sid, iface, ok := strings.Cut(a.DimID, "/")
		if !ok || iface == "lo" || strings.HasPrefix(iface, "mh") || strings.HasPrefix(iface, "docker") || strings.HasPrefix(iface, "veth") {
			continue
		}
		at(sid, r.day(a.TS)).Iface += a.Up + a.Down
	}
	if rows := aggRows(db, r, model.DimForwardRule, nil); len(rows) > 0 {
		owner := map[string]string{}
		var rules []model.ForwardRule
		db.Select("id", "server_id").Find(&rules)
		for _, f := range rules {
			owner[f.ID] = f.ServerID
		}
		for _, a := range rows {
			if sid := owner[a.DimID]; sid != "" {
				at(sid, r.day(a.TS)).Forward += a.Up + a.Down
			}
		}
	}
	if rows := aggRows(db, r, model.DimLink, nil); len(rows) > 0 {
		// a link is counted where it lands: a landing outbound's server, a
		// speed-test credential's node's server
		where, probe := linkServers(db)
		for _, a := range rows {
			if sid := where[a.DimID]; sid != "" {
				if probe[a.DimID] {
					at(sid, r.day(a.TS)).Probe += a.Up + a.Down
				} else {
					at(sid, r.day(a.TS)).Link += a.Up + a.Down
				}
			}
		}
	}
	var servers []model.Server
	db.Select("id", "name", "monthly_quota_bytes", "quota_used_bytes", "quota_cycle_start").Order("name").Find(&servers)
	byID := map[string]*model.Server{}
	for i := range servers {
		byID[servers[i].ID] = &servers[i]
		if acc[servers[i].ID] == nil {
			acc[servers[i].ID] = map[string]*trafficParts{}
		}
	}
	// nodes and users per server, from the ledger
	type lrow struct {
		ServerID, NodeID, UserID string
		Up, Down, Billed         int64
	}
	var lrows []lrow
	db.Model(&model.TrafficLedger{}).Select("server_id, node_id, user_id, SUM(raw_up) AS up, SUM(raw_down) AS down, SUM(billed_up + billed_down) AS billed").
		Where("kind = ? AND at >= ? AND at < ? AND user_id <> ''", model.LedgerUsage, r.from, r.to).Group("server_id, node_id, user_id").Scan(&lrows)
	nodesOf, usersOf := map[string]map[string]*rankItem{}, map[string]map[string]*rankItem{}
	nodeIDs, userIDs := map[string]bool{}, map[string]bool{}
	for _, l := range lrows {
		for _, x := range []struct {
			m  map[string]map[string]*rankItem
			id string
		}{{nodesOf, l.NodeID}, {usersOf, l.UserID}} {
			if x.m[l.ServerID] == nil {
				x.m[l.ServerID] = map[string]*rankItem{}
			}
			it := x.m[l.ServerID][x.id]
			if it == nil {
				it = &rankItem{}
				x.m[l.ServerID][x.id] = it
			}
			it.add(l.Up, l.Down, l.Billed)
		}
		nodeIDs[l.NodeID], userIDs[l.UserID] = true, true
	}
	nodeNames := nameMap(db, &model.Node{}, "name", keys(nodeIDs))
	userNames := nameMap(db, &model.User{}, "username", keys(userIDs))

	total := trafficParts{}
	daily := map[string]*trafficParts{}
	out := []serverReport{}
	for _, sid := range keys(acc) {
		sr := serverReport{ID: sid, Days: []dayParts{}}
		if s := byID[sid]; s != nil {
			sr.Name, sr.QuotaBytes, sr.QuotaUsed, sr.CycleStart = s.Name, s.MonthlyQuotaBytes, s.QuotaUsedBytes, s.QuotaCycleStart
		} else {
			sr.Name, sr.Deleted = sid, true
		}
		for _, day := range r.days {
			p := trafficParts{}
			if v := acc[sid][day]; v != nil {
				p = *v
			}
			p.settle()
			sr.Parts.add(p)
			sr.Days = append(sr.Days, dayParts{Day: day, trafficParts: p})
			if daily[day] == nil {
				daily[day] = &trafficParts{}
			}
			daily[day].add(p)
		}
		if sr.Deleted && sr.Parts.Iface == 0 {
			continue
		}
		sr.Nodes, sr.Users = ranked(nodesOf[sid], nodeNames, 10), ranked(usersOf[sid], userNames, 10)
		total.add(sr.Parts)
		out = append(out, sr)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Parts.Iface > out[j].Parts.Iface })
	days := make([]dayParts, 0, len(r.days))
	for _, day := range r.days {
		p := trafficParts{}
		if v := daily[day]; v != nil {
			p = *v
		}
		days = append(days, dayParts{Day: day, trafficParts: p})
	}
	httpx.OK(c, gin.H{"from": r.days[0], "to": r.days[len(r.days)-1], "total": total, "days": days, "servers": out})
	return nil
}

// linkServers maps link credentials to the server their traffic lands on;
// probe marks speed-test credentials.
func linkServers(db *gorm.DB) (map[string]string, map[string]bool) {
	where, probe := map[string]string{}, map[string]bool{}
	var lcs []model.LinkCredential
	db.Select("id", "owner_kind", "owner_id").Find(&lcs)
	var outs []model.Outbound
	db.Select("id", "landing_server_id", "landing_inbound_id").Where("link_credential_id IS NOT NULL").Find(&outs)
	outServer := map[string]string{}
	var inboundIDs []string
	for _, o := range outs {
		outServer[o.ID] = model.Deref(o.LandingServerID)
		if outServer[o.ID] == "" && model.Deref(o.LandingInboundID) != "" {
			inboundIDs = append(inboundIDs, model.Deref(o.LandingInboundID))
		}
	}
	ibServer := map[string]string{}
	if len(inboundIDs) > 0 {
		var ibs []model.Inbound
		db.Select("id", "server_id").Where("id IN ?", inboundIDs).Find(&ibs)
		for _, ib := range ibs {
			ibServer[ib.ID] = ib.ServerID
		}
	}
	for _, o := range outs {
		if outServer[o.ID] == "" {
			outServer[o.ID] = ibServer[model.Deref(o.LandingInboundID)]
		}
	}
	nodeServer := map[string]string{}
	var nodes []model.Node
	db.Select("id", "server_id").Where("server_id IS NOT NULL").Find(&nodes)
	for _, n := range nodes {
		nodeServer[n.ID] = model.Deref(n.ServerID)
	}
	for _, lc := range lcs {
		switch lc.OwnerKind {
		case "outbound":
			where[lc.ID] = outServer[lc.OwnerID]
		case "probe":
			where[lc.ID], probe[lc.ID] = nodeServer[lc.OwnerID], true
		}
	}
	return where, probe
}

// ---- one user ---------------------------------------------------------------

type userDay struct {
	Day    string `json:"day"`
	Up     int64  `json:"up"`
	Down   int64  `json:"down"`
	Billed int64  `json:"billed"`
}

type userServer struct {
	rankItem
	Nodes []rankItem `json:"nodes"`
}

type userIP struct {
	IP    string    `json:"ip"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
	Hours int       `json:"hours"` // hours in which it was seen
	Up    int64     `json:"up"`
	Down  int64     `json:"down"`
}

type userPlan struct {
	Name      string     `json:"name"`
	Used      int64      `json:"used"` // billed, this period
	Limit     int64      `json:"limit"`
	Unlimited bool       `json:"unlimited"`
	Start     time.Time  `json:"start"`
	End       *time.Time `json:"end,omitempty"` // next reset or expiry
}

func (m *module) reportUser(c *gin.Context) error {
	db := m.d.DB
	uid := c.Query("user_id")
	var u model.User
	if err := db.Select("id", "username").Where("id = ?", uid).Take(&u).Error; err != nil {
		return httpx.InvalidField("user_id", "user not found")
	}
	r := parseDays(c)
	var plan *userPlan
	var ents []model.UserEntitlement
	db.Where("user_id = ? AND status IN ?", uid, []string{model.EntActive, model.EntExhausted}).Order("priority, created_at").Find(&ents)
	if len(ents) > 0 {
		e := ents[0]
		start := e.StartsAt
		if e.LastResetAt != nil && e.LastResetAt.After(start) {
			start = *e.LastResetAt
		}
		end := e.NextResetAt
		if end == nil || (e.ExpiresAt != nil && e.ExpiresAt.Before(*end)) {
			end = e.ExpiresAt
		}
		plan = &userPlan{Name: e.Snapshot.V.Name, Used: e.Used(), Limit: e.TrafficLimit, Unlimited: e.Unlimited, Start: start, End: end}
		switch c.Query("period") {
		case "current":
			r = newRange(r.loc, dayStartIn(start, r.loc), dayStartIn(time.Now(), r.loc).AddDate(0, 0, 1))
		case "previous":
			prev := previousStart(start, e.Reset.V)
			r = newRange(r.loc, dayStartIn(prev, r.loc), dayStartIn(start, r.loc))
			plan = nil // the plan figures describe the current period
		}
	}
	type lrow struct {
		At                 time.Time
		ServerID, NodeID   string
		RawUp, RawDown     int64
		BilledUp, BilledDn int64
	}
	var lrows []lrow
	db.Model(&model.TrafficLedger{}).Select("at, server_id, node_id, raw_up, raw_down, billed_up, billed_down AS billed_dn").
		Where("kind = ? AND user_id = ? AND at >= ? AND at < ?", model.LedgerUsage, uid, r.from, r.to).Scan(&lrows)
	days := map[string]*userDay{}
	servers := map[string]*rankItem{}
	nodes := map[string]*rankItem{}
	nodeServer := map[string]string{}
	var tot rankItem
	for _, l := range lrows {
		billed := l.BilledUp + l.BilledDn
		d := days[r.day(l.At)]
		if d == nil {
			d = &userDay{}
			days[r.day(l.At)] = d
		}
		d.Up += l.RawUp
		d.Down += l.RawDown
		d.Billed += billed
		for _, x := range []struct {
			m  map[string]*rankItem
			id string
		}{{servers, l.ServerID}, {nodes, l.NodeID}} {
			it := x.m[x.id]
			if it == nil {
				it = &rankItem{}
				x.m[x.id] = it
			}
			it.add(l.RawUp, l.RawDown, billed)
		}
		nodeServer[l.NodeID] = l.ServerID
		tot.add(l.RawUp, l.RawDown, billed)
	}
	serverNames := nameMap(db, &model.Server{}, "name", keys(servers))
	nodeNames := nameMap(db, &model.Node{}, "name", keys(nodes))
	nodeList := ranked(nodes, nodeNames, 0)
	srvList := []userServer{}
	for _, s := range ranked(servers, serverNames, 0) {
		us := userServer{rankItem: s, Nodes: []rankItem{}}
		for _, n := range nodeList {
			if nodeServer[n.ID] == s.ID {
				us.Nodes = append(us.Nodes, n)
			}
		}
		srvList = append(srvList, us)
	}
	dayList := make([]userDay, 0, len(r.days))
	for _, day := range r.days {
		d := userDay{Day: day}
		if v := days[day]; v != nil {
			d = *v
			d.Day = day
		}
		dayList = append(dayList, d)
	}
	// client IPs
	var iprows []model.TrafficIPRecord
	db.Select("hour", "ip", "up", "down").Where("user_id = ? AND hour >= ? AND hour < ?", uid, r.from, r.to).Order("hour").Find(&iprows)
	ips := map[string]*userIP{}
	for _, x := range iprows {
		ip := ips[x.IP]
		if ip == nil {
			ip = &userIP{IP: x.IP, First: x.Hour}
			ips[x.IP] = ip
		}
		ip.Last = x.Hour
		ip.Hours++
		ip.Up += x.Up
		ip.Down += x.Down
	}
	ipList := make([]userIP, 0, len(ips))
	for _, ip := range ips {
		ipList = append(ipList, *ip)
	}
	sort.Slice(ipList, func(i, j int) bool {
		if ipList[i].Hours != ipList[j].Hours {
			return ipList[i].Hours > ipList[j].Hours
		}
		return ipList[i].IP < ipList[j].IP
	})
	// average billed use over the last 7 days, for the plan forecast
	var week struct{ Billed int64 }
	db.Model(&model.TrafficLedger{}).Select("COALESCE(SUM(billed_up + billed_down), 0) AS billed").
		Where("kind = ? AND user_id = ? AND at >= ?", model.LedgerUsage, uid, time.Now().Add(-7*24*time.Hour)).Scan(&week)
	httpx.OK(c, gin.H{"user": gin.H{"id": u.ID, "username": u.Username}, "from": r.days[0], "to": r.days[len(r.days)-1],
		"up": tot.Up, "down": tot.Down, "billed": tot.Billed, "plan": plan, "avg7": week.Billed / 7,
		"days": dayList, "servers": srvList, "nodes": nodeList, "ips": ipList})
	return nil
}

func dayStartIn(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// previousStart is the start of the period before the one starting at start.
func previousStart(start time.Time, p model.ResetPolicy) time.Time {
	switch p.Kind {
	case "daily":
		return start.AddDate(0, 0, -1)
	case "weekly":
		return start.AddDate(0, 0, -7)
	case "custom":
		if p.IntervalDays > 0 {
			return start.AddDate(0, 0, -p.IntervalDays)
		}
	}
	return start.AddDate(0, -1, 0)
}

// ---- one node ---------------------------------------------------------------

func (m *module) reportNode(c *gin.Context) error {
	db := m.d.DB
	nid := c.Query("node_id")
	var n model.Node
	if err := db.Select("id", "name", "server_id").Where("id = ?", nid).Take(&n).Error; err != nil {
		return httpx.InvalidField("node_id", "node not found")
	}
	r := parseDays(c)
	type lrow struct {
		At                 time.Time
		UserID             string
		RawUp, RawDown     int64
		BilledUp, BilledDn int64
	}
	var lrows []lrow
	db.Model(&model.TrafficLedger{}).Select("at, user_id, raw_up, raw_down, billed_up, billed_down AS billed_dn").
		Where("kind = ? AND node_id = ? AND at >= ? AND at < ?", model.LedgerUsage, nid, r.from, r.to).Scan(&lrows)
	days := map[string]*userDay{}
	users := map[string]*rankItem{}
	var tot rankItem
	for _, l := range lrows {
		billed := l.BilledUp + l.BilledDn
		d := days[r.day(l.At)]
		if d == nil {
			d = &userDay{}
			days[r.day(l.At)] = d
		}
		d.Up += l.RawUp
		d.Down += l.RawDown
		d.Billed += billed
		it := users[l.UserID]
		if it == nil {
			it = &rankItem{}
			users[l.UserID] = it
		}
		it.add(l.RawUp, l.RawDown, billed)
		tot.add(l.RawUp, l.RawDown, billed)
	}
	dayList := make([]userDay, 0, len(r.days))
	for _, day := range r.days {
		d := userDay{Day: day}
		if v := days[day]; v != nil {
			d = *v
			d.Day = day
		}
		dayList = append(dayList, d)
	}
	srv := ""
	if sid := model.Deref(n.ServerID); sid != "" {
		srv = nameMap(db, &model.Server{}, "name", []string{sid})[sid]
	}
	httpx.OK(c, gin.H{"node": gin.H{"id": n.ID, "name": n.Name, "server": srv}, "from": r.days[0], "to": r.days[len(r.days)-1],
		"up": tot.Up, "down": tot.Down, "billed": tot.Billed, "days": dayList,
		"users": ranked(users, nameMap(db, &model.User{}, "username", keys(users)), 0)})
	return nil
}
