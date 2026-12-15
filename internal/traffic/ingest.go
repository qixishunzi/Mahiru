// Package traffic implements idempotent ingestion of agent traffic batches,
// billing (exact rational ratios, ordered multi-entitlement deduction,
// exhaustion), multi-dimensional aggregation and queries.
package traffic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/access"
	"mahiru/internal/clock"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/quota"
	"mahiru/pkg/ratio"
)

// Service ingests and queries traffic.
type Service struct {
	DB  *gorm.DB
	Bus *events.Bus
}

// ErrForeignBatch is returned when a batch id does not belong to the server.
var ErrForeignBatch = errors.New("batch id does not belong to this server")

type aggKey struct {
	dim, id string
}

type aggVal struct {
	up, down, billed int64
}

// IngestResult holds the outcome of committing a traffic batch and a Publish
// callback that emits the resulting bus events (access.changed, traffic.billed,
// traffic.monitor). Callers that must enqueue a protocol Ack before any
// triggered access push (e.g. agenthub over an ordered WebSocket stream) call
// IngestCommit, send the Ack, and then invoke Publish.
type IngestResult struct {
	Duplicate bool
	Publish   func()
}

// Ingest books a batch exactly once and publishes the resulting bus events.
// It returns duplicate=true when the batch was already processed.
func (s *Service) Ingest(ctx context.Context, serverID string, b agentproto.TrafficBatch) (bool, error) {
	res, err := s.IngestCommit(ctx, serverID, b)
	if err != nil {
		return false, err
	}
	if res.Publish != nil {
		res.Publish()
	}
	return res.Duplicate, nil
}

// IngestCommit books a batch exactly once in the database without publishing
// bus events yet. Call res.Publish() after sending TypeAck to the agent.
func (s *Service) IngestCommit(ctx context.Context, serverID string, b agentproto.TrafficBatch) (IngestResult, error) {
	if !strings.HasPrefix(b.BatchID, serverID+":") {
		return IngestResult{}, ErrForeignBatch
	}
	now := time.Now().UTC()
	at := b.PeriodEnd.UTC()
	if at.IsZero() || at.After(now.Add(5*time.Minute)) {
		at = now
	}
	duplicate := false
	accessChanged := false
	limitedBilled := false
	foreign := 0
	var liveItems []agentproto.MonitorItem
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.TrafficBatch{ID: b.BatchID, ServerID: serverID, Seq: b.Seq,
			PeriodStart: b.PeriodStart, PeriodEnd: b.PeriodEnd, ReceivedAt: now, Items: len(b.Items)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			duplicate = true
			return nil
		}
		aggs := map[aggKey]*aggVal{}
		add := func(dim, id string, up, down, billed int64) {
			if id == "" {
				return
			}
			k := aggKey{dim, id}
			v := aggs[k]
			if v == nil {
				v = &aggVal{}
				aggs[k] = v
			}
			v.up += up
			v.down += down
			v.billed += billed
		}
		b2 := &biller{tx: tx, at: at, serverID: serverID, users: map[string]*model.User{}, nodes: map[string]*model.Node{},
			ents: map[string][]*model.UserEntitlement{}, groups: map[string]map[string]bool{}, served: map[string]bool{}}
		var ifaceTotal int64
		var inboundTags, outboundTags []string
		// a server only reports its own users: identities of nodes that do
		// not terminate on this server are dropped (a compromised node must
		// not be able to bill other users or other servers' nodes)
		monitor, err := b2.ownMonitor(b.Monitor)
		if err != nil {
			return err
		}
		liveItems = monitor
		if err := storeMonitor(tx, serverID, at, monitor); err != nil {
			return err
		}
		if err := b2.storeIPs(at, b.IPs); err != nil {
			return err
		}
		for _, it := range b.Items {
			if it.Up < 0 || it.Down < 0 {
				continue
			}
			switch it.Kind {
			case agentproto.ItemIdentity:
				uid, nid, ok := access.ParseIdentity(it.ID)
				if !ok {
					continue
				}
				here, err := b2.servedHere(nid)
				if err != nil {
					return err
				}
				if !here {
					foreign++
					continue
				}
				billed, changed, planID, entID, err := b2.bill(uid, nid, it.Up, it.Down)
				if err != nil {
					return err
				}
				accessChanged = accessChanged || changed
				limitedBilled = limitedBilled || b2.limitedBilled
				add(model.DimUser, uid, it.Up, it.Down, billed)
				add(model.DimNode, nid, it.Up, it.Down, billed)
				add(model.DimServer, serverID, it.Up, it.Down, billed)
				add(model.DimPlan, planID, it.Up, it.Down, billed)
				add(model.DimEntitlement, entID, it.Up, it.Down, billed)
				add(model.DimTotal, "all", it.Up, it.Down, billed)
			case agentproto.ItemLink:
				add(model.DimLink, it.ID, it.Up, it.Down, 0)
			case agentproto.ItemForward:
				// only this server's own forward rules
				var r model.ForwardRule
				if tx.Select("id", "chain_id", "quota_bytes", "used_bytes").Where("id = ? AND server_id = ?", it.ID, serverID).Take(&r).Error == nil {
					add(model.DimForwardRule, r.ID, it.Up, it.Down, 0)
					if cid := model.Deref(r.ChainID); cid != "" {
						add(model.DimChain, cid, it.Up, it.Down, 0)
					}
					upd := tx.Model(&model.ForwardRule{}).Where("id = ?", r.ID).Update("used_bytes", gorm.Expr("used_bytes + ?", it.Up+it.Down))
					if upd.Error != nil {
						return upd.Error
					}
					if r.QuotaBytes > 0 && r.UsedBytes < r.QuotaBytes && r.UsedBytes+it.Up+it.Down >= r.QuotaBytes {
						accessChanged = true // rule withdrawn from desired state
					}
				} else {
					foreign++
				}
			case agentproto.ItemIface:
				add(model.DimIface, serverID+"/"+it.ID, it.Up, it.Down, 0)
				if quota.Physical(it.ID) {
					ifaceTotal += it.Up + it.Down
				}
			case agentproto.ItemInbound:
				inboundTags = append(inboundTags, it.ID)
				add("inbound_tag", serverID+"/"+it.ID, it.Up, it.Down, 0)
			case agentproto.ItemOutbound:
				outboundTags = append(outboundTags, it.ID)
				add("outbound_tag", serverID+"/"+it.ID, it.Up, it.Down, 0)
			}
		}
		// resolve core tags to stable ids
		if err := resolveTags(tx, serverID, aggs, inboundTags, outboundTags); err != nil {
			return err
		}
		if foreign > 0 {
			slog.Warn("traffic items that do not belong to this server were dropped", "server_id", serverID, "batch_id", b.BatchID, "items", foreign)
		}
		if err := upsertAggregates(tx, at, aggs); err != nil {
			return err
		}
		// the server's quota usage: this cycle's network card counters (by its counting rule)
		if ifaceTotal > 0 {
			return quota.Refresh(tx, serverID, time.Now())
		}
		return nil
	})
	if err != nil {
		return IngestResult{}, err
	}
	publish := func() {
		if accessChanged && s.Bus != nil {
			s.Bus.Publish("access.changed", map[string]any{"reason": "traffic", "server_id": serverID})
		} else if limitedBilled && s.Bus != nil {
			s.Bus.Publish("traffic.billed", map[string]any{"server_id": serverID})
		}
		if !duplicate && s.Bus != nil && len(liveItems) > 0 {
			lb := b
			lb.Monitor = liveItems
			s.Bus.Publish(MonitorTopic, liveMonitor(serverID, lb))
		}
	}
	return IngestResult{Duplicate: duplicate, Publish: publish}, nil
}

// MonitorTopic carries each batch's traffic-monitoring items to the live
// 流量监听 page (only admins allowed to monitor traffic receive it).
const MonitorTopic = "traffic.monitor"

// liveMonitor sums a batch's monitoring items per destination (largest first,
// at most 50) for the live view: bytes over the batch's period and the users.
func liveMonitor(serverID string, b agentproto.TrafficBatch) map[string]any {
	type dest struct {
		Host     string   `json:"host"`
		Port     int      `json:"port"`
		Network  string   `json:"network"`
		Protocol string   `json:"protocol"`
		Up       int64    `json:"up"`
		Down     int64    `json:"down"`
		Conns    int64    `json:"conns"`
		Users    []string `json:"users"`
	}
	by := map[string]*dest{}
	var order []*dest
	for _, it := range b.Monitor {
		uid, _, ok := access.ParseIdentity(it.Identity)
		if !ok || it.Host == "" || it.Up < 0 || it.Down < 0 {
			continue
		}
		network := it.Network
		if network != "udp" {
			network = "tcp"
		}
		host := strings.ToLower(it.Host)
		k := host + "|" + strconv.Itoa(it.Port) + "|" + network
		d := by[k]
		if d == nil {
			d = &dest{Host: host, Port: it.Port, Network: network, Protocol: it.Protocol}
			by[k] = d
			order = append(order, d)
		}
		d.Up += it.Up
		d.Down += it.Down
		d.Conns += it.Conns
		if !slices.Contains(d.Users, uid) {
			d.Users = append(d.Users, uid)
		}
	}
	sort.Slice(order, func(i, j int) bool { return order[i].Up+order[i].Down > order[j].Up+order[j].Down })
	if len(order) > 50 {
		order = order[:50]
	}
	secs := b.PeriodEnd.Sub(b.PeriodStart).Seconds()
	if secs <= 0 {
		secs = 10
	}
	return map[string]any{"server_id": serverID, "seconds": secs, "items": order}
}

func resolveTags(tx *gorm.DB, serverID string, aggs map[aggKey]*aggVal, inTags, outTags []string) error {
	if len(inTags) > 0 {
		var ibs []model.Inbound
		tx.Select("id", "tag").Where("server_id = ? AND tag IN ?", serverID, inTags).Find(&ibs)
		for _, ib := range ibs {
			k := aggKey{"inbound_tag", serverID + "/" + ib.Tag}
			if v, ok := aggs[k]; ok {
				aggs[aggKey{model.DimInbound, ib.ID}] = v
			}
		}
	}
	if len(outTags) > 0 {
		var outs []model.Outbound
		// this server's outbounds and global templates (usable on any server)
		tx.Select("id", "tag").Where("tag IN ? AND (server_id = ? OR server_id IS NULL OR server_id = '')", outTags, serverID).Find(&outs)
		for _, o := range outs {
			k := aggKey{"outbound_tag", serverID + "/" + o.Tag}
			if v, ok := aggs[k]; ok {
				aggs[aggKey{model.DimOutbound, o.ID}] = v
			}
		}
	}
	for k := range aggs {
		if k.dim == "inbound_tag" || k.dim == "outbound_tag" {
			delete(aggs, k)
		}
	}
	return nil
}

func upsertAggregates(tx *gorm.DB, at time.Time, aggs map[aggKey]*aggVal) error {
	if len(aggs) == 0 {
		return nil
	}
	hour := at.Truncate(time.Hour)
	day := clock.DayStart(at) // the panel's calendar day (site time zone)
	rows := make([]model.TrafficAggregate, 0, len(aggs)*2)
	for k, v := range aggs {
		rows = append(rows, model.TrafficAggregate{Bucket: "hour", Dim: k.dim, DimID: k.id, TS: hour, Up: v.up, Down: v.down, Billed: v.billed},
			model.TrafficAggregate{Bucket: "day", Dim: k.dim, DimID: k.id, TS: day, Up: v.up, Down: v.down, Billed: v.billed})
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "bucket"}, {Name: "dim"}, {Name: "dim_id"}, {Name: "ts"}},
		DoUpdates: clause.Assignments(map[string]any{
			"up":     gorm.Expr("traffic_aggregates.up + excluded.up"),
			"down":   gorm.Expr("traffic_aggregates.down + excluded.down"),
			"billed": gorm.Expr("traffic_aggregates.billed + excluded.billed"),
		}),
	}).CreateInBatches(rows, 200).Error
}

// biller deducts traffic from entitlements inside the ingest transaction.
type biller struct {
	tx            *gorm.DB
	at            time.Time
	serverID      string
	users         map[string]*model.User
	nodes         map[string]*model.Node
	ents          map[string][]*model.UserEntitlement
	groups        map[string]map[string]bool
	served        map[string]bool
	limitedBilled bool
}

// servedHere reports whether a node terminates on the batch's server: its
// own inbound, or for relays the inbound of the node they target (the same
// resolution the desired state uses to give a server its identities).
func (b *biller) servedHere(nid string) (bool, error) {
	if v, ok := b.served[nid]; ok {
		return v, nil
	}
	here := false
	cur := b.node(nid)
	for i := 0; i < 8 && cur != nil; i++ {
		if ib := model.Deref(cur.InboundID); ib != "" {
			var n int64
			if err := b.tx.Model(&model.Inbound{}).Where("id = ? AND server_id = ?", ib, b.serverID).Count(&n).Error; err != nil {
				return false, err
			}
			here = n > 0
			break
		}
		next := model.Deref(cur.TargetNodeID)
		if next == "" {
			break
		}
		cur = b.node(next)
	}
	b.served[nid] = here
	return here, nil
}

// ownMonitor keeps the monitoring items of identities served by this server.
func (b *biller) ownMonitor(items []agentproto.MonitorItem) ([]agentproto.MonitorItem, error) {
	var out []agentproto.MonitorItem
	for _, it := range items {
		_, nid, ok := access.ParseIdentity(it.Identity)
		if !ok {
			continue
		}
		here, err := b.servedHere(nid)
		if err != nil {
			return nil, err
		}
		if here {
			out = append(out, it)
		}
	}
	return out, nil
}

func (b *biller) user(id string) *model.User {
	if u, ok := b.users[id]; ok {
		return u
	}
	var u model.User
	if b.tx.Where("id = ?", id).Take(&u).Error != nil {
		b.users[id] = nil
		return nil
	}
	b.users[id] = &u
	return &u
}

func (b *biller) node(id string) *model.Node {
	if n, ok := b.nodes[id]; ok {
		return n
	}
	var n model.Node
	if b.tx.Where("id = ?", id).Take(&n).Error != nil {
		b.nodes[id] = nil
		return nil
	}
	b.nodes[id] = &n
	return &n
}

func (b *biller) groupMembers(gid string) map[string]bool {
	if m, ok := b.groups[gid]; ok {
		return m
	}
	m := map[string]bool{}
	var g model.NodeGroup
	if b.tx.Where("id = ?", gid).Take(&g).Error == nil {
		if g.Kind == "dynamic" {
			var nodes []model.Node
			b.tx.Find(&nodes)
			var inbs []model.Inbound
			b.tx.Select("id", "protocol").Find(&inbs)
			inbProto := make(map[string]string, len(inbs))
			for _, ib := range inbs {
				inbProto[ib.ID] = ib.Protocol
			}
			nodeByID := make(map[string]*model.Node, len(nodes))
			for i := range nodes {
				nodeByID[nodes[i].ID] = &nodes[i]
			}
			nodeProto := func(n *model.Node) string {
				cur := n
				for hop := 0; hop < 8 && cur != nil; hop++ {
					if id := model.Deref(cur.InboundID); id != "" {
						return inbProto[id]
					}
					next := model.Deref(cur.TargetNodeID)
					if next == "" {
						return ""
					}
					cur = nodeByID[next]
				}
				return ""
			}
			for i := range nodes {
				if access.MatchFilter(g.Filter.V, &nodes[i], nodeProto(&nodes[i])) {
					m[nodes[i].ID] = true
				}
			}
		} else {
			for _, id := range g.Members.V {
				m[id] = true
			}
		}
	}
	b.groups[gid] = m
	return m
}

func (b *biller) covering(uid, nid string) []*model.UserEntitlement {
	key := uid
	all, ok := b.ents[key]
	if !ok {
		// current entitlements; usage after expiry/exhaustion still lands on the most recent one
		b.tx.Where("user_id = ? AND status IN ?", uid, []string{model.EntActive, model.EntExhausted}).Find(&all)
		b.ents[key] = all
	}
	var out []*model.UserEntitlement
	n := b.node(nid)
	for _, e := range all {
		if b.at.Before(e.StartsAt) {
			continue
		}
		covers := false
		ids := e.Snapshot.V.NodeIDs
		if len(e.Overrides.V.NodeIDs) > 0 {
			ids = e.Overrides.V.NodeIDs
		}
		for _, id := range ids {
			if id == nid {
				covers = true
			}
		}
		if !covers {
			for _, g := range e.Snapshot.V.NodeGroupIDs {
				if b.groupMembers(g)[nid] {
					covers = true
					break
				}
			}
		}
		if !covers && n != nil && n.OwnerUserID != nil && *n.OwnerUserID == uid {
			covers = true
		}
		if covers {
			out = append(out, e)
		}
	}
	return access.SortForDeduction(out)
}

// bill deducts usage and records ledger rows. Returns total billed bytes,
// whether any entitlement changed status, and the plan / entitlement credited
// first (for aggregation).
func (b *biller) bill(uid, nid string, rawUp, rawDown int64) (int64, bool, string, string, error) {
	u := b.user(uid)
	n := b.node(nid)
	if u == nil || n == nil {
		// user or node deleted meanwhile: keep a trace without billing
		return 0, false, "", "", b.book(model.TrafficLedger{UserID: uid, NodeID: nid, RawUp: rawUp, RawDown: rawDown,
			Note: "未计费：用户或节点已不存在"})
	}
	now := b.at
	if u.LastActiveAt == nil || now.Sub(*u.LastActiveAt) > time.Minute {
		b.tx.Model(&model.User{}).Where("id = ?", uid).Update("last_active_at", now)
		u.LastActiveAt = &now
	}
	ents := b.covering(uid, nid)
	if !n.BillingPoint || len(ents) == 0 {
		note := "未计费：节点不计费"
		switch {
		case len(ents) == 0 && u.AdminID != nil:
			note = "未计费：管理员账户"
		case len(ents) == 0:
			note = "未计费：没有覆盖该节点的权益"
		}
		return 0, false, "", "", b.book(model.TrafficLedger{UserID: uid, NodeID: nid, RawUp: rawUp, RawDown: rawDown, Note: note})
	}
	var total int64
	changed := false
	remUp, remDown := rawUp, rawDown
	for i, e := range ents {
		if remUp == 0 && remDown == 0 {
			break
		}
		upR, downR := access.BillingRatios(n, u, e)
		bUp, bDown := upR.Apply(remUp), downR.Apply(remDown)
		last := i == len(ents)-1
		useUp, useDown := remUp, remDown
		if !e.Unlimited && !last {
			left := e.TrafficLimit - e.Used()
			if left <= 0 {
				continue
			}
			if tot := bUp + bDown; tot > left {
				// exactly `left` billed bytes land here (the entitlement is exhausted);
				// the raw bytes are split in the same proportion and the rest moves on.
				frac := ratio.New(uint64(left), uint64(tot))
				useTotal := frac.ApplyFloor(remUp + remDown)
				useUp = frac.ApplyFloor(remUp)
				useDown = min(useTotal-useUp, remDown)
				bUpHere := ratio.New(uint64(bUp), uint64(tot)).ApplyFloor(left)
				bUp, bDown = bUpHere, left-bUpHere
			}
		}
		if useUp == 0 && useDown == 0 && bUp == 0 && bDown == 0 {
			continue
		}
		e.UsedUp += bUp
		e.UsedDown += bDown
		if !e.Unlimited && bUp+bDown > 0 {
			b.limitedBilled = true
		}
		upd := map[string]any{"used_up": gorm.Expr("used_up + ?", bUp), "used_down": gorm.Expr("used_down + ?", bDown)}
		if !e.Unlimited && e.Used() >= e.TrafficLimit && e.Status == model.EntActive {
			e.Status = model.EntExhausted
			upd["status"] = model.EntExhausted
			changed = true
		}
		if err := b.tx.Model(&model.UserEntitlement{}).Where("id = ?", e.ID).Updates(upd).Error; err != nil {
			return 0, false, "", "", err
		}
		if err := b.book(model.TrafficLedger{UserID: uid, EntitlementID: e.ID, NodeID: nid, RawUp: useUp, RawDown: useDown,
			BilledUp: bUp, BilledDown: bDown, Note: fmt.Sprintf("倍率 上行 %s 下行 %s", upR, downR)}); err != nil {
			return 0, false, "", "", err
		}
		total += bUp + bDown
		remUp -= useUp
		remDown -= useDown
	}
	return total, changed, ents[0].PlanID, ents[0].ID, nil
}

// book adds a usage row to the ledger row of its hour with the same user,
// entitlement, node, server and note (created by the hour's first batch):
// one row per hour instead of one per batch (every ~30 s). Duplicate batches
// never get here (traffic_batches), so adding is safe.
func (b *biller) book(r model.TrafficLedger) error {
	r.At, r.Kind, r.ServerID = clock.HourStart(b.at).UTC(), model.LedgerUsage, b.serverID
	var id uint64
	if err := b.tx.Model(&model.TrafficLedger{}).Select("id").
		Where("user_id = ? AND at = ? AND kind = ? AND entitlement_id = ? AND node_id = ? AND server_id = ? AND note = ? AND batch_id = ''",
			r.UserID, r.At, r.Kind, r.EntitlementID, r.NodeID, r.ServerID, r.Note).
		Order("id").Limit(1).Scan(&id).Error; err != nil {
		return err
	}
	if id == 0 {
		return b.tx.Create(&r).Error
	}
	return b.tx.Model(&model.TrafficLedger{}).Where("id = ?", id).Updates(map[string]any{
		"raw_up": gorm.Expr("raw_up + ?", r.RawUp), "raw_down": gorm.Expr("raw_down + ?", r.RawDown),
		"billed_up": gorm.Expr("billed_up + ?", r.BilledUp), "billed_down": gorm.Expr("billed_down + ?", r.BilledDown)}).Error
}

// storeMonitor books traffic-monitoring items into hourly records (added to
// what the hour already holds). Items of unknown identities are dropped.
// storeIPs adds a batch's per-client-IP traffic to the hour's records; only
// identities of nodes this server serves count (as for billing).
func (b *biller) storeIPs(at time.Time, items []agentproto.IPItem) error {
	hour := at.UTC().Truncate(time.Hour)
	for _, it := range items {
		uid, nid, ok := access.ParseIdentity(it.Identity)
		if !ok || it.Up < 0 || it.Down < 0 || it.IP == "" || len(it.IP) > 64 {
			continue
		}
		here, err := b.servedHere(nid)
		if err != nil {
			return err
		}
		if !here {
			continue
		}
		r := model.TrafficIPRecord{Hour: hour, UserID: uid, NodeID: nid, IP: it.IP, Up: it.Up, Down: it.Down}
		err = b.tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "hour"}, {Name: "user_id"}, {Name: "node_id"}, {Name: "ip"}},
			DoUpdates: clause.Assignments(map[string]any{
				"up":   gorm.Expr("traffic_ip_records.up + excluded.up"),
				"down": gorm.Expr("traffic_ip_records.down + excluded.down"),
			}),
		}).Create(&r).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func storeMonitor(tx *gorm.DB, serverID string, at time.Time, items []agentproto.MonitorItem) error {
	hour := at.UTC().Truncate(time.Hour)
	for _, it := range items {
		uid, nid, ok := access.ParseIdentity(it.Identity)
		if !ok || it.Up < 0 || it.Down < 0 || it.Host == "" {
			continue
		}
		host := strings.ToLower(it.Host)
		if len(host) > 255 {
			host = host[:255]
		}
		network := it.Network
		if network != "udp" {
			network = "tcp"
		}
		proto := it.Protocol
		if len(proto) > 16 {
			proto = proto[:16]
		}
		r := model.TrafficMonitorRecord{Hour: hour, ServerID: serverID, UserID: uid, NodeID: nid, Host: host, Port: it.Port,
			Network: network, Protocol: proto, Up: it.Up, Down: it.Down, Conns: it.Conns}
		err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "hour"}, {Name: "server_id"}, {Name: "user_id"}, {Name: "node_id"}, {Name: "host"}, {Name: "port"}, {Name: "network"}},
			DoUpdates: clause.Assignments(map[string]any{
				"up":    gorm.Expr("traffic_monitor_records.up + excluded.up"),
				"down":  gorm.Expr("traffic_monitor_records.down + excluded.down"),
				"conns": gorm.Expr("traffic_monitor_records.conns + excluded.conns"),
			}),
		}).Create(&r).Error
		if err != nil {
			return err
		}
	}
	return nil
}
