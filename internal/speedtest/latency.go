package speedtest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"

	"mahiru/internal/access"
	"mahiru/internal/model"
	"mahiru/internal/server"
	"mahiru/internal/settings"
	"mahiru/pkg/safehttp"
)

// 延迟检测: a node's latency is measured on the node's own server, to a target
// set in the site settings (ICMP, TCP or HTTP); without a target, to the
// panel. The through-the-node latency is still part of every speed test.

// Latency check types (settings.Site.LatencyType; "" = tcp).
const (
	LatencyTCP  = "tcp"
	LatencyICMP = "icmp"
	LatencyHTTP = "http"
)

// LatencyTypes are the accepted check types.
var LatencyTypes = []string{"", LatencyTCP, LatencyICMP, LatencyHTTP}

var reHost = regexp.MustCompile(`^[A-Za-z0-9.:\[\]][A-Za-z0-9.:\[\]-]{0,252}$`)

// ValidLatency checks a latency setting.
func ValidLatency(typ, target string) error {
	target = strings.TrimSpace(target)
	switch typ {
	case "", LatencyTCP:
		if target == "" {
			return nil
		}
		h, p, err := net.SplitHostPort(target)
		if err != nil || !reHost.MatchString(h) {
			return errors.New("host:port, e.g. 1.1.1.1:443")
		}
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return errors.New("port 1-65535")
		}
	case LatencyICMP:
		if target != "" && (!reHost.MatchString(target) || strings.ContainsAny(target, ":[]") && net.ParseIP(target) == nil) {
			return errors.New("a host name or IP address")
		}
	case LatencyHTTP:
		if target == "" {
			return nil
		}
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("an http(s) URL")
		}
	default:
		return errors.New("tcp, icmp or http")
	}
	return nil
}

// latencyCheck is the agent task (kind, target) of the configured check; the
// default target is the panel's address.
func latencyCheck(site settings.Site, panelHost, panelPort string) (kind, target string, err error) {
	typ, target := site.LatencyType, strings.TrimSpace(site.LatencyTarget)
	base := strings.TrimSuffix(firstNon(site.PublicURL, site.AgentURL), "/")
	var pu *url.URL
	if base != "" {
		pu, _ = url.Parse(base)
	}
	if target == "" && panelHost == "" && (pu == nil || pu.Host == "") {
		return "", "", errors.New("set the panel address or a latency target in the site settings")
	}
	switch typ {
	case "", LatencyTCP:
		if target == "" && panelHost != "" {
			target = net.JoinHostPort(panelHost, panelPort)
		}
		if target == "" {
			port := pu.Port()
			if port == "" {
				port = "443"
				if pu.Scheme == "http" {
					port = "80"
				}
			}
			target = net.JoinHostPort(pu.Hostname(), port)
		}
		return "tcp_ping", target, nil
	case LatencyICMP:
		if target == "" {
			target = firstNon(panelHost, pu.Hostname())
		}
		return "icmp", target, nil
	case LatencyHTTP:
		if target == "" {
			target = base + "/readyz"
		}
		return "http", target, nil
	}
	return "", "", fmt.Errorf("unknown latency check %q", typ)
}

// nodeServer is the server a node runs on ("" for nodes without one, such
// as external nodes).
func (m *module) nodeServer(nodeID string) string {
	var n model.Node
	if m.d.DB.Where("id = ?", nodeID).Take(&n).Error != nil || n.Type == model.NodeExternal {
		return ""
	}
	if sid := model.Deref(n.ServerID); sid != "" {
		return sid
	}
	snap, err := access.Load(m.d.DB, time.Now().UTC())
	if err != nil {
		return ""
	}
	var ib model.Inbound
	if m.d.DB.Select("id", "server_id").Where("id = ?", snap.ResolveInbound(&n)).Take(&ib).Error != nil {
		return ""
	}
	return ib.ServerID
}

// latencyOnServer queues the configured latency check of a node on its
// server; ok=false when the node has none (the caller falls back to the
// through-the-node test).
func (m *module) latencyOnServer(ctx context.Context, t *model.SpeedtestTask, tg model.SpeedTarget) (bool, error) {
	sid := m.nodeServer(tg.ID)
	if sid == "" {
		return false, nil
	}
	site := m.d.Settings.Site()
	ph, pp := m.panelTarget(site)
	kind, target, err := latencyCheck(site, ph, pp)
	if err != nil {
		return true, err
	}
	p := map[string]any{"kind": kind, "target": target, "count": 4, "mode": "latency",
		"speedtest_task_id": t.ID, "target_kind": "node", "target_id": tg.ID, "measure": kind}
	_, err = server.CreateTask(ctx, m.d, sid, agentproto.TaskSpeedtest, p, 60, 1, nil, t.CreatedBy)
	return true, err
}

// panelIP is the panel server's own public IPv4 (as Cloudflare's trace sees
// it), the default latency target: the panel's address may be a CDN, whose
// nearest edge would be measured instead.
var panelIP struct {
	sync.Mutex
	ip string
}

func (m *module) detectPanelIP(ctx context.Context) {
	tick := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	for {
		hc := safehttp.New(safehttp.Options{Timeout: 10 * time.Second, MaxBodyBytes: 4096})
		if body, _, code, err := hc.Get(ctx, "https://1.1.1.1/cdn-cgi/trace", nil); err == nil && code == 200 {
			for _, l := range strings.Split(string(body), "\n") {
				if ip, ok := strings.CutPrefix(l, "ip="); ok && net.ParseIP(strings.TrimSpace(ip)) != nil {
					panelIP.Lock()
					panelIP.ip = strings.TrimSpace(ip)
					panelIP.Unlock()
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// panelTarget is the panel server's own address for latency checks: its
// public IP and the port it listens on (the address's port when it listens
// on loopback behind a reverse proxy); "" when unknown.
func (m *module) panelTarget(site settings.Site) (host, port string) {
	panelIP.Lock()
	host = panelIP.ip
	panelIP.Unlock()
	if host == "" {
		return "", ""
	}
	lh, lp, err := net.SplitHostPort(m.d.Cfg.Listen)
	if err == nil && lp != "" && (lh == "" || lh == "0.0.0.0" || lh == "::") {
		return host, lp
	}
	if pu, err := url.Parse(firstNon(site.PublicURL, site.AgentURL)); err == nil {
		if p := pu.Port(); p != "" {
			return host, p
		}
		if pu.Scheme == "http" {
			return host, "80"
		}
	}
	return host, "443"
}
