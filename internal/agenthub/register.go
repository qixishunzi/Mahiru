package agenthub

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qixishunzi/Mahiru-Agent/scripts"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/auth"
	"mahiru/internal/geodata"
	"mahiru/internal/model"
	"mahiru/pkg/id"
	"mahiru/pkg/ratelimit"
)

var regLimiter = ratelimit.NewKeyed(10, 5)

// RegisterOptions configures registration endpoints.
type RegisterOptions struct {
	PanelURL  func() string // externally reachable panel URL for agents
	BinaryDir string
	Geo       *geodata.Store // geo databases for geoip:/geosite: rules (nil: not served)
}

// MountRegistration mounts registration, install script and binary download.
func (h *Hub) MountRegistration(r *gin.Engine, o RegisterOptions) {
	r.POST("/api/agent/v1/register", func(c *gin.Context) { h.register(c, o) })
	r.GET("/install-agent.sh", func(c *gin.Context) {
		c.Header("Content-Type", "text/x-shellscript; charset=utf-8")
		c.Header("Cache-Control", "no-store")
		c.String(200, strings.ReplaceAll(scripts.Node, "__MAHIRU_PANEL_URL__", strings.TrimSuffix(o.PanelURL(), "/")))
	})
	var shaMu sync.Mutex
	shaCache := map[string]string{}
	gz := &gzipCache{}
	if o.Geo != nil {
		r.GET("/api/agent/v1/geodata/:file", func(c *gin.Context) { h.serveGeo(c, o.Geo) })
	}
	r.GET("/api/agent/v1/download/:file", func(c *gin.Context) {
		name := c.Param("file")
		sum := strings.HasSuffix(name, ".sha256")
		name = strings.TrimSuffix(name, ".sha256")
		if name != "mahiru-agent-linux-amd64" && name != "mahiru-agent-linux-arm64" {
			c.AbortWithStatus(404)
			return
		}
		p := filepath.Join(o.BinaryDir, name)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			c.AbortWithStatusJSON(404, gin.H{"error": gin.H{"code": "not_found", "message": "agent binary not available on this panel; build it with `make build` and copy it to the agent binary directory"}})
			return
		}
		shaMu.Lock()
		key := fmt.Sprintf("%s|%d|%d", name, st.Size(), st.ModTime().UnixNano())
		hexsum, ok := shaCache[key]
		shaMu.Unlock()
		if !ok {
			f, err := os.Open(p)
			if err != nil {
				c.AbortWithStatus(500)
				return
			}
			hsh := sha256.New()
			io.Copy(hsh, f)
			f.Close()
			hexsum = hex.EncodeToString(hsh.Sum(nil))
			shaMu.Lock()
			shaCache[key] = hexsum
			shaMu.Unlock()
		}
		if sum {
			c.String(200, hexsum+"  "+name+"\n")
			return
		}
		c.Header("X-Checksum-Sha256", hexsum)
		c.Header("Vary", "Accept-Encoding")
		// gzip is a third of the size: it matters on slow cross-border links.
		// The checksum is of the binary itself, as before.
		if strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
			if data, err := gz.get(p, key); err == nil {
				c.Header("Content-Encoding", "gzip")
				c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
				c.Data(200, "application/octet-stream", data)
				return
			}
		}
		c.FileAttachment(p, name)
	})
}

// gzipCache keeps the gzip-compressed agent binaries in memory (the binary
// directory is read-only for the panel), rebuilt when a file changes.
type gzipCache struct {
	mu   sync.Mutex
	data map[string][]byte // path -> gzip
	keys map[string]string // path -> size|mtime key
}

func (g *gzipCache) get(path, key string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.keys[path] == key {
		return g.data[path], nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := io.Copy(zw, f); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if g.data == nil {
		g.data, g.keys = map[string][]byte{}, map[string]string{}
	}
	g.data[path], g.keys[path] = buf.Bytes(), key
	return buf.Bytes(), nil
}

func (h *Hub) register(c *gin.Context, o RegisterOptions) {
	if h.TransportOK != nil && !h.TransportOK(c) {
		c.AbortWithStatusJSON(403, gin.H{"error": gin.H{"code": "insecure_transport", "message": "agents must register over HTTPS"}})
		return
	}
	if !regLimiter.Allow(c.ClientIP()) {
		c.AbortWithStatusJSON(429, gin.H{"error": gin.H{"code": "rate_limited", "message": "too many requests"}})
		return
	}
	var req agentproto.RegisterRequest
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 1<<20)).Decode(&req); err != nil || req.Token == "" {
		c.AbortWithStatusJSON(400, gin.H{"error": gin.H{"code": "bad_request", "message": "invalid request"}})
		return
	}
	cred := auth.RandomToken(32)
	var serverID string
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var rt model.RegistrationToken
		if err := tx.Where("token_hash = ?", auth.HashToken(req.Token)).Take(&rt).Error; err != nil {
			return errors.New("invalid registration token")
		}
		now := time.Now().UTC()
		if rt.UsedAt != nil || now.After(rt.ExpiresAt) {
			return errors.New("registration token expired or already used")
		}
		res := tx.Model(&model.RegistrationToken{}).Where("id = ? AND used_at IS NULL", rt.ID).Update("used_at", now)
		if res.Error != nil || res.RowsAffected != 1 {
			return errors.New("registration token already used")
		}
		serverID = rt.ServerID
		var ac model.AgentCredential
		err := tx.Where("server_id = ?", serverID).Take(&ac).Error
		if model.IsNotFound(err) {
			ac = model.AgentCredential{ServerID: serverID, TokenHash: auth.HashToken(cred), LastIP: c.ClientIP()}
			return tx.Create(&ac).Error
		} else if err != nil {
			return err
		}
		return tx.Model(&ac).Updates(map[string]any{"token_hash": auth.HashToken(cred), "prev_token_hash": "", "revoked_at": nil,
			"rotated_at": now, "last_ip": c.ClientIP()}).Error
	})
	if err != nil {
		c.AbortWithStatusJSON(401, gin.H{"error": gin.H{"code": "unauthenticated", "message": err.Error()}})
		return
	}
	h.DB.Model(&model.Server{}).Where("id = ?", serverID).Updates(map[string]any{
		"hostname": req.Host.Hostname, "os": req.Host.OS, "arch": req.Host.Arch, "kernel": req.Host.Kernel, "agent_version": req.AgentVersion})
	base := strings.TrimSuffix(o.PanelURL(), "/")
	ws := strings.Replace(strings.Replace(base, "https://", "wss://", 1), "http://", "ws://", 1)
	h.Bus.Publish("server.registered", map[string]any{"server_id": serverID, "hostname": req.Host.Hostname})
	c.JSON(200, agentproto.RegisterResponse{ServerID: serverID, Credential: cred, WSURL: ws + "/api/agent/v1/ws", PollURL: base + "/api/agent/v1/poll"})
}

// CreateRegistrationToken issues a one-time token for a server.
func (h *Hub) CreateRegistrationToken(serverID, createdBy string, ttl time.Duration) (string, time.Time, error) {
	tok := "mhr_" + auth.RandomToken(24)
	exp := time.Now().UTC().Add(ttl)
	// invalidate older unused tokens of this server
	h.DB.Where("server_id = ? AND used_at IS NULL", serverID).Delete(&model.RegistrationToken{})
	err := h.DB.Create(&model.RegistrationToken{ServerID: serverID, TokenHash: auth.HashToken(tok), ExpiresAt: exp, CreatedBy: createdBy}).Error
	return tok, exp, err
}

// RotateCredential issues a new credential to an online agent. The previous
// verified working credential stays valid until the new one is confirmed
// (up to 24h, plus 10 minutes grace after confirmation) so repeated rotations
// or missed messages cannot lock an agent out.
func (h *Hub) RotateCredential(serverID string) error {
	if on, _ := h.Online(serverID); !on {
		return ErrOffline
	}
	var ac model.AgentCredential
	if err := h.DB.Where("server_id = ?", serverID).Take(&ac).Error; err != nil {
		return err
	}
	oldTokenHash := ac.TokenHash
	oldPrevHash := ac.PrevTokenHash
	oldRotatedAt := ac.RotatedAt

	nextPrev := ac.PrevTokenHash
	currentConfirmed := ac.RotatedAt == nil || (ac.LastUsedAt != nil && !ac.LastUsedAt.Before(*ac.RotatedAt))
	if nextPrev == "" || currentConfirmed {
		nextPrev = ac.TokenHash
	}

	cred := auth.RandomToken(32)
	now := time.Now().UTC()
	if err := h.DB.Model(&ac).Updates(map[string]any{
		"prev_token_hash": nextPrev,
		"token_hash":      auth.HashToken(cred),
		"rotated_at":      now,
	}).Error; err != nil {
		return err
	}
	if err := h.Send(serverID, agentproto.TypeCredRotate, agentproto.CredentialRotate{NewCredential: cred}); err != nil {
		_ = h.DB.Model(&model.AgentCredential{}).Where("id = ?", ac.ID).Updates(map[string]any{
			"token_hash":      oldTokenHash,
			"prev_token_hash": oldPrevHash,
			"rotated_at":      oldRotatedAt,
		}).Error
		return err
	}
	return nil
}

// RevokeCredential revokes the agent credential and drops the session.
func (h *Hub) RevokeCredential(serverID string) error {
	now := time.Now().UTC()
	if err := h.DB.Model(&model.AgentCredential{}).Where("server_id = ?", serverID).
		Updates(map[string]any{"revoked_at": now, "prev_token_hash": ""}).Error; err != nil {
		return err
	}
	h.mu.Lock()
	if s, ok := h.sessions[serverID]; ok {
		s.wmu.Lock()
		s.closed = true
		s.wmu.Unlock()
		s.cancel()
		delete(h.sessions, serverID)
	}
	h.mu.Unlock()
	h.DB.Model(&model.Server{}).Where("id = ?", serverID).Update("status", model.ServerOffline)
	return nil
}

// serveGeo hands an agent a geo database (ETag = SHA-256, so an unchanged
// copy costs one round trip). While the panel is still downloading it the
// agent gets 503 with Retry-After and asks again.
func (h *Hub) serveGeo(c *gin.Context, g *geodata.Store) {
	if _, err := h.authenticate(c); err != nil {
		abortAuthError(c, err)
		return
	}
	name := c.Param("file")
	if !geodata.Valid(name) {
		c.AbortWithStatus(404)
		return
	}
	f, err := g.Get(c.Request.Context(), name, 20*time.Second)
	if errors.Is(err, geodata.ErrPending) {
		c.Header("Retry-After", "5")
		c.AbortWithStatusJSON(503, gin.H{"error": gin.H{"code": "geodata_pending", "message": err.Error()}})
		return
	}
	if err != nil {
		c.AbortWithStatusJSON(503, gin.H{"error": gin.H{"code": "geodata_unavailable", "message": err.Error()}})
		return
	}
	etag := `"` + f.SHA256 + `"`
	c.Header("ETag", etag)
	c.Header("X-Checksum-Sha256", f.SHA256)
	if c.GetHeader("If-None-Match") == etag {
		c.AbortWithStatus(304)
		return
	}
	c.FileAttachment(f.Path, name)
}

// Retire is called once a server has been deleted: an online agent is told
// to uninstall itself (TaskAgentUninstall; agents too old to know it refuse
// the task and simply cannot connect again, their credential being gone),
// and the connection is closed a little later. It reports whether the
// agent was online to receive it.
func (h *Hub) Retire(serverID string) bool {
	err := h.Send(serverID, agentproto.TypeTask, agentproto.Task{TaskID: id.New("tsk"), Kind: agentproto.TaskAgentUninstall, TimeoutSec: 120})
	go func() {
		time.Sleep(15 * time.Second) // time to deliver the task (poll agents fetch it on their next poll)
		h.mu.Lock()
		if s, ok := h.sessions[serverID]; ok {
			s.cancel()
			delete(h.sessions, serverID)
		}
		h.mu.Unlock()
	}()
	return err == nil
}
