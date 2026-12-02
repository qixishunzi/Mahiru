// Package agenthub terminates agent connections on the panel: registration,
// authenticated WebSocket sessions with an HTTP polling fallback, message
// dispatch, desired-state delivery, task dispatch and offline detection.
package agenthub

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/auth"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/pkg/id"
)

// ErrOffline is returned when a server has no active session.
var ErrOffline = errors.New("agent offline")

// Handlers are domain callbacks wired by the panel.
type Handlers struct {
	Traffic     func(ctx context.Context, serverID string, b agentproto.TrafficBatch) (duplicate bool, err error)
	StateReport func(serverID string, r agentproto.StateReport)
	Health      func(serverID string, r agentproto.HealthReport)
	// Live receives the open user connections of servers with traffic
	// monitoring on (流量监听 实时).
	Live    func(serverID string, l agentproto.LiveConns)
	Latest  func(serverID string) (*agentproto.Bundle, error)
	Access  func(serverID string) (*agentproto.Access, error)
	Rebuild func(serverID string)
	// Connected runs (in its own goroutine) after an agent's hello, with the
	// host it connected through.
	Connected func(serverID, host string)
}

// session is one connected agent (ws or poll).
type session struct {
	serverID string
	via      string // ws | poll
	out      chan agentproto.Envelope
	cancel   context.CancelFunc
	lastSeen time.Time
	bootID   string
	host     string // the panel address (Host header) the agent connected through
	ip       string // the address the agent connects from (real IP behind a CDN)
}

// Hub manages agent sessions.
type Hub struct {
	DB           *gorm.DB
	Bus          *events.Bus
	H            Handlers
	OfflineAfter time.Duration
	// TransportOK decides whether a request may carry agent traffic (TLS or explicitly allowed).
	TransportOK func(c *gin.Context) bool
	// InstanceID identifies this panel process (GET /api/agent/v1/whoami).
	InstanceID string

	mu              sync.Mutex
	sessions        map[string]*session
	logs            map[string]*ring
	lastMetricWrite map[string]time.Time
	closed          bool
	cluster         *clusterState // cross-server user limits (cluster.go)
	liveOnce        sync.Once
	liveSt          *liveState // live watching (live.go)
}

// New creates a hub.
func New(db *gorm.DB, bus *events.Bus) *Hub {
	return &Hub{DB: db, Bus: bus, OfflineAfter: 45 * time.Second, InstanceID: id.Token(16), sessions: map[string]*session{}, logs: map[string]*ring{},
		lastMetricWrite: map[string]time.Time{}}
}

// Online reports whether the server has a session.
func (h *Hub) Online(serverID string) (bool, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[serverID]
	if !ok {
		return false, ""
	}
	return true, s.via
}

// Host returns the panel address (host[:port]) a connected agent uses, "" when offline.
func (h *Hub) Host(serverID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.sessions[serverID]; ok {
		return s.host
	}
	return ""
}

// Send queues a message to a server.
func (h *Hub) Send(serverID, typ string, payload any) error {
	env, err := agentproto.NewEnvelope(typ, id.New("msg"), payload)
	if err != nil {
		return err
	}
	h.mu.Lock()
	s, ok := h.sessions[serverID]
	h.mu.Unlock()
	if !ok {
		return ErrOffline
	}
	select {
	case s.out <- env:
		return nil
	default:
		return errors.New("agent send queue full")
	}
}

// PushDesired implements desired.Pusher.
func (h *Hub) PushDesired(serverID string, b *agentproto.Bundle) {
	if err := h.Send(serverID, agentproto.TypeDesired, b); err != nil && !errors.Is(err, ErrOffline) {
		slog.Warn("push desired failed", "server_id", serverID, "err", err)
	}
}

// PushAccess implements desired.Pusher.
func (h *Hub) PushAccess(serverID string, a *agentproto.Access) {
	_ = h.Send(serverID, agentproto.TypeAccess, a)
}

// ---------------------------------------------------------------------------
// Authentication
// ---------------------------------------------------------------------------

const authScheme = "Mahiru-Agent "

// authenticate validates the Authorization header and returns the server id.
func (h *Hub) authenticate(c *gin.Context) (string, error) {
	if h.TransportOK != nil && !h.TransportOK(c) {
		return "", errors.New("agents must connect over HTTPS (enable allow_insecure_agent only for lab setups)")
	}
	hdr := c.GetHeader("Authorization")
	if !strings.HasPrefix(hdr, authScheme) {
		return "", errors.New("missing agent credentials")
	}
	sid, cred, ok := strings.Cut(strings.TrimPrefix(hdr, authScheme), ":")
	if !ok || sid == "" || cred == "" {
		return "", errors.New("malformed agent credentials")
	}
	var ac model.AgentCredential
	if err := h.DB.Where("server_id = ?", sid).Take(&ac).Error; err != nil {
		auth.VerifyDummy(cred[:min(len(cred), 8)])
		return "", errors.New("unknown server")
	}
	if ac.RevokedAt != nil {
		return "", errors.New("credential revoked")
	}
	hash := auth.HashToken(cred)
	valid := auth.ConstantEqual(hash, ac.TokenHash)
	if !valid && ac.PrevTokenHash != "" && ac.RotatedAt != nil && time.Since(*ac.RotatedAt) < 10*time.Minute {
		valid = auth.ConstantEqual(hash, ac.PrevTokenHash)
	}
	if !valid {
		return "", errors.New("invalid credential")
	}
	now := time.Now().UTC()
	if ac.LastUsedAt == nil || now.Sub(*ac.LastUsedAt) > time.Minute {
		h.DB.Model(&ac).Updates(map[string]any{"last_used_at": now, "last_ip": c.ClientIP()})
	}
	return sid, nil
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

func (h *Hub) setHost(s *session, host, ip string) {
	h.mu.Lock()
	s.host, s.ip = host, ip
	h.mu.Unlock()
}

func (h *Hub) attach(serverID, via string, cancel context.CancelFunc) *session {
	if cancel == nil {
		cancel = func() {}
	}
	s := &session{serverID: serverID, via: via, out: make(chan agentproto.Envelope, 256), cancel: cancel, lastSeen: time.Now()}
	h.mu.Lock()
	if old, ok := h.sessions[serverID]; ok {
		old.cancel()
		if old.via == "poll" && via == "poll" {
			// keep queued messages for poll sessions
			close(old.out)
			for e := range old.out {
				select {
				case s.out <- e:
				default:
				}
			}
		}
	}
	h.sessions[serverID] = s
	h.mu.Unlock()
	now := time.Now().UTC()
	h.DB.Model(&model.Server{}).Where("id = ?", serverID).Updates(map[string]any{"connected_via": via, "connected_at": now})
	return s
}

func (h *Hub) detach(s *session) {
	h.mu.Lock()
	if cur, ok := h.sessions[s.serverID]; ok && cur == s {
		delete(h.sessions, s.serverID)
	}
	h.mu.Unlock()
	s.cancel()
}

// Register mounts agent endpoints on the engine root.
func (h *Hub) Register(r *gin.Engine) {
	g := r.Group("/api/agent/v1")
	g.GET("/ws", h.serveWS)
	g.POST("/poll", h.servePoll)
	// ping: an agent checks a new panel address with its credential before
	// switching to it (agent.panel_switch)
	g.GET("/ping", func(c *gin.Context) {
		sid, err := h.authenticate(c)
		if err != nil {
			c.AbortWithStatusJSON(401, gin.H{"error": gin.H{"code": "unauthenticated", "message": err.Error()}})
			return
		}
		c.JSON(200, gin.H{"server_id": sid})
	})
	// whoami: the panel checks that an address reaches this very panel
	g.GET("/whoami", func(c *gin.Context) { c.JSON(200, gin.H{"panel": h.InstanceID}) })
}

func (h *Hub) serveWS(c *gin.Context) {
	sid, err := h.authenticate(c)
	if err != nil {
		c.AbortWithStatusJSON(401, gin.H{"error": gin.H{"code": "unauthenticated", "message": err.Error()}})
		return
	}
	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	conn.SetReadLimit(32 << 20)
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	s := h.attach(sid, "ws", cancel)
	h.setHost(s, c.Request.Host, c.ClientIP())
	defer h.detach(s)
	slog.Info("agent connected", "server_id", sid, "via", "ws", "ip", c.ClientIP())
	// writer
	go func() {
		ping := time.NewTicker(30 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case env, ok := <-s.out:
				if !ok {
					return
				}
				b, _ := json.Marshal(env)
				wctx, c2 := context.WithTimeout(ctx, 30*time.Second)
				err := conn.Write(wctx, websocket.MessageText, b)
				c2()
				if err != nil {
					cancel()
					return
				}
			case <-ping.C:
				pctx, c2 := context.WithTimeout(ctx, 15*time.Second)
				err := conn.Ping(pctx)
				c2()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		var env agentproto.Envelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		h.mu.Lock()
		s.lastSeen = time.Now()
		h.mu.Unlock()
		h.dispatch(ctx, s, env)
	}
	conn.Close(websocket.StatusNormalClosure, "")
	slog.Info("agent disconnected", "server_id", sid)
}

// servePoll handles the HTTP polling fallback: the agent posts its messages
// and receives queued panel messages in the response.
func (h *Hub) servePoll(c *gin.Context) {
	sid, err := h.authenticate(c)
	if err != nil {
		c.AbortWithStatusJSON(401, gin.H{"error": gin.H{"code": "unauthenticated", "message": err.Error()}})
		return
	}
	var in []agentproto.Envelope
	if err := json.NewDecoder(http_MaxBytes(c, 32<<20)).Decode(&in); err != nil {
		c.AbortWithStatusJSON(400, gin.H{"error": gin.H{"code": "bad_request", "message": "invalid body"}})
		return
	}
	h.mu.Lock()
	s, ok := h.sessions[sid]
	h.mu.Unlock()
	if !ok || s.via != "poll" {
		s = h.attach(sid, "poll", nil)
	}
	h.mu.Lock() // lastSeen is read by MonitorOffline under h.mu
	s.lastSeen = time.Now()
	s.host, s.ip = c.Request.Host, c.ClientIP()
	h.mu.Unlock()
	for _, env := range in {
		h.dispatch(c.Request.Context(), s, env)
	}
	// long-poll up to 20s for outgoing messages
	var out []agentproto.Envelope
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	select {
	case env, ok := <-s.out:
		if ok {
			out = append(out, env)
		}
	case <-timer.C:
	case <-c.Request.Context().Done():
	}
drain:
	for len(out) < 64 {
		select {
		case env, ok := <-s.out:
			if !ok {
				break drain
			}
			out = append(out, env)
		default:
			break drain
		}
	}
	if out == nil {
		out = []agentproto.Envelope{}
	}
	c.JSON(200, out)
}

func (h *Hub) reply(s *session, typ, replyTo string, payload any) {
	env, err := agentproto.NewEnvelope(typ, id.New("msg"), payload)
	if err != nil {
		return
	}
	env.ReplyTo = replyTo
	select {
	case s.out <- env:
	default:
		slog.Warn("agent reply dropped: queue full", "server_id", s.serverID, "type", typ)
	}
}

// MonitorOffline marks servers offline when heartbeats stop.
func (h *Hub) MonitorOffline(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cutoff := time.Now().UTC().Add(-h.OfflineAfter)
		var stale []model.Server
		h.DB.Where("status = ? AND (last_heartbeat_at IS NULL OR last_heartbeat_at < ?)", model.ServerOnline, cutoff).Find(&stale)
		for _, s := range stale {
			h.mu.Lock()
			if sess, ok := h.sessions[s.ID]; ok && sess.via == "poll" && time.Since(sess.lastSeen) > h.OfflineAfter {
				delete(h.sessions, s.ID)
			}
			h.mu.Unlock()
			h.DB.Model(&model.Server{}).Where("id = ? AND status = ?", s.ID, model.ServerOnline).Update("status", model.ServerOffline)
			h.Bus.Publish("server.status", map[string]any{"server_id": s.ID, "name": s.Name, "status": model.ServerOffline, "previous": model.ServerOnline})
			slog.Warn("server offline", "server_id", s.ID, "name", s.Name)
		}
	}
}

// CloseAll terminates every agent session (used at panel shutdown so agents
// reconnect to the next panel instance instead of talking to a stopped one).
func (h *Hub) CloseAll() {
	h.mu.Lock()
	h.closed = true
	for id, s := range h.sessions {
		s.cancel()
		delete(h.sessions, id)
	}
	h.mu.Unlock()
}
