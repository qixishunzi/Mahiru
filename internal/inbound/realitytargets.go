package inbound

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/auth"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/node"
	"mahiru/internal/server"
)

// "Steal yourself": a REALITY inbound borrows the TLS handshake of a site the
// administrator owns instead of a third party's. Candidates come from what
// the panel already knows — its own address, managed DNS records (those
// pointing at this server first), certificate domains — plus any domains the
// admin types in; the server's agent then checks each one (TLS 1.3 with
// X25519, HTTP/2, certificate, latency) because the handshake is made there.

// RealityCandidate is one possible REALITY target and how it fared.
type RealityCandidate struct {
	Domain    string   `json:"domain"`
	Source    string   `json:"source"` // panel | server | dns | certificate | custom
	OK        bool     `json:"ok"`
	TLS13     bool     `json:"tls13"`
	H2        bool     `json:"h2"`
	LatencyMS int64    `json:"latency_ms"`
	IPs       []string `json:"ips"`
	Self      bool     `json:"self"` // resolves to this very server (do not use with an inbound on the same port)
	Error     string   `json:"error,omitempty"`
}

const maxCandidates = 20

// realityCandidates lists domains the administrator owns, most relevant first.
func realityCandidates(db *gorm.DB, serverID, publicURL string, extra []string) ([]string, map[string]string) {
	var order []string
	source := map[string]string{}
	add := func(d, src string) {
		d = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))
		if d == "" || strings.HasPrefix(d, "*.") || !node.ValidHost(d) || net.ParseIP(d) != nil || !strings.Contains(d, ".") {
			return
		}
		if _, seen := source[d]; seen {
			return
		}
		source[d] = src
		order = append(order, d)
	}
	for _, d := range extra {
		add(d, "custom")
	}
	if u, err := url.Parse(publicURL); err == nil {
		add(u.Hostname(), "panel")
	}
	type rec struct {
		Name, Domain string
		ServerID     *string
	}
	var recs []rec
	db.Table("dns_records").Select("dns_records.name AS name, domains.name AS domain, dns_records.server_id AS server_id").
		Joins("JOIN domains ON domains.id = dns_records.domain_id").
		Where("dns_records.type IN ?", []string{"A", "AAAA", "CNAME"}).Scan(&recs)
	fqdn := func(r rec) string {
		if r.Name == "@" || r.Name == "" {
			return r.Domain
		}
		return r.Name + "." + r.Domain
	}
	for _, r := range recs {
		if model.Deref(r.ServerID) == serverID {
			add(fqdn(r), "server")
		}
	}
	for _, r := range recs {
		add(fqdn(r), "dns")
	}
	var certs []model.Certificate
	db.Select("domains").Where("source <> ?", "self_signed").Find(&certs)
	for _, c := range certs {
		for _, d := range c.Domains.V {
			add(d, "certificate")
		}
	}
	if len(order) > maxCandidates {
		order = order[:maxCandidates]
	}
	return order, source
}

// probeRealityTargets runs the probe on the server's agent and waits for it.
func (m *module) probeRealityTargets(ctx context.Context, serverID string, domains []string, by string) ([]map[string]any, error) {
	done, cancel := m.d.Bus.Subscribe("task.done", 16)
	defer cancel()
	targets := make([]any, len(domains))
	for i, d := range domains {
		targets[i] = d
	}
	t, err := server.CreateTask(ctx, m.d, serverID, agentproto.TaskRealityProbe, map[string]any{"targets": targets}, 60, 1, nil, by)
	if err != nil {
		return nil, err
	}
	timeout := time.After(30 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout:
			return nil, httpx.BadRequest("the server did not answer in time (is it online and its agent up to date?)")
		case ev := <-done:
			if d, _ := ev.Data.(map[string]any); d == nil || d["task_id"] != t.ID {
				continue
			}
			var fin model.AgentTask
			if err := m.d.DB.Where("id = ?", t.ID).Take(&fin).Error; err != nil {
				return nil, err
			}
			if fin.Status != model.TaskSucceeded {
				msg := fin.Error
				if strings.Contains(msg, "not allowed") {
					msg = "the agent on this server is too old for this check: upgrade it on the servers page"
				}
				return nil, httpx.BadRequest(msg)
			}
			raw, _ := json.Marshal(fin.Result.V["results"])
			var out []map[string]any
			_ = json.Unmarshal(raw, &out) // a malformed result reads as "no results"
			return out, nil
		}
	}
}

func (m *module) realityTargets(c *gin.Context) error {
	var in struct {
		ServerID string   `json:"server_id"`
		Domains  []string `json:"domains"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var srv model.Server
	if err := m.d.DB.Where("id = ?", in.ServerID).Take(&srv).Error; err != nil {
		return httpx.InvalidField("server_id", "server not found")
	}
	for _, d := range in.Domains {
		if d = strings.TrimSpace(d); d != "" && (!node.ValidHost(d) || net.ParseIP(d) != nil) {
			return httpx.InvalidField("domains", "enter domain names (no IP addresses, schemes or paths)")
		}
	}
	site := m.d.Settings.Site()
	domains, source := realityCandidates(m.d.DB, srv.ID, site.PublicURL, in.Domains)
	if len(domains) == 0 {
		httpx.OK(c, []RealityCandidate{})
		return nil
	}
	results, err := m.probeRealityTargets(c.Request.Context(), srv.ID, domains, auth.FromGin(c).ID)
	if err != nil {
		return err
	}
	own := map[string]bool{}
	for _, a := range []string{srv.PublicIPv4, srv.PublicIPv6, srv.CommAddress} {
		if a != "" {
			own[a] = true
		}
	}
	out := make([]RealityCandidate, 0, len(results))
	for _, r := range results {
		c := RealityCandidate{Domain: str(r, "domain"), OK: r["ok"] == true, TLS13: r["tls13"] == true, H2: r["h2"] == true, Error: str(r, "error")}
		c.Source = source[c.Domain]
		if v, ok := r["latency_ms"].(float64); ok {
			c.LatencyMS = int64(v)
		}
		if ips, ok := r["ips"].([]any); ok {
			for _, ip := range ips {
				if s, ok := ip.(string); ok {
					c.IPs = append(c.IPs, s)
					c.Self = c.Self || own[s]
				}
			}
		}
		out = append(out, c)
	}
	// usable first, then the fastest
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].OK != out[j].OK {
			return out[i].OK
		}
		return out[i].OK && out[i].LatencyMS < out[j].LatencyMS
	})
	httpx.OK(c, out)
	return nil
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}
