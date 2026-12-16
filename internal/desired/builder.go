// Package desired compiles the desired state bundle of each server from the
// database, versions it (config_revisions) and hands it to the agent hub.
package desired

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/access"
	"mahiru/internal/core"
	"mahiru/internal/model"
	"mahiru/internal/protocol"
	"mahiru/internal/routing"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

var lastAccessVersion atomic.Int64

// nextAccessVersion returns a strictly monotonic Access.Version (UnixNano,
// advancing by at least 1 even when called multiple times within the same
// clock tick).
func nextAccessVersion(now time.Time) int64 {
	ns := now.UnixNano()
	for {
		prev := lastAccessVersion.Load()
		next := ns
		if next <= prev {
			next = prev + 1
		}
		if lastAccessVersion.CompareAndSwap(prev, next) {
			return next
		}
	}
}

// Pusher delivers state to agents (implemented by the agent hub).
type Pusher interface {
	PushDesired(serverID string, b *agentproto.Bundle)
	PushAccess(serverID string, a *agentproto.Access)
}

// Builder compiles and versions desired state.
type Builder struct {
	DB       *gorm.DB
	Settings *settings.Service
	Pusher   Pusher
	// NginxRender renders managed nginx files for a server (optional module).
	NginxRender func(db *gorm.DB, serverID string) (*agentproto.NginxConfig, []string, error)
	// AccessRefreshDelay controls coalescing for lightweight traffic-driven
	// access budget refreshes (0 defaults to 15s).
	AccessRefreshDelay time.Duration

	mu            sync.Mutex
	dirty         map[string]bool
	all           bool
	timer         *time.Timer
	accessTimer   *time.Timer
	accessPending bool
	accessGen     uint64
	accessRunning bool
	accessAgain   bool
	closed        bool
	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	building      sync.Mutex
	accessMu      sync.Mutex
}

func (b *Builder) asyncCtxLocked() context.Context {
	if b.ctx == nil {
		b.ctx, b.cancel = context.WithCancel(context.Background())
	}
	return b.ctx
}

// Close stops pending rebuild and access-refresh timers and waits for any
// in-flight asynchronous rebuild or access push to finish.
func (b *Builder) Close() {
	b.mu.Lock()
	b.closed = true
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.accessTimer != nil {
		b.accessTimer.Stop()
		b.accessTimer = nil
	}
	b.accessPending = false
	b.accessAgain = false
	b.accessGen++
	cancel := b.cancel
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	b.wg.Wait()
}

// New creates a builder.
func New(db *gorm.DB, st *settings.Service) *Builder {
	return &Builder{DB: db, Settings: st, dirty: map[string]bool{}}
}

// Invalidate schedules a rebuild of the given servers (debounced).
func (b *Builder) Invalidate(serverIDs ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range serverIDs {
		if id != "" {
			b.dirty[id] = true
		}
	}
	b.schedule()
}

// InvalidateAll schedules a rebuild of every server.
func (b *Builder) InvalidateAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.all = true
	b.schedule()
}

func (b *Builder) schedule() {
	if b.closed {
		return
	}
	if b.timer != nil {
		b.timer.Stop()
	}
	b.timer = time.AfterFunc(500*time.Millisecond, b.flush)
}

// PushAccessNow immediately triggers a coalesced, non-blocking TypeAccess push
// to every server without waiting for the debounced full bundle rebuild.
func (b *Builder) PushAccessNow() {
	b.mu.Lock()
	if b.closed || b.Pusher == nil {
		b.mu.Unlock()
		return
	}
	// An immediate push supersedes any delayed traffic-driven access refresh.
	b.accessGen++
	if b.accessTimer != nil {
		b.accessTimer.Stop()
		b.accessTimer = nil
	}
	b.accessPending = false
	if b.accessRunning {
		b.accessAgain = true
		b.mu.Unlock()
		return
	}
	b.accessRunning = true
	ctx := b.asyncCtxLocked()
	b.wg.Add(1)
	b.mu.Unlock()
	go b.runAccessLoop(ctx)
}

// ScheduleAccessRefresh schedules a coalesced lightweight access-budget push
// across servers without resetting an already pending timer (so continuous
// traffic batches never starve refreshes).
func (b *Builder) ScheduleAccessRefresh() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.accessPending {
		return
	}
	delay := b.AccessRefreshDelay
	if delay <= 0 {
		delay = 15 * time.Second
	}
	b.accessGen++
	gen := b.accessGen
	b.accessPending = true
	b.accessTimer = time.AfterFunc(delay, func() { b.flushAccess(gen) })
}

func (b *Builder) flushAccess(gen uint64) {
	b.mu.Lock()
	if b.closed || b.Pusher == nil || gen != b.accessGen {
		b.mu.Unlock()
		return
	}
	b.accessPending = false
	b.accessTimer = nil
	if b.accessRunning {
		b.accessAgain = true
		b.mu.Unlock()
		return
	}
	b.accessRunning = true
	ctx := b.asyncCtxLocked()
	b.wg.Add(1)
	b.mu.Unlock()
	b.runAccessLoop(ctx)
}

func (b *Builder) runAccessLoop(ctx context.Context) {
	defer b.wg.Done()
	for {
		if ctx.Err() != nil {
			b.mu.Lock()
			b.accessRunning = false
			b.accessAgain = false
			b.mu.Unlock()
			return
		}
		b.RefreshAccessAll(ctx)
		b.mu.Lock()
		if b.closed || !b.accessAgain {
			b.accessRunning = false
			b.accessAgain = false
			b.mu.Unlock()
			return
		}
		b.accessAgain = false
		b.mu.Unlock()
	}
}

// RefreshAccessAll computes access budgets once from a shared snapshot and
// pushes TypeAccess to every server without rebuilding core configs.
func (b *Builder) RefreshAccessAll(ctx context.Context) {
	if b.Pusher == nil {
		return
	}
	b.accessMu.Lock()
	defer b.accessMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	db := b.DB.WithContext(ctx)
	now := time.Now().UTC()
	ver := nextAccessVersion(now)
	site := b.Settings.Site()
	snap, err := access.Load(db, now)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("access refresh snapshot failed", "err", err)
		}
		return
	}
	var servers []model.Server
	if err := db.Select("id", "offline_grace_sec").Find(&servers).Error; err != nil {
		if ctx.Err() == nil {
			slog.Error("access refresh servers failed", "err", err)
		}
		return
	}
	for _, srv := range servers {
		if ctx.Err() != nil {
			return
		}
		acc, err := buildAccessWithSnap(db, snap, site, srv, ver)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("access refresh build failed", "server_id", srv.ID, "err", err)
			}
			continue
		}
		b.Pusher.PushAccess(srv.ID, acc)
	}
}

// BuildAccess compiles only the access state (identities, budgets, limits) of
// a server without compiling core configs, routing, forward rules or nginx.
func (b *Builder) BuildAccess(ctx context.Context, serverID string) (*agentproto.Access, error) {
	db := b.DB.WithContext(ctx)
	var srv model.Server
	if err := db.Select("id", "offline_grace_sec").Where("id = ?", serverID).Take(&srv).Error; err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	ver := nextAccessVersion(now)
	site := b.Settings.Site()
	snap, err := access.Load(db, now)
	if err != nil {
		return nil, err
	}
	return buildAccessWithSnap(db, snap, site, srv, ver)
}

func buildAccessWithSnap(db *gorm.DB, snap *access.Snapshot, site settings.Site, srv model.Server, ver int64) (*agentproto.Access, error) {
	acc := &agentproto.Access{
		Policy: agentproto.AccessPolicy{
			OfflineGraceSec:    srv.OfflineGraceSec,
			OfflineBudgetBytes: site.OfflineBudgetBytes,
			Enforce:            true,
		},
	}
	if acc.Policy.OfflineGraceSec == 0 {
		acc.Policy.OfflineGraceSec = site.OfflineGraceSec
	}
	var coreIDs []string
	if err := db.Model(&model.CoreInstance{}).Where("server_id = ? AND enabled = ?", srv.ID, true).Pluck("id", &coreIDs).Error; err != nil {
		return nil, err
	}
	if len(coreIDs) > 0 {
		var inIDs []string
		if err := db.Model(&model.Inbound{}).Where("server_id = ? AND enabled = ? AND core_instance_id IN ?", srv.ID, true, coreIDs).Pluck("id", &inIDs).Error; err != nil {
			return nil, err
		}
		inSet := make(map[string]bool, len(inIDs))
		for _, id := range inIDs {
			inSet[id] = true
		}
		nodes := map[string]*model.Node{}
		for id, n := range snap.Nodes {
			if !n.Enabled || n.Type == model.NodeExternal {
				continue
			}
			if inSet[snap.ResolveInbound(n)] {
				nodes[id] = n
			}
		}
		userIDs := make([]string, 0, len(snap.Users))
		for uid := range snap.Users {
			userIDs = append(userIDs, uid)
		}
		sort.Strings(userIDs)
		for _, uid := range userIDs {
			u := snap.Users[uid]
			for nid, g := range snap.UserNodes(uid) {
				n, ok := nodes[nid]
				if !ok {
					continue
				}
				appendGrantAccess(acc, snap, site, access.Identity(u.ID, n.ID), grantRef{g: g, n: n, u: u})
			}
		}
	}
	sort.Slice(acc.Identities, func(i, j int) bool {
		return acc.Identities[i].Identity < acc.Identities[j].Identity
	})
	acc.Version = ver
	return acc, nil
}

func appendGrantAccess(acc *agentproto.Access, snap *access.Snapshot, site settings.Site, identity string, gr grantRef) {
	acc.Identities = append(acc.Identities, agentproto.Identity{
		Identity:    identity,
		UserID:      gr.u.ID,
		NodeID:      gr.n.ID,
		ExpireAt:    gr.g.ExpireAt,
		BudgetBytes: access.Budget(gr.g, gr.n, gr.u, 0),
	})
	ents := snap.Entitlements[gr.u.ID]
	if rules := access.AutoLimits(ents, site.AutoLimits); len(rules) > 0 {
		if acc.Limits.Auto == nil {
			acc.Limits.Auto = map[string][]agentproto.AutoLimit{}
		}
		acc.Limits.Auto[gr.u.ID] = rules
	}
	if l := access.EffectiveLimit(gr.u, ents); l != (agentproto.UserLimit{}) {
		if acc.Limits.Users == nil {
			acc.Limits.Users = map[string]agentproto.UserLimit{}
		}
		acc.Limits.Users[gr.u.ID] = l
	}
	// 节点限速: a different limit on this node gets a quota of its own ("<user>/<node>")
	if l, differs := access.EffectiveNodeLimit(gr.u, ents, gr.g.Entitlements, gr.n.ID); differs {
		if acc.Limits.Users == nil {
			acc.Limits.Users = map[string]agentproto.UserLimit{}
		}
		acc.Limits.Users[gr.u.ID+"/"+gr.n.ID] = l
	}
	if v := gr.n.SpeedLimitBps; v > 0 {
		if acc.Limits.Nodes == nil {
			acc.Limits.Nodes = map[string]agentproto.NodeLimit{}
		}
		acc.Limits.Nodes[gr.n.ID] = agentproto.NodeLimit{UpBps: v, DownBps: v}
	}
}

func (b *Builder) flush() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	ids := make([]string, 0, len(b.dirty))
	for id := range b.dirty {
		ids = append(ids, id)
	}
	all := b.all
	b.dirty, b.all = map[string]bool{}, false
	ctx := b.asyncCtxLocked()
	b.wg.Add(1)
	b.mu.Unlock()
	defer b.wg.Done()
	if all {
		var servers []model.Server
		if err := b.DB.WithContext(ctx).Select("id").Find(&servers).Error; err != nil {
			if ctx.Err() == nil {
				slog.Error("desired state server list failed", "err", err)
			}
			return
		}
		ids = ids[:0]
		for _, s := range servers {
			ids = append(ids, s.ID)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if _, _, err := b.Rebuild(ctx, id, "配置变更"); err != nil && ctx.Err() == nil {
			slog.Error("desired state rebuild failed", "server_id", id, "err", err)
		}
	}
}

// Rebuild compiles the bundle and stores a new revision when the digest
// changed. Returns the revision and whether it changed.
func (b *Builder) Rebuild(ctx context.Context, serverID, reason string) (*model.ConfigRevision, bool, error) {
	b.building.Lock()
	defer b.building.Unlock()
	bundle, warnings, err := b.Build(ctx, serverID)
	if err != nil {
		if ctx.Err() == nil {
			b.DB.Model(&model.Server{}).Where("id = ?", serverID).Update("last_apply_error", truncate("compile: "+err.Error(), 1000))
		}
		return nil, false, err
	}
	for _, w := range warnings {
		slog.Warn("desired state warning", "server_id", serverID, "warning", w)
	}
	var srv model.Server
	if err := b.DB.Where("id = ?", serverID).Take(&srv).Error; err != nil {
		return nil, false, err
	}
	if srv.DesiredDigest == bundle.Digest {
		// configuration unchanged; still persist fresh access into the current
		// revision blob so stored revisions never retain stale pre-fix Access
		if srv.DesiredRevision > 0 {
			bundle.Revision = srv.DesiredRevision
			bundle.Digest = srv.DesiredDigest
			blob, err := Encode(bundle)
			if err != nil {
				return nil, false, err
			}
			if err := b.DB.Model(&model.ConfigRevision{}).
				Where("server_id = ? AND revision = ?", serverID, srv.DesiredRevision).
				Update("bundle", blob).Error; err != nil {
				return nil, false, err
			}
		}
		if b.Pusher != nil {
			b.Pusher.PushAccess(serverID, &bundle.Access)
		}
		var rev model.ConfigRevision
		b.DB.Where("server_id = ? AND revision = ?", serverID, srv.DesiredRevision).Take(&rev)
		return &rev, false, nil
	}
	rev, err := b.store(srv, bundle, reason, nil)
	if err != nil {
		return nil, false, err
	}
	if b.Pusher != nil {
		b.Pusher.PushDesired(serverID, bundle)
	}
	return rev, true, nil
}

// store persists bundle as a new revision.
func (b *Builder) store(srv model.Server, bundle *agentproto.Bundle, reason string, deploymentID *string) (*model.ConfigRevision, error) {
	var rev model.ConfigRevision
	err := b.DB.Transaction(func(tx *gorm.DB) error {
		var max int64
		tx.Model(&model.ConfigRevision{}).Where("server_id = ?", srv.ID).Select("COALESCE(MAX(revision),0)").Scan(&max)
		bundle.Revision = max + 1
		blob, err := Encode(bundle)
		if err != nil {
			return err
		}
		rev = model.ConfigRevision{ServerID: srv.ID, Revision: bundle.Revision, Digest: bundle.Digest, Bundle: blob,
			Status: "pending", Reason: reason, DeploymentID: deploymentID}
		if err := tx.Create(&rev).Error; err != nil {
			return err
		}
		tx.Model(&model.ConfigRevision{}).Where("server_id = ? AND status = ? AND revision < ?", srv.ID, "pending", rev.Revision).
			Update("status", "superseded")
		return tx.Model(&model.Server{}).Where("id = ?", srv.ID).Updates(map[string]any{
			"desired_revision": rev.Revision, "desired_digest": rev.Digest, "last_apply_error": ""}).Error
	})
	if err != nil {
		return nil, err
	}
	// keep the last 50 revisions
	var cutoff int64
	b.DB.Model(&model.ConfigRevision{}).Where("server_id = ?", srv.ID).Order("revision desc").Offset(50).Limit(1).Select("revision").Scan(&cutoff)
	if cutoff > 0 {
		b.DB.Where("server_id = ? AND revision <= ? AND status <> ?", srv.ID, cutoff, "applied").Delete(&model.ConfigRevision{})
	}
	return &rev, nil
}

// Encode compresses and encrypts a bundle for storage.
func Encode(bundle *agentproto.Bundle) ([]byte, error) {
	raw, err := jsonMarshal(bundle)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(raw)
	zw.Close()
	kr := secret.Default()
	if kr == nil {
		return nil, errors.New("keyring not initialised")
	}
	enc, err := kr.Encrypt(buf.Bytes())
	return []byte(enc), err
}

// Decode reverses Encode.
func Decode(blob []byte) (*agentproto.Bundle, error) {
	kr := secret.Default()
	if kr == nil {
		return nil, errors.New("keyring not initialised")
	}
	gz, err := kr.Decrypt(string(blob))
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(zr, 64<<20))
	if err != nil {
		return nil, err
	}
	var b agentproto.Bundle
	if err := jsonUnmarshal(raw, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

// Latest returns the latest desired bundle of a server (nil if none),
// overlaying fresh access state so stale budgets, limits or offline policy are
// never delivered on reconnect or resync.
func (b *Builder) Latest(serverID string) (*agentproto.Bundle, error) {
	var srv model.Server
	if err := b.DB.Select("id", "desired_revision").Where("id = ?", serverID).Take(&srv).Error; err != nil {
		return nil, err
	}
	if srv.DesiredRevision == 0 {
		return nil, nil
	}
	var rev model.ConfigRevision
	if err := b.DB.Where("server_id = ? AND revision = ?", serverID, srv.DesiredRevision).Take(&rev).Error; err != nil {
		return nil, err
	}
	bundle, err := Decode(rev.Bundle)
	if err != nil {
		return nil, err
	}
	acc, err := b.BuildAccess(context.Background(), serverID)
	if err != nil {
		return nil, err
	}
	bundle.Access = *acc
	return bundle, nil
}

// Revision returns a stored bundle.
func (b *Builder) Revision(serverID string, revision int64) (*agentproto.Bundle, error) {
	var rev model.ConfigRevision
	if err := b.DB.Where("server_id = ? AND revision = ?", serverID, revision).Take(&rev).Error; err != nil {
		return nil, err
	}
	return Decode(rev.Bundle)
}

// Rollback re-issues the content of an older revision as a new revision.
func (b *Builder) Rollback(ctx context.Context, serverID string, revision int64) (*model.ConfigRevision, error) {
	old, err := b.Revision(serverID, revision)
	if err != nil {
		return nil, err
	}
	var srv model.Server
	if err := b.DB.Where("id = ?", serverID).Take(&srv).Error; err != nil {
		return nil, err
	}
	old.GeneratedAt = time.Now().UTC()
	old.Digest = old.ComputeDigest()
	rev, err := b.store(srv, old, fmt.Sprintf("rollback to revision %d", revision), nil)
	if err != nil {
		return nil, err
	}
	if b.Pusher != nil {
		b.Pusher.PushDesired(serverID, old)
	}
	return rev, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ---------------------------------------------------------------------------
// Compilation
// ---------------------------------------------------------------------------

type buildCtx struct {
	db        *gorm.DB
	now       time.Time
	site      settings.Site
	server    model.Server
	snap      *access.Snapshot
	outbounds map[string]*model.Outbound
	certs     map[string]*model.Certificate
	warnings  []string
}

// Build compiles the desired state of a server without persisting it.
func (b *Builder) Build(ctx context.Context, serverID string) (*agentproto.Bundle, []string, error) {
	db := b.DB.WithContext(ctx)
	now := time.Now().UTC()
	accessVer := nextAccessVersion(now)
	bc := &buildCtx{db: db, now: now, site: b.Settings.Site(), certs: map[string]*model.Certificate{}, outbounds: map[string]*model.Outbound{}}
	if err := db.Where("id = ?", serverID).Take(&bc.server).Error; err != nil {
		return nil, nil, err
	}
	snap, err := access.Load(db, bc.now)
	if err != nil {
		return nil, nil, err
	}
	bc.snap = snap
	var outs []*model.Outbound
	if err := db.Where("server_id IS NULL OR server_id = ?", serverID).Find(&outs).Error; err != nil {
		return nil, nil, err
	}
	for _, o := range outs {
		bc.outbounds[o.ID] = o
	}
	bundle := &agentproto.Bundle{ServerID: serverID, GeneratedAt: bc.now,
		Settings: agentproto.AgentSettings{HeartbeatSec: 10, CollectSec: 10, ReportSec: 30, TrafficMonitor: bc.server.TrafficMonitor}}
	bundle.Access.Policy = agentproto.AccessPolicy{
		OfflineGraceSec:    bc.server.OfflineGraceSec,
		OfflineBudgetBytes: bc.site.OfflineBudgetBytes,
		Enforce:            true,
	}
	if bundle.Access.Policy.OfflineGraceSec == 0 {
		bundle.Access.Policy.OfflineGraceSec = bc.site.OfflineGraceSec
	}

	var cores []model.CoreInstance
	if err := db.Where("server_id = ? AND enabled = ?", serverID, true).Order("name").Find(&cores).Error; err != nil {
		return nil, nil, err
	}
	var inbounds []model.Inbound
	if err := db.Where("server_id = ? AND enabled = ?", serverID, true).Order("port").Find(&inbounds).Error; err != nil {
		return nil, nil, err
	}
	identities := map[string]bool{}
	for _, ci := range cores {
		var mine []model.Inbound
		for _, ib := range inbounds {
			if ib.CoreInstanceID == ci.ID {
				mine = append(mine, ib)
			}
		}
		cc, ids, err := bc.compileCore(ci, mine, &bundle.Access)
		if err != nil {
			return nil, nil, fmt.Errorf("core %s: %w", ci.Name, err)
		}
		if cc == nil {
			continue
		}
		bundle.Cores = append(bundle.Cores, *cc)
		for _, id := range ids {
			identities[id] = true
		}
		for _, ib := range mine {
			if ph := ib.Settings.V["port_hopping"]; ph != nil && ib.Protocol == "hysteria2" {
				if s, ok := ph.(string); ok && s != "" {
					lo, hi, err := protocol.ParsePortRange(s)
					if err == nil {
						bundle.PortHops = append(bundle.PortHops, agentproto.PortHop{ID: ib.ID, Network: "udp", FromPort: lo, ToPort: hi, Target: ib.Port})
					}
				}
			}
		}
	}
	// forward rules
	fwd, err := bc.forwardRules()
	if err != nil {
		return nil, nil, err
	}
	bundle.Forward = fwd
	// certificates
	ids := make([]string, 0, len(bc.certs))
	for id := range bc.certs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c := bc.certs[id]
		bundle.Certificates = append(bundle.Certificates, agentproto.Certificate{ID: c.ID, Version: c.Version, CertPEM: c.CertPEM, KeyPEM: c.KeyPEM.Plain()})
	}
	// wireguard
	wg, err := bc.wireguard()
	if err != nil {
		return nil, nil, err
	}
	bundle.WireGuard = wg
	if b.NginxRender != nil {
		ng, certIDs, err := b.NginxRender(db, serverID)
		if err != nil {
			return nil, nil, fmt.Errorf("nginx: %w", err)
		}
		bundle.Nginx = ng
		for _, cid := range certIDs {
			if _, ok := bc.certs[cid]; ok {
				continue
			}
			var c model.Certificate
			if db.Where("id = ?", cid).Take(&c).Error == nil && c.CertPEM != "" {
				bc.certs[cid] = &c
				bundle.Certificates = append(bundle.Certificates, agentproto.Certificate{ID: c.ID, Version: c.Version, CertPEM: c.CertPEM, KeyPEM: c.KeyPEM.Plain()})
			}
		}
	}
	sort.Slice(bundle.Access.Identities, func(i, j int) bool {
		return bundle.Access.Identities[i].Identity < bundle.Access.Identities[j].Identity
	})
	bundle.Access.Version = accessVer
	bundle.Digest = bundle.ComputeDigest()
	return bundle, bc.warnings, nil
}

// certPaths returns placeholder paths of a certificate and registers it.
func (bc *buildCtx) certPaths(id string) (string, string, error) {
	if id == "" {
		return "", "", errors.New("no certificate selected")
	}
	if _, ok := bc.certs[id]; !ok {
		c := &model.Certificate{}
		if err := bc.db.Where("id = ?", id).Take(c).Error; err != nil {
			return "", "", fmt.Errorf("certificate %s not found", id)
		}
		if c.CertPEM == "" || !c.KeyPEM.IsSet() {
			return "", "", fmt.Errorf("certificate %s has not been issued yet", c.Name)
		}
		bc.certs[id] = c
	}
	dir := agentproto.PlaceholderCertDir + "/" + id
	return dir + "/fullchain.pem", dir + "/privkey.pem", nil
}

func (bc *buildCtx) features(kind string) core.Features {
	return core.Features{Version: bc.server.Capabilities.V.Cores[kind].Version}
}

// compileCore compiles one core instance.
func (bc *buildCtx) compileCore(ci model.CoreInstance, inbounds []model.Inbound, acc *agentproto.Access) (*agentproto.CoreConfig, []string, error) {
	adapter, err := core.Get(ci.Kind)
	if err != nil {
		return nil, nil, err
	}
	inIDs := map[string]bool{}
	for _, ib := range inbounds {
		inIDs[ib.ID] = true
	}
	// nodes terminating here
	nodes := map[string]*model.Node{}
	for id, n := range bc.snap.Nodes {
		if !n.Enabled || n.Type == model.NodeExternal {
			continue
		}
		if inIDs[bc.snap.ResolveInbound(n)] {
			nodes[id] = n
		}
	}
	// user grants per node
	byInbound := map[string][]grantRef{}
	var identRefs []routing.IdentityRef
	var userIDs []string
	for uid := range bc.snap.Users {
		userIDs = append(userIDs, uid)
	}
	sort.Strings(userIDs)
	for _, uid := range userIDs {
		u := bc.snap.Users[uid]
		for nid, g := range bc.snap.UserNodes(uid) {
			n, ok := nodes[nid]
			if !ok {
				continue
			}
			ib := bc.snap.ResolveInbound(n)
			byInbound[ib] = append(byInbound[ib], grantRef{g: g, n: n, u: u})
			var plans []string
			for _, e := range g.Entitlements {
				plans = append(plans, e.PlanID)
			}
			identRefs = append(identRefs, routing.IdentityRef{Identity: access.Identity(uid, nid), UserID: uid,
				ParentID: model.Deref(u.ParentID), GroupID: model.Deref(u.GroupID), NodeID: nid, InboundID: ib, PlanIDs: plans})
		}
	}
	creds, err := bc.ensureCredentials(byInbound)
	if err != nil {
		return nil, nil, err
	}
	// link credentials for landing outbounds that target these inbounds
	var links []model.Outbound
	if len(inIDs) > 0 {
		ids := make([]string, 0, len(inIDs))
		for id := range inIDs {
			ids = append(ids, id)
		}
		bc.db.Where("landing_inbound_id IN ? AND enabled = ?", ids, true).Find(&links)
	}
	linkCreds := map[string][]model.LinkCredential{}
	landingLinkInbounds := map[string]bool{}
	for _, l := range links {
		if lid := model.Deref(l.LinkCredentialID); lid != "" {
			var lc model.LinkCredential
			if bc.db.Where("id = ?", lid).Take(&lc).Error == nil {
				ib := model.Deref(l.LandingInboundID)
				linkCreds[ib] = append(linkCreds[ib], lc)
				landingLinkInbounds[ib] = true
			}
		}
	}
	// probe credentials (admin subscriptions, real proxy speed tests) for nodes terminating here
	if len(nodes) > 0 {
		nodeIDs := make([]string, 0, len(nodes))
		for id := range nodes {
			nodeIDs = append(nodeIDs, id)
		}
		var probes []model.LinkCredential
		bc.db.Where("owner_kind = ? AND owner_id IN ?", "probe", nodeIDs).Find(&probes)
		for _, lc := range probes {
			if n := nodes[lc.OwnerID]; n != nil {
				ib := bc.snap.ResolveInbound(n)
				linkCreds[ib] = append(linkCreds[ib], lc)
			}
		}
	}

	in := &core.CompileInput{Instance: ci, Features: bc.features(ci.Kind), LogLevel: ci.LogLevel, RuleSets: map[string]core.RuleSetRef{}}
	var identities []string
	var inRefs []routing.InboundRef
	for _, ib := range inbounds {
		ii := core.InboundInput{Inbound: ib, RealityPrivateKey: ib.RealityPrivateKey.Plain(), SSServerKey: ib.SSServerKey.Plain()}
		if ib.Security.V.Type == "tls" {
			ii.CertPath, ii.KeyPath, err = bc.certPaths(ib.Security.V.CertificateID)
			if err != nil {
				return nil, nil, fmt.Errorf("inbound %s: %w", ib.Name, err)
			}
		}
		method, _ := ib.Settings.V["method"].(string)
		for _, gr := range byInbound[ib.ID] {
			uc := creds[gr.u.ID+"|"+gr.n.ID]
			if uc == nil {
				continue
			}
			c := protocol.DeriveCredential(ib.Protocol, method, uc.Identity, uc.UUID.Plain(), uc.Secret.Plain())
			ii.Users = append(ii.Users, core.UserCred{Identity: uc.Identity, UUID: c.UUID, Password: c.Password, Username: c.Username})
			identities = append(identities, uc.Identity)
			appendGrantAccess(acc, bc.snap, bc.site, uc.Identity, gr)
		}
		for _, lc := range linkCreds[ib.ID] {
			c := protocol.DeriveCredential(ib.Protocol, method, lc.Identity, lc.UUID.Plain(), lc.Secret.Plain())
			ii.Users = append(ii.Users, core.UserCred{Identity: lc.Identity, UUID: c.UUID, Password: c.Password, Username: c.Username})
		}
		sort.Slice(ii.Users, func(i, j int) bool { return ii.Users[i].Identity < ii.Users[j].Identity })
		tags := []string{ib.Tag}
		for i := range ib.ExtraListen.V {
			tags = append(tags, fmt.Sprintf("%s-%d", ib.Tag, i+1))
		}
		inRefs = append(inRefs, routing.InboundRef{ID: ib.ID, Tags: tags, Shared: landingLinkInbounds[ib.ID]})
		in.Inbounds = append(in.Inbounds, ii)
	}

	// routing
	env := &routing.Env{ServerID: bc.server.ID, CoreID: ci.ID, Inbounds: inRefs, Identities: identRefs, Nodes: nodes, AllNodes: bc.snap.Nodes,
		Outbounds: bc.outbounds, RuleSets: map[string]*model.RuleSet{}}
	var policies []model.RoutingPolicy
	bc.db.Where("enabled = ?", true).Find(&policies)
	if len(policies) > 0 {
		pids := make([]string, len(policies))
		for i, p := range policies {
			pids[i] = p.ID
		}
		var rules []model.RoutingRule
		bc.db.Where("policy_id IN ?", pids).Find(&rules)
		byPolicy := map[string][]model.RoutingRule{}
		for _, r := range rules {
			byPolicy[r.PolicyID] = append(byPolicy[r.PolicyID], r)
		}
		for _, p := range policies {
			env.Policies = append(env.Policies, routing.Policy{Policy: p, Rules: byPolicy[p.ID]})
		}
	}
	bc.db.Where("enabled = ?", true).Find(&env.Exits)
	var sets []*model.RuleSet
	bc.db.Where("enabled = ?", true).Find(&sets)
	for _, rs := range sets {
		env.RuleSets[rs.ID] = rs
		in.RuleSets[routing.RuleSetTag(rs)] = RuleSetRef(rs)
	}
	res := routing.Compile(env)
	for _, is := range res.Issues {
		bc.warnings = append(bc.warnings, fmt.Sprintf("routing: %s", is.Message))
	}
	var filteredRules []core.Rule
	for _, r := range res.Rules {
		m := r.Match
		if len(m.RuleSets) > 0 && !hasDirectDest(m) {
			hasEntry := false
			for _, tag := range m.RuleSets {
				if ref, ok := in.RuleSets[tag]; ok && ref.HasEntries() {
					hasEntry = true
					break
				}
			}
			if !hasEntry {
				bc.warnings = append(bc.warnings, fmt.Sprintf("routing: skipped rule %q because rule set(s) %s have no inline/compiled entries", r.Name, strings.Join(m.RuleSets, ",")))
				continue
			}
		}
		filteredRules = append(filteredRules, r)
	}
	in.Rules = filteredRules
	in.FinalTag = res.FinalTag

	// outbounds: defaults + used (with dependencies) + synthetic
	in.Outbounds = []core.OutboundInput{{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock}}
	added := map[string]bool{}
	var addOut func(id string) error
	addOut = func(id string) error {
		if added[id] {
			return nil
		}
		o, ok := bc.outbounds[id]
		if !ok {
			return fmt.Errorf("outbound %s not found", id)
		}
		added[id] = true
		if v := model.Deref(o.ViaOutboundID); v != "" {
			if err := addOut(v); err != nil {
				return err
			}
		}
		for _, m := range o.Members.V {
			if err := addOut(m); err != nil {
				return err
			}
		}
		if f := model.Deref(o.FallbackID); f != "" {
			if err := addOut(f); err != nil {
				return err
			}
		}
		oi, err := bc.outboundInput(o)
		if err != nil {
			return err
		}
		in.Outbounds = append(in.Outbounds, oi)
		return nil
	}
	if is := routing.DetectOutboundLoops(bc.outbounds); len(is) > 0 {
		return nil, nil, errors.New(is[0].Message)
	}
	for _, id := range res.UsedOutbounds {
		if err := addOut(id); err != nil {
			return nil, nil, err
		}
	}
	in.Outbounds = append(in.Outbounds, res.Synthetic...)
	if res.FinalTag != "direct" && res.FinalTag != "block" {
		found := false
		for _, o := range in.Outbounds {
			if o.Tag == res.FinalTag {
				found = true
			}
		}
		if !found {
			in.FinalTag = "direct"
		}
	}
	// DNS
	dnsIn, detours := bc.dnsInput(ci)
	for _, id := range detours {
		if err := addOut(id); err != nil {
			return nil, nil, fmt.Errorf("dns detour: %w", err)
		}
	}
	in.DNS = dnsIn

	if len(in.Inbounds) == 0 && len(res.Rules) == 0 {
		// an instance with nothing to serve is still started (keeps outbound use for chains)
		bc.warnings = append(bc.warnings, fmt.Sprintf("core %s has no enabled inbounds", ci.Name))
	}
	out, err := adapter.Compile(in)
	if err != nil {
		return nil, nil, err
	}
	bc.warnings = append(bc.warnings, out.Warnings...)
	cfg, dnsAuto, err := bc.manageXray(ci, out.Config)
	if err != nil {
		return nil, nil, err
	}
	cc := &agentproto.CoreConfig{InstanceID: ci.ID, Kind: ci.Kind, Version: ci.Version, APIPort: ci.APIPort, Config: cfg,
		Identities: identities, DNSAuto: dnsAuto}
	for _, p := range out.Listen {
		cc.Listen = append(cc.Listen, agentproto.PortSpec{Network: p.Network, Port: p.Port})
	}
	return cc, identities, nil
}

func hasDirectDest(m model.RouteMatch) bool {
	return len(m.Domain) > 0 || len(m.DomainSuffix) > 0 || len(m.DomainKeyword) > 0 ||
		len(m.DomainRegex) > 0 || len(m.GeoSite) > 0 || len(m.IPCIDR) > 0 || len(m.GeoIP) > 0
}

// RuleSetRef converts a stored rule set into a compiler reference.
func RuleSetRef(rs *model.RuleSet) core.RuleSetRef {
	ref := core.RuleSetRef{Tag: routing.RuleSetTag(rs), Kind: rs.Kind}
	switch rs.Kind {
	case "geoip", "geosite":
		ref.GeoCode = strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(rs.Name, "geoip-"), "geosite-"))
		if rs.Format == "srs" && rs.URL != "" {
			ref.RemoteURL = rs.URL
		}
		return ref
	}
	var lines []string
	switch rs.Format {
	case "yaml":
		var doc struct {
			Payload []string `yaml:"payload"`
		}
		if err := yaml.Unmarshal([]byte(rs.Content), &doc); err == nil {
			lines = doc.Payload
		}
	case "srs", "mrs":
		return ref
	default:
		lines = strings.Split(rs.Content, "\n")
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		kind, val, found := strings.Cut(line, ",")
		if !found {
			// plain list: CIDR/IP or domain suffix (including Clash +. / *. / . prefix)
			if strings.Contains(line, "/") || net.ParseIP(line) != nil {
				ref.CIDRs = append(ref.CIDRs, line)
			} else {
				clean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(line, "+."), "*."), ".")
				if clean != "" {
					ref.Suffix = append(ref.Suffix, clean)
				}
			}
			continue
		}
		val = strings.TrimSpace(strings.Split(val, ",")[0])
		switch strings.ToUpper(strings.TrimSpace(kind)) {
		case "DOMAIN", "FULL":
			ref.Domains = append(ref.Domains, val)
		case "DOMAIN-SUFFIX", "DOMAIN_SUFFIX":
			clean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(val, "+."), "*."), ".")
			if clean != "" {
				ref.Suffix = append(ref.Suffix, clean)
			}
		case "DOMAIN-KEYWORD", "KEYWORD":
			ref.Keyword = append(ref.Keyword, val)
		case "DOMAIN-REGEX", "REGEXP":
			ref.Regex = append(ref.Regex, val)
		case "IP-CIDR", "IP-CIDR6", "IP_CIDR":
			ref.CIDRs = append(ref.CIDRs, val)
		}
	}
	return ref
}

type grantRef struct {
	g *access.Grant
	n *model.Node
	u *model.User
}

// manageXray adds what 服务器 → Xray → 配置 sets: the metrics and gRPC API
// services and the custom configuration, and whether the agent fills in DNS
// itself (DNS 自动). Agents before 0.1.1 (no XrayManage) get none of the
// services or DNS auto mode: their Xray lacks those features.
func (bc *buildCtx) manageXray(ci model.CoreInstance, compiled json.RawMessage) (json.RawMessage, bool, error) {
	if ci.Kind != "xray" {
		return compiled, false, nil
	}
	manage := bc.server.Capabilities.V.XrayManage
	cfg := compiled
	var err error
	if len(ci.Overrides.V) > 0 {
		if cfg, err = core.MergeXray(cfg, ci.Overrides.V); err != nil {
			return nil, false, fmt.Errorf("custom configuration: %w", err)
		}
	}
	// the switches go in last but leave what the custom configuration set
	svc := map[string]any{}
	if manage && ci.Metrics && ci.Overrides.V["metrics"] == nil {
		svc["metrics"] = map[string]any{"tag": "metrics", "listen": fmt.Sprintf("127.0.0.1:%d", core.XrayMetricsPort)}
	}
	if manage && ci.GRPC && ci.Overrides.V["api"] == nil {
		port := ci.APIPort
		if port == 0 {
			port = core.XrayAPIPort
		}
		svc["api"] = map[string]any{"tag": "api", "listen": fmt.Sprintf("127.0.0.1:%d", port), "services": core.XrayAPIServices(cfg)}
	}
	if cfg, err = core.MergeXray(cfg, svc); err != nil {
		return nil, false, err
	}
	if !manage || ci.DNSMode == "system" {
		return cfg, false, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(cfg, &top); err != nil {
		return nil, false, err
	}
	_, hasDNS := top["dns"]
	return cfg, !hasDNS, nil
}
