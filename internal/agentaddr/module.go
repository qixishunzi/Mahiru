// Package agentaddr changes the address agents use to reach the panel
// (Agent 通信地址) without cutting the fleet off: ① check that the address
// reaches this panel, ② switch one online agent and wait until it connects
// back through the new address, ③ switch the others one by one (each checks
// the address first and keeps the old one if it cannot reach it; offline
// agents switch when they reconnect), and only then save the setting. The
// panel's own address keeps accepting agents as their fallback.
package agentaddr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/qixishunzi/Mahiru-Agent/agentproto"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/server"
	"mahiru/pkg/safehttp"
)

// testValidFor is how long a passed single-server test allows switching all.
const testValidFor = 30 * time.Minute

type module struct {
	d *deps.Deps

	mu      sync.Mutex
	tested  map[string]time.Time // base URL -> passed single-server test
	run     *Run
	retried map[string]bool // offline agents already sent the new address this process
}

// Result is what happened to one server in a switch.
type Result struct {
	ServerID string `json:"server_id"`
	Name     string `json:"name"`
	// switched | already | kept (cannot reach the address, keeps the old one)
	// | pending (offline: switches when it reconnects) | failed (switched but
	// did not come back through the new address; it switches back by itself)
	Result  string `json:"result"`
	Message string `json:"message,omitempty"`
}

// Run is a switch of all agents.
type Run struct {
	URL      string     `json:"url"`
	Started  time.Time  `json:"started_at"`
	Finished *time.Time `json:"finished_at"`
	Results  []Result   `json:"results"`
	Saved    bool       `json:"saved"`
	Error    string     `json:"error,omitempty"`
}

// Register mounts the endpoints and the reconnect hook.
func Register(d *deps.Deps) {
	m := &module{d: d, tested: map[string]time.Time{}, retried: map[string]bool{}}
	a := d.Admin
	a.POST("/agent-address/check", auth.Perm("settings:write"), httpx.Handler(m.check))
	a.POST("/agent-address/test", auth.Perm("settings:write"), httpx.Handler(m.test))
	a.POST("/agent-address/apply", auth.Perm("settings:write"), httpx.Handler(m.apply))
	a.GET("/agent-address/status", auth.Perm("settings:read"), httpx.Handler(m.status))
	d.Hub.H.Connected = m.onConnected
	registerProxy(m)
}

// Normalize returns the base URL (scheme://host[:port]) and the host as
// agents' requests carry it (default ports dropped, lower case).
func Normalize(raw string) (base, host string, err error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", errors.New("enter an address like https://agent.example.com or http://203.0.113.5:1206")
	}
	return u.Scheme + "://" + u.Host, HostKey(u.Host, u.Scheme), nil
}

// HostKey normalises a Host header for comparison.
func HostKey(host, scheme string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, p, err := net.SplitHostPort(host); err == nil && ((p == "443" && scheme != "http") || (p == "80" && scheme != "https")) {
		return h
	}
	return host
}

// sameHost reports whether a request's Host is want (a HostKey), also when
// spelled with another case or a trailing dot.
func sameHost(reqHost, want string) bool {
	return reqHost != "" && trimDot(HostKey(reqHost, "")) == trimDot(want)
}

// trimDot drops a trailing dot from the name part of a host[:port].
func trimDot(hostport string) string {
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return net.JoinHostPort(strings.TrimRight(h, "."), p)
	}
	return strings.TrimRight(hostport, ".")
}

// hostName is the name part of a host for the address guard: lower case,
// without port, IPv6 brackets or a trailing dot.
func hostName(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	return strings.TrimRight(host, ".")
}

// --- ① check ------------------------------------------------------------------

type checkResult struct {
	URL          string   `json:"url"`
	Host         string   `json:"host"`
	IPs          []string `json:"ips"`
	ReachesPanel bool     `json:"reaches_panel"`
	Error        string   `json:"error,omitempty"`
	// PanelPort is where the panel listens on this machine (for the reverse
	// proxy templates).
	PanelPort string `json:"panel_port"`
}

func (m *module) check(c *gin.Context) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	base, host, err := Normalize(in.URL)
	if err != nil {
		return httpx.InvalidField("url", err.Error())
	}
	out := checkResult{URL: base, Host: host, IPs: []string{}, PanelPort: panelPort(m.d.Cfg.Listen)}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = host
	}
	if ips, err := net.DefaultResolver.LookupHost(ctx, strings.Trim(name, "[]")); err == nil {
		out.IPs = ips
	} else {
		out.Error = "DNS: " + err.Error()
	}
	if out.Error == "" {
		if err := m.reaches(ctx, base); err != nil {
			out.Error = err.Error()
		} else {
			out.ReachesPanel = true
		}
	}
	httpx.OK(c, out)
	return nil
}

// reaches checks that base answers as this very panel. The address is the
// administrator's own panel, usually on this machine, so private addresses
// are allowed; nothing of the response but the match is returned.
func (m *module) reaches(ctx context.Context, base string) error {
	hc := safehttp.New(safehttp.Options{Timeout: 10 * time.Second, MaxBodyBytes: 4096, AllowPrivate: true})
	body, _, code, err := hc.Get(ctx, base+"/api/agent/v1/whoami", nil)
	if err != nil {
		return fmt.Errorf("cannot reach %s: %v", base, err)
	}
	if code != http.StatusOK || !strings.Contains(string(body), m.d.Hub.InstanceID) {
		return fmt.Errorf("%s answers, but not as this panel (HTTP %d): check the reverse proxy", base, code)
	}
	return nil
}

func panelPort(listen string) string {
	if _, p, err := net.SplitHostPort(listen); err == nil {
		return p
	}
	return strings.TrimPrefix(listen, ":")
}

// --- ② one server -------------------------------------------------------------

func (m *module) test(c *gin.Context) error {
	var in struct {
		URL      string `json:"url"`
		ServerID string `json:"server_id"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	base, host, err := Normalize(in.URL)
	if err != nil {
		return httpx.InvalidField("url", err.Error())
	}
	var srv model.Server
	if err := m.d.DB.Where("id = ?", in.ServerID).Take(&srv).Error; err != nil {
		return httpx.InvalidField("server_id", "server not found")
	}
	if ok, _ := m.d.Hub.Online(srv.ID); !ok {
		return httpx.InvalidField("server_id", "this server is offline; pick an online one")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	r := m.switchOne(ctx, srv, base, host, auth.FromGin(c).ID, 90*time.Second)
	ok := r.Result == "switched" || r.Result == "already"
	if ok {
		m.mu.Lock()
		m.tested[base] = time.Now()
		m.mu.Unlock()
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "settings.agent_address_test", ResourceType: "servers", ResourceID: srv.ID,
		Summary: fmt.Sprintf("测试 Agent 通信地址 %s：%s", base, r.Result)})
	httpx.OK(c, gin.H{"ok": ok, "result": r})
	return nil
}

// switchOne asks one online agent to move to base and waits until it
// connects back through host.
func (m *module) switchOne(ctx context.Context, srv model.Server, base, host, by string, wait time.Duration) Result {
	r := Result{ServerID: srv.ID, Name: srv.Name}
	if sameHost(m.d.Hub.Host(srv.ID), host) {
		r.Result = "already"
		return r
	}
	t, err := server.CreateTask(ctx, m.d, srv.ID, agentproto.TaskPanelSwitch, map[string]any{"panel_url": base}, 60, 1, nil, by)
	if err != nil {
		r.Result, r.Message = "kept", err.Error()
		return r
	}
	// the agent checks the address first; a failure leaves it where it was
	deadline := time.Now().Add(60 * time.Second)
	for {
		var cur model.AgentTask
		if err := m.d.DB.Select("status", "error").Where("id = ?", t.ID).Take(&cur).Error; err == nil {
			if cur.Status == agentproto.TaskSucceeded {
				break
			}
			if cur.Status == agentproto.TaskFailed || cur.Status == agentproto.TaskCancelled || cur.Status == "timeout" {
				r.Result, r.Message = "kept", cur.Error
				if strings.Contains(cur.Error, "not allowed") {
					r.Message = "this agent is too old to switch addresses; upgrade it first"
				}
				return r
			}
		}
		if time.Now().After(deadline) || sleep(ctx, time.Second) != nil {
			r.Result, r.Message = "kept", "the agent did not answer"
			return r
		}
	}
	deadline = time.Now().Add(wait)
	for {
		if sameHost(m.d.Hub.Host(srv.ID), host) {
			r.Result = "switched"
			return r
		}
		if time.Now().After(deadline) || sleep(ctx, time.Second) != nil {
			r.Result, r.Message = "failed", "it did not connect back through the new address; it switches back by itself"
			return r
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// --- ③ all servers --------------------------------------------------------------

func (m *module) apply(c *gin.Context) error {
	var in struct {
		URL string `json:"url"` // "" = back to the panel address
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	site := m.d.Settings.Site()
	target := strings.TrimSpace(in.URL)
	if target == "" {
		target = site.PublicURL
		if target == "" {
			return httpx.BadRequest("set the panel's public address first")
		}
	}
	base, host, err := Normalize(target)
	if err != nil {
		return httpx.InvalidField("url", err.Error())
	}
	var servers []model.Server
	m.d.DB.Select("id", "name").Order("name").Find(&servers)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run != nil && m.run.Finished == nil {
		return httpx.Conflict("a switch is already running")
	}
	if in.URL != "" {
		online := 0
		for _, s := range servers {
			if ok, _ := m.d.Hub.Online(s.ID); ok {
				online++
			}
		}
		if at, ok := m.tested[base]; online > 0 && (!ok || time.Since(at) > testValidFor) {
			return httpx.Conflict("test the address with one server first (step 2); a test is valid for 30 minutes")
		}
	}
	run := &Run{URL: base, Started: time.Now().UTC(), Results: []Result{}}
	m.run = run
	by := auth.FromGin(c).ID
	saveURL := strings.TrimSpace(in.URL)
	if saveURL != "" {
		saveURL = base
	}
	go m.switchAll(run, servers, base, host, saveURL, by)
	c.JSON(http.StatusAccepted, gin.H{"data": run})
	return nil
}

func (m *module) switchAll(run *Run, servers []model.Server, base, host, saveURL, by string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	m.mu.Lock()
	m.retried = map[string]bool{}
	m.mu.Unlock()
	for _, s := range servers {
		var r Result
		if ok, _ := m.d.Hub.Online(s.ID); !ok {
			r = Result{ServerID: s.ID, Name: s.Name, Result: "pending"}
		} else {
			r = m.switchOne(ctx, s, base, host, by, 60*time.Second)
		}
		m.mu.Lock()
		run.Results = append(run.Results, r)
		m.mu.Unlock()
	}
	site := m.d.Settings.Site()
	site.AgentURL = saveURL
	err := m.d.Settings.SetSite(site)
	m.mu.Lock()
	now := time.Now().UTC()
	run.Finished, run.Saved = &now, err == nil
	if err != nil {
		run.Error = err.Error()
	}
	m.mu.Unlock()
	audit.Record(ctx, m.d.DB, audit.Entry{Action: "settings.agent_address", ResourceType: "settings", ResourceID: "site",
		Summary: fmt.Sprintf("Agent 通信地址改为 %s", base), Err: err})
}

func (m *module) status(c *gin.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run == nil {
		httpx.OK(c, nil)
		return nil
	}
	cp := *m.run
	cp.Results = append([]Result(nil), m.run.Results...)
	httpx.OK(c, cp)
	return nil
}

// onConnected sends the configured agent address to an agent that connects
// through another one (it was offline during the switch), once per process.
func (m *module) onConnected(serverID, host string) {
	site := m.d.Settings.Site()
	if site.AgentURL == "" {
		return
	}
	base, want, err := Normalize(site.AgentURL)
	if err != nil || sameHost(host, want) {
		return
	}
	m.mu.Lock()
	// a running switch handles the online agents itself (and the setting is
	// only saved when it ends)
	if m.retried[serverID] || (m.run != nil && m.run.Finished == nil) {
		m.mu.Unlock()
		return
	}
	m.retried[serverID] = true
	m.mu.Unlock()
	if _, err := server.CreateTask(context.Background(), m.d, serverID, agentproto.TaskPanelSwitch, map[string]any{"panel_url": base}, 60, 1, nil, ""); err != nil {
		slog.Warn("sending the agent address failed", "server_id", serverID, "err", err)
	}
}

// AgentOnly reports whether a request on host should only reach agent
// endpoints: the agent address has a host of its own (not the panel's).
func AgentOnly(site agentSite, reqHost string) bool {
	if site.AgentURL == "" {
		return false
	}
	// compared by name only: a trailing dot or another port must not
	// reach the panel through the agent address
	_, ah, err := Normalize(site.AgentURL)
	if err != nil || reqHost == "" || hostName(reqHost) != hostName(ah) {
		return false
	}
	if site.PublicURL != "" {
		if _, ph, err := Normalize(site.PublicURL); err == nil && hostName(ph) == hostName(ah) {
			return false
		}
	}
	return true
}

// agentSite is the part of the site settings AgentOnly needs.
type agentSite struct{ AgentURL, PublicURL string }

// AgentPath reports whether a path belongs to agent traffic.
func AgentPath(p string) bool {
	return strings.HasPrefix(p, "/api/agent/") || p == "/install-agent.sh"
}

// Guard returns 404 for everything but agent traffic on the agent address,
// so that address never shows (or redirects to) the panel.
func Guard(site func() (agentURL, publicURL string)) gin.HandlerFunc {
	return func(c *gin.Context) {
		au, pu := site()
		if AgentOnly(agentSite{au, pu}, c.Request.Host) && !AgentPath(c.Request.URL.Path) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Next()
	}
}
