// Package access computes what users may use right now: active entitlements,
// the node scope they grant (static nodes + node groups, including dynamic
// groups), traffic budgets and expiry. Desired-state compilation, the
// subscription generator and the user center all use it, so authorisation is
// decided in exactly one place.
package access

import (
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/model"
	"mahiru/pkg/ratio"
)

// Snapshot is a consistent in-memory view of the data needed to decide access.
type Snapshot struct {
	Now          time.Time
	Users        map[string]*model.User
	Entitlements map[string][]*model.UserEntitlement // by user id, active only
	Nodes        map[string]*model.Node
	Groups       map[string]*model.NodeGroup
	Inbounds     map[string]*model.Inbound
	groupCache   map[string]map[string]bool
}

// Load reads a snapshot. Only active users and currently valid entitlements
// are included.
func Load(db *gorm.DB, now time.Time) (*Snapshot, error) {
	s := &Snapshot{Now: now, Users: map[string]*model.User{}, Entitlements: map[string][]*model.UserEntitlement{},
		Nodes: map[string]*model.Node{}, Groups: map[string]*model.NodeGroup{}, Inbounds: map[string]*model.Inbound{},
		groupCache: map[string]map[string]bool{}}
	var users []*model.User
	if err := db.Where("status = ?", model.StatusActive).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, u := range users {
		s.Users[u.ID] = u
	}
	var ents []*model.UserEntitlement
	if err := db.Where("status = ?", model.EntActive).Find(&ents).Error; err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !EntitlementUsable(e, now) {
			continue
		}
		if _, ok := s.Users[e.UserID]; !ok {
			continue
		}
		s.Entitlements[e.UserID] = append(s.Entitlements[e.UserID], e)
	}
	var nodes []*model.Node
	if err := db.Find(&nodes).Error; err != nil {
		return nil, err
	}
	for _, n := range nodes {
		s.Nodes[n.ID] = n
	}
	var groups []*model.NodeGroup
	if err := db.Find(&groups).Error; err != nil {
		return nil, err
	}
	for _, g := range groups {
		s.Groups[g.ID] = g
	}
	var inbounds []*model.Inbound
	if err := db.Select("id", "server_id", "protocol", "enabled", "name", "tag", "port").Find(&inbounds).Error; err != nil {
		return nil, err
	}
	for _, ib := range inbounds {
		s.Inbounds[ib.ID] = ib
	}
	return s, nil
}

// LoadForUser reads a snapshot scoped to a single active user, avoiding full
// scans of the users and user_entitlements tables.
func LoadForUser(db *gorm.DB, userID string, now time.Time) (*Snapshot, error) {
	s := &Snapshot{Now: now, Users: map[string]*model.User{}, Entitlements: map[string][]*model.UserEntitlement{},
		Nodes: map[string]*model.Node{}, Groups: map[string]*model.NodeGroup{}, Inbounds: map[string]*model.Inbound{},
		groupCache: map[string]map[string]bool{}}
	if userID == "" {
		return s, nil
	}
	var u model.User
	if err := db.Where("id = ? AND status = ?", userID, model.StatusActive).Take(&u).Error; err != nil {
		if model.IsNotFound(err) {
			return s, nil
		}
		return nil, err
	}
	s.Users[u.ID] = &u
	var ents []*model.UserEntitlement
	if err := db.Where("user_id = ? AND status = ?", userID, model.EntActive).Find(&ents).Error; err != nil {
		return nil, err
	}
	for _, e := range ents {
		if EntitlementUsable(e, now) {
			s.Entitlements[u.ID] = append(s.Entitlements[u.ID], e)
		}
	}
	isAdmin := u.AdminID != nil && *u.AdminID != ""
	userEnts := s.Entitlements[u.ID]
	if !isAdmin && len(userEnts) == 0 {
		return s, nil
	}
	groupSet := map[string]struct{}{}
	nodeSet := map[string]struct{}{}
	for _, e := range userEnts {
		ids := e.Snapshot.V.NodeIDs
		if len(e.Overrides.V.NodeIDs) > 0 {
			ids = e.Overrides.V.NodeIDs
		}
		for _, id := range ids {
			if id != "" {
				nodeSet[id] = struct{}{}
			}
		}
		for _, gid := range e.Snapshot.V.NodeGroupIDs {
			if gid != "" {
				groupSet[gid] = struct{}{}
			}
		}
	}
	hasDynamicGroup := false
	if len(groupSet) > 0 {
		var groups []*model.NodeGroup
		if err := db.Where("id IN ?", setKeys(groupSet)).Find(&groups).Error; err != nil {
			return nil, err
		}
		for _, g := range groups {
			s.Groups[g.ID] = g
			if g.Kind == "dynamic" {
				hasDynamicGroup = true
			} else {
				for _, nid := range g.Members.V {
					if nid != "" {
						nodeSet[nid] = struct{}{}
					}
				}
			}
		}
	}
	if isAdmin || hasDynamicGroup {
		var nodes []*model.Node
		if err := db.Find(&nodes).Error; err != nil {
			return nil, err
		}
		for _, n := range nodes {
			s.Nodes[n.ID] = n
		}
		var inbounds []*model.Inbound
		if err := db.Select("id", "server_id", "protocol", "enabled", "name", "tag", "port").Find(&inbounds).Error; err != nil {
			return nil, err
		}
		for _, ib := range inbounds {
			s.Inbounds[ib.ID] = ib
		}
		return s, nil
	}
	var nodes []*model.Node
	if len(nodeSet) > 0 {
		if err := db.Where("id IN ? OR owner_user_id = ?", setKeys(nodeSet), userID).Find(&nodes).Error; err != nil {
			return nil, err
		}
	} else {
		if err := db.Where("owner_user_id = ?", userID).Find(&nodes).Error; err != nil {
			return nil, err
		}
	}
	for _, n := range nodes {
		s.Nodes[n.ID] = n
	}
	// Follow target_node_id links so ResolveInbound / NodeProtocol work for relays.
	queried := map[string]bool{}
	for hop := 0; hop < 8; hop++ {
		var missing []string
		for _, n := range s.Nodes {
			if model.Deref(n.InboundID) == "" {
				if tid := model.Deref(n.TargetNodeID); tid != "" && s.Nodes[tid] == nil && !queried[tid] {
					queried[tid] = true
					missing = append(missing, tid)
				}
			}
		}
		if len(missing) == 0 {
			break
		}
		var more []*model.Node
		if err := db.Where("id IN ?", missing).Find(&more).Error; err != nil {
			return nil, err
		}
		for _, n := range more {
			s.Nodes[n.ID] = n
		}
	}
	ibSet := map[string]struct{}{}
	for _, n := range s.Nodes {
		if id := model.Deref(n.InboundID); id != "" {
			ibSet[id] = struct{}{}
		}
	}
	if len(ibSet) > 0 {
		var inbounds []*model.Inbound
		if err := db.Select("id", "server_id", "protocol", "enabled", "name", "tag", "port").
			Where("id IN ?", setKeys(ibSet)).Find(&inbounds).Error; err != nil {
			return nil, err
		}
		for _, ib := range inbounds {
			s.Inbounds[ib.ID] = ib
		}
	}
	return s, nil
}

func setKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// EntitlementUsable reports whether an entitlement grants access at now.
func EntitlementUsable(e *model.UserEntitlement, now time.Time) bool {
	if e.Status != model.EntActive {
		return false
	}
	if now.Before(e.StartsAt) {
		return false
	}
	if e.ExpiresAt != nil && !now.Before(*e.ExpiresAt) {
		return false
	}
	if !e.Unlimited && e.Used() >= e.TrafficLimit {
		return false
	}
	return true
}

// ResolveInbound follows target_node_id links to the terminating inbound.
func (s *Snapshot) ResolveInbound(n *model.Node) string {
	cur := n
	for i := 0; i < 8 && cur != nil; i++ {
		if id := model.Deref(cur.InboundID); id != "" {
			return id
		}
		next := model.Deref(cur.TargetNodeID)
		if next == "" {
			return ""
		}
		cur = s.Nodes[next]
	}
	return ""
}

// NodeProtocol returns the protocol of the node's terminating inbound.
func (s *Snapshot) NodeProtocol(n *model.Node) string {
	if ib, ok := s.Inbounds[s.ResolveInbound(n)]; ok {
		return ib.Protocol
	}
	return ""
}

// GroupMembers returns the node ids of a group (dynamic groups evaluated).
func (s *Snapshot) GroupMembers(gid string) map[string]bool {
	if m, ok := s.groupCache[gid]; ok {
		return m
	}
	out := map[string]bool{}
	g, ok := s.Groups[gid]
	if !ok {
		return out
	}
	if g.Kind == "dynamic" {
		for id, n := range s.Nodes {
			if MatchFilter(g.Filter.V, n, s.NodeProtocol(n)) {
				out[id] = true
			}
		}
	} else {
		for _, id := range g.Members.V {
			out[id] = true
		}
	}
	s.groupCache[gid] = out
	return out
}

// MatchFilter evaluates a dynamic group filter.
func MatchFilter(f model.GroupFilter, n *model.Node, proto string) bool {
	if f.NameRegex != "" {
		re, err := regexp.Compile(f.NameRegex)
		if err != nil || !re.MatchString(n.Name) {
			return false
		}
	}
	if len(f.Regions) > 0 && !containsFold(f.Regions, n.Region) && !containsFold(f.Regions, n.CountryCode) {
		return false
	}
	if len(f.Protocols) > 0 && !containsFold(f.Protocols, proto) {
		return false
	}
	if len(f.Tags) > 0 {
		hit := false
		for _, t := range n.Tags.V {
			if containsFold(f.Tags, t) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	if len(f.ServerIDs) > 0 && !containsFold(f.ServerIDs, model.Deref(n.ServerID)) {
		return false
	}
	if len(f.Types) > 0 && !containsFold(f.Types, n.Type) {
		return false
	}
	if f.Enabled != nil && n.Enabled != *f.Enabled {
		return false
	}
	if f.Healthy != nil && (n.Health == "healthy") != *f.Healthy {
		return false
	}
	return true
}

func containsFold(l []string, s string) bool {
	for _, v := range l {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// EntitlementNodes returns the node ids granted by an entitlement.
func (s *Snapshot) EntitlementNodes(e *model.UserEntitlement) map[string]bool {
	out := map[string]bool{}
	ids := e.Snapshot.V.NodeIDs
	if len(e.Overrides.V.NodeIDs) > 0 {
		ids = e.Overrides.V.NodeIDs
	}
	for _, id := range ids {
		out[id] = true
	}
	for _, gid := range e.Snapshot.V.NodeGroupIDs {
		for id := range s.GroupMembers(gid) {
			out[id] = true
		}
	}
	return out
}

// Grant describes a user's access to one node.
type Grant struct {
	UserID       string
	NodeID       string
	Entitlements []*model.UserEntitlement // covering entitlements in deduction order
	ExpireAt     *time.Time               // latest expiry (nil = permanent)
	Unlimited    bool
	Remaining    int64 // billed bytes remaining (sum); meaningless if Unlimited
}

// UserNodes returns all nodes a user may use with their covering entitlements.
func (s *Snapshot) UserNodes(userID string) map[string]*Grant {
	out := map[string]*Grant{}
	u := s.Users[userID]
	if u == nil {
		return out
	}
	ents := SortForDeduction(s.Entitlements[userID])
	for _, e := range ents {
		for nid := range s.EntitlementNodes(e) {
			n := s.Nodes[nid]
			if n == nil || !n.Enabled || (n.OwnerUserID != nil && *n.OwnerUserID != userID) {
				continue
			}
			g := out[nid]
			if g == nil {
				g = &Grant{UserID: userID, NodeID: nid}
				out[nid] = g
			}
			g.Entitlements = append(g.Entitlements, e)
			if e.Unlimited {
				g.Unlimited = true
			} else {
				g.Remaining += e.Remaining()
			}
			if e.ExpiresAt == nil {
				g.ExpireAt = nil
				g.permanent()
			} else if !g.isPermanent() && (g.ExpireAt == nil || e.ExpiresAt.After(*g.ExpireAt)) {
				t := *e.ExpiresAt
				g.ExpireAt = &t
			}
		}
	}
	// nodes owned by the user (self-service) are usable while any entitlement is active
	if len(ents) > 0 {
		for id, n := range s.Nodes {
			if n.OwnerUserID != nil && *n.OwnerUserID == userID && n.Enabled {
				if _, ok := out[id]; !ok {
					g := &Grant{UserID: userID, NodeID: id, Entitlements: ents}
					for _, e := range ents {
						if e.Unlimited {
							g.Unlimited = true
						} else {
							g.Remaining += e.Remaining()
						}
					}
					out[id] = g
				}
			}
		}
	}
	// an administrator's own account: every public node, without limits
	if u.AdminID != nil && *u.AdminID != "" {
		for id, n := range s.Nodes {
			if n.Enabled && n.OwnerUserID == nil && n.Type != model.NodeExternal {
				if _, ok := out[id]; !ok {
					out[id] = &Grant{UserID: userID, NodeID: id, Unlimited: true}
				}
				out[id].Unlimited = true
				out[id].ExpireAt = nil
			}
		}
	}
	for _, g := range out {
		if g.isPermanent() {
			g.ExpireAt = nil
		}
	}
	return out
}

// permanent markers use a sentinel expiry far in the future while merging.
var permanentSentinel = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

func (g *Grant) permanent() { t := permanentSentinel; g.ExpireAt = &t }
func (g *Grant) isPermanent() bool {
	return g.ExpireAt != nil && g.ExpireAt.Equal(permanentSentinel)
}

// SortForDeduction orders entitlements: priority asc, earliest expiry first
// (permanent last), then creation time.
func SortForDeduction(ents []*model.UserEntitlement) []*model.UserEntitlement {
	out := append([]*model.UserEntitlement(nil), ents...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		switch {
		case a.ExpiresAt == nil && b.ExpiresAt != nil:
			return false
		case a.ExpiresAt != nil && b.ExpiresAt == nil:
			return true
		case a.ExpiresAt != nil && b.ExpiresAt != nil && !a.ExpiresAt.Equal(*b.ExpiresAt):
			return a.ExpiresAt.Before(*b.ExpiresAt)
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	return out
}

// BillingRatios returns the composite up/down ratios for a user on a node
// with one entitlement: node ratio × user ratio × plan ratio (entitlement
// override > snapshot).
func BillingRatios(n *model.Node, u *model.User, e *model.UserEntitlement) (up, down ratio.Ratio) {
	userR := ratio.New(u.RatioNum, u.RatioDen)
	planR := ratio.New(e.Snapshot.V.RatioNum, e.Snapshot.V.RatioDen)
	if e.Overrides.V.RatioDen > 0 {
		planR = ratio.New(e.Overrides.V.RatioNum, e.Overrides.V.RatioDen)
	}
	base := userR.Mul(planR)
	up = ratio.New(n.RatioUpNum, n.RatioUpDen).Mul(base)
	down = ratio.New(n.RatioDownNum, n.RatioDownDen).Mul(base)
	// 流量统计方式: the direction a plan does not count is free
	switch e.Snapshot.V.TrafficMode {
	case model.TrafficUp:
		down = ratio.New(0, 1)
	case model.TrafficDown:
		up = ratio.New(0, 1)
	}
	return
}

// AutoLimits is a user's 自动限速 rules: those of the first of their plans
// that has some, else the site's defaults (users without a plan: none).
func AutoLimits(ents []*model.UserEntitlement, site []model.AutoLimitRule) []model.AutoLimitRule {
	if len(ents) == 0 {
		return nil
	}
	for _, e := range ents {
		if len(e.Snapshot.V.AutoLimits) > 0 {
			return e.Snapshot.V.AutoLimits
		}
	}
	return site
}

// ValidAutoLimits checks 自动限速 rules; field is where errors point.
func ValidAutoLimits(rules []model.AutoLimitRule) (field, msg string) {
	if len(rules) > 10 {
		return "auto_limits", "at most 10 rules"
	}
	for i, r := range rules {
		f := fmt.Sprintf("auto_limits.%d.", i)
		switch {
		case r.Trigger != "sustained" && r.Trigger != "burst":
			return f + "trigger", "sustained or burst"
		case r.ThresholdBps <= 0:
			return f + "threshold_bps", "must be > 0"
		case r.LimitBps <= 0 || r.LimitBps >= r.ThresholdBps:
			return f + "limit_bps", "must be > 0 and below the threshold"
		case r.Trigger == "sustained" && r.DurationSec < 3:
			return f + "duration_sec", "at least 3 seconds"
		case r.Trigger == "burst" && r.WindowSec < 3:
			return f + "window_sec", "at least 3 seconds"
		case r.Trigger == "burst" && r.Count < 1:
			return f + "count", "at least 1"
		case r.LimitSec < 1 || r.LimitSec > 7*24*3600:
			return f + "limit_sec", "1 second to 7 days"
		}
	}
	return "", ""
}

func ratioGreater(a, b ratio.Ratio) bool {
	a, b = a.Norm(), b.Norm()
	ahi, alo := bits.Mul64(a.Num, b.Den)
	bhi, blo := bits.Mul64(b.Num, a.Den)
	return ahi > bhi || (ahi == bhi && alo > blo)
}

// Budget converts remaining billed bytes into a raw byte budget for an agent,
// capped by maxChunk. -1 = unlimited.
func Budget(g *Grant, n *model.Node, u *model.User, maxChunk int64) int64 {
	if g == nil {
		return 0
	}
	if g.Unlimited {
		return -1
	}
	if n != nil && !n.BillingPoint {
		return -1 // non-billing node: never billed
	}
	if len(g.Entitlements) == 0 || g.Remaining <= 0 {
		return 0
	}
	entRaw := func(rem int64, e *model.UserEntitlement) (raw int64, unlimited bool) {
		if e.Unlimited {
			return -1, true
		}
		if rem <= 0 {
			return 0, false
		}
		up, down := BillingRatios(n, u, e)
		// When both directions are 0/1 (free) or only one direction is billed
		// (e.g. TrafficMode == "up"/"down" or RatioUpNum/RatioDownNum == 0),
		// return -1 for the combined raw (up+down) agent budget so free-direction
		// traffic can never falsely trigger a local lockout; panel billing
		// enforces the paid direction and pushes 0 once Remaining == 0.
		if up.Num == 0 || down.Num == 0 {
			return -1, true
		}
		worst := up
		if ratioGreater(down, up) {
			worst = down
		}
		raw = ratio.New(worst.Den, worst.Num).Apply(rem)
		if rem <= math.MaxInt64/64 && raw > rem*64 { // guard against absurd ratios
			raw = rem * 64
		}
		return raw, false
	}

	var totalRaw int64
	if len(g.Entitlements) == 1 {
		raw, unlim := entRaw(g.Remaining, g.Entitlements[0])
		if unlim {
			return -1
		}
		totalRaw = raw
	} else {
		var sumEntRem int64
		for _, e := range g.Entitlements {
			if e.Unlimited {
				return -1
			}
			r := e.Remaining()
			if r <= 0 {
				continue
			}
			sumEntRem += r
			raw, unlim := entRaw(r, e)
			if unlim {
				return -1
			}
			if totalRaw > math.MaxInt64-raw {
				totalRaw = math.MaxInt64
			} else {
				totalRaw += raw
			}
		}
		if sumEntRem == 0 {
			raw, unlim := entRaw(g.Remaining, g.Entitlements[0])
			if unlim {
				return -1
			}
			totalRaw = raw
		}
	}
	if maxChunk > 0 && totalRaw > maxChunk {
		totalRaw = maxChunk
	}
	return totalRaw
}

// Identity returns the core identity string for a user on a node.
func Identity(userID, nodeID string) string { return "u." + userID + "." + nodeID }

// LinkIdentity returns the identity of an internal link credential.
func LinkIdentity(linkID string) string { return "l." + linkID }

// ParseIdentity splits a user identity. ok=false for link identities.
func ParseIdentity(s string) (userID, nodeID string, ok bool) {
	if !strings.HasPrefix(s, "u.") {
		return "", "", false
	}
	rest := s[2:]
	i := strings.LastIndex(rest, ".")
	if i <= 0 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// EffectiveLimit returns a user's speed / connection / device limits
// (docs/TRAFFIC.md): a user-level value (> 0) wins; otherwise the most permissive
// value among the user's usable entitlements applies, where 0 (unlimited)
// beats any number. An entitlement's own overrides take precedence over its
// plan snapshot.
func EffectiveLimit(u *model.User, ents []*model.UserEntitlement) agentproto.UserLimit {
	var up, down, conns, ips []int64
	for _, e := range ents {
		s, o := e.Snapshot.V, e.Overrides.V
		up = append(up, pick64(o.SpeedUpBps, s.SpeedUpBps))
		down = append(down, pick64(o.SpeedDownBps, s.SpeedDownBps))
		conns = append(conns, int64(pickInt(o.ConnLimit, s.ConnLimit)))
		ips = append(ips, int64(pickInt(o.DeviceLimit, s.DeviceLimit)))
	}
	return agentproto.UserLimit{
		UpBps:    mostPermissive(u.SpeedUpBps, up),
		DownBps:  mostPermissive(u.SpeedDownBps, down),
		MaxConns: int(mostPermissive(int64(u.ConnLimit), conns)),
		MaxIPs:   int(mostPermissive(int64(u.DeviceLimit), ips)),
	}
}

// EffectiveNodeLimit is a user's limit on one node (节点限速). Speed and
// connections come from the most specific level that sets them: the user's
// own value for the node, the user's general value, the covering plans'
// value for the node, the plans' general value (several plans: the most
// permissive). Devices follow EffectiveLimit. covering are the entitlements
// that grant the node. differs reports whether it is not the user's general
// limit, i.e. the node needs a quota of its own.
func EffectiveNodeLimit(u *model.User, all, covering []*model.UserEntitlement, nodeID string) (l agentproto.UserLimit, differs bool) {
	general := EffectiveLimit(u, all)
	var up, down, conns []int64
	for _, e := range covering {
		s, o := e.Snapshot.V, e.Overrides.V
		eu, ed, ec := pick64(o.SpeedUpBps, s.SpeedUpBps), pick64(o.SpeedDownBps, s.SpeedDownBps), int64(pickInt(o.ConnLimit, s.ConnLimit))
		if nl, ok := s.NodeLimits[nodeID]; ok {
			if nl.SpeedBps != nil {
				eu, ed = *nl.SpeedBps, *nl.SpeedBps
			}
			if nl.ConnLimit != nil {
				ec = int64(*nl.ConnLimit)
			}
		}
		up, down, conns = append(up, eu), append(down, ed), append(conns, ec)
	}
	l = general
	if len(covering) > 0 {
		l.UpBps = mostPermissive(u.SpeedUpBps, up)
		l.DownBps = mostPermissive(u.SpeedDownBps, down)
		l.MaxConns = int(mostPermissive(int64(u.ConnLimit), conns))
	}
	if o, ok := u.NodeLimits.V[nodeID]; ok {
		if o.SpeedBps != nil {
			l.UpBps, l.DownBps = *o.SpeedBps, *o.SpeedBps
		}
		if o.ConnLimit != nil {
			l.MaxConns = *o.ConnLimit
		}
	}
	return l, l != general
}

func pick64(o *int64, s int64) int64 {
	if o != nil {
		return *o
	}
	return s
}

func pickInt(o *int, s int) int {
	if o != nil {
		return *o
	}
	return s
}

// mostPermissive: user-level value first; then 0 (unlimited) if any
// entitlement is unlimited, else the largest value.
func mostPermissive(user int64, vals []int64) int64 {
	if user > 0 {
		return user
	}
	var m int64
	for _, v := range vals {
		if v <= 0 {
			return 0
		}
		m = max(m, v)
	}
	return m
}

// UserMonitored reports whether traffic monitoring is enabled on any server
// where userID authenticates (the landing server of their accessible nodes),
// provided the monitor notice setting is enabled.
func UserMonitored(db *gorm.DB, noticeEnabled bool, userID string, now time.Time) bool {
	if !noticeEnabled || db == nil || userID == "" {
		return false
	}
	var on []string
	db.Model(&model.Server{}).Where("traffic_monitor = ?", true).Pluck("id", &on)
	if len(on) == 0 {
		return false
	}
	snap, err := LoadForUser(db, userID, now)
	if err != nil {
		return false
	}
	watched := make(map[string]bool, len(on))
	for _, id := range on {
		watched[id] = true
	}
	for nid := range snap.UserNodes(userID) {
		if n := snap.Nodes[nid]; n != nil {
			if ib := snap.Inbounds[snap.ResolveInbound(n)]; ib != nil && watched[ib.ServerID] {
				return true
			}
		}
	}
	return false
}
