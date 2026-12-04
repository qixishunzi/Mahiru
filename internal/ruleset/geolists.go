package ruleset

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/geodata"
	"mahiru/internal/geomatch"
)

// Geo rule lists: GET /rules/geosite-<code>.<ext> and /rules/geoip-<code>.<ext>
// serve a list of the panel's geosite.dat / geoip.dat (the databases agents
// get) for clients that cannot read geo codes (subscription format.expandGeo):
//
//	.list  Surge / Loon   DOMAIN-SUFFIX,example.com
//	.yaml  Stash          payload: [DOMAIN-SUFFIX,example.com]
//	.qx    Quantumult X   host-suffix, example.com, proxy
//	.json  sing-box       source rule set
type geoLists struct {
	store   *geodata.Store
	matcher *geomatch.Matcher
	mu      sync.Mutex
	cache   map[string]geoBody
}

type geoBody struct {
	at        time.Time // database time
	plain, gz []byte
	ctype     string
}

const maxGeoBodies = 48

func newGeoLists(store *geodata.Store, dir string) *geoLists {
	return &geoLists{store: store, matcher: geomatch.New(dir), cache: map[string]geoBody{}}
}

// parseGeoName splits "geosite-openai.list" into kind, code and ext.
func parseGeoName(name string) (kind, code, ext string, ok bool) {
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return "", "", "", false
	}
	base, ext := strings.ToLower(name[:dot]), strings.ToLower(name[dot+1:])
	switch ext {
	case "list", "yaml", "qx", "json":
	default:
		return "", "", "", false
	}
	kind, code, ok = strings.Cut(base, "-")
	if !ok || (kind != "geosite" && kind != "geoip") || code == "" || len(code) > 64 || strings.ContainsAny(code, "/\\ ") {
		return "", "", "", false
	}
	return kind, code, ext, true
}

func (l *geoLists) serve(c *gin.Context, kind, code, ext string) {
	file := kind + ".dat"
	f, err := l.store.Get(c.Request.Context(), file, 20*time.Second)
	if err != nil {
		c.String(http.StatusServiceUnavailable, "%s is not on the panel yet, try again later", file)
		return
	}
	key := kind + "-" + code + "." + ext
	l.mu.Lock()
	b, hit := l.cache[key]
	l.mu.Unlock()
	if !hit || !b.at.Equal(f.ModTime) {
		b, err = l.render(kind, code, ext)
		if errors.Is(err, geomatch.ErrNoCode) {
			c.Status(http.StatusNotFound)
			return
		}
		if err != nil {
			c.String(http.StatusServiceUnavailable, "%v", err)
			return
		}
		b.at = f.ModTime
		l.mu.Lock()
		if len(l.cache) >= maxGeoBodies {
			for k := range l.cache {
				delete(l.cache, k)
				break
			}
		}
		l.cache[key] = b
		l.mu.Unlock()
	}
	etag := fmt.Sprintf(`"%x-%d"`, b.at.Unix(), len(b.plain))
	c.Header("ETag", etag)
	c.Header("Cache-Control", "public, max-age=21600")
	c.Header("Vary", "Accept-Encoding")
	if c.GetHeader("If-None-Match") == etag {
		c.Status(http.StatusNotModified)
		return
	}
	if strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") && b.gz != nil {
		c.Header("Content-Encoding", "gzip")
		c.Data(http.StatusOK, b.ctype, b.gz)
		return
	}
	c.Data(http.StatusOK, b.ctype, b.plain)
}

func (l *geoLists) render(kind, code, ext string) (geoBody, error) {
	var buf bytes.Buffer
	ctype := "text/plain; charset=utf-8"
	if kind == "geosite" {
		sites, err := l.matcher.SiteList(code)
		if err != nil {
			return geoBody{}, err
		}
		if ext == "json" {
			rule := map[string][]string{}
			key := map[string]string{"full": "domain", "suffix": "domain_suffix", "keyword": "domain_keyword", "regex": "domain_regex"}
			for _, e := range sites {
				rule[key[e.Type]] = append(rule[key[e.Type]], e.Value)
			}
			ctype = "application/json"
			if err := json.NewEncoder(&buf).Encode(map[string]any{"version": 2, "rules": []any{rule}}); err != nil {
				return geoBody{}, err
			}
		} else {
			if ext == "yaml" {
				buf.WriteString("payload:\n")
			}
			for _, e := range sites {
				var line string
				switch e.Type {
				case "full":
					line = siteLine(ext, "DOMAIN", "host", e.Value)
				case "suffix":
					line = siteLine(ext, "DOMAIN-SUFFIX", "host-suffix", e.Value)
				case "keyword":
					line = siteLine(ext, "DOMAIN-KEYWORD", "host-keyword", e.Value)
				default:
					continue // regular expressions: not in these clients' lists
				}
				buf.WriteString(line + "\n")
			}
		}
	} else {
		ips, err := l.matcher.IPList(code)
		if err != nil {
			return geoBody{}, err
		}
		if ext == "json" {
			cidrs := make([]string, len(ips))
			for i, p := range ips {
				cidrs[i] = p.String()
			}
			ctype = "application/json"
			if err := json.NewEncoder(&buf).Encode(map[string]any{"version": 2, "rules": []any{map[string]any{"ip_cidr": cidrs}}}); err != nil {
				return geoBody{}, err
			}
		} else {
			if ext == "yaml" {
				buf.WriteString("payload:\n")
			}
			for _, p := range ips {
				typ, qx := "IP-CIDR", "ip-cidr"
				if p.Addr().Is6() {
					typ, qx = "IP-CIDR6", "ip6-cidr"
				}
				buf.WriteString(siteLine(ext, typ, qx, p.String()) + ipSuffix(ext) + "\n")
			}
		}
	}
	b := geoBody{plain: buf.Bytes(), ctype: ctype}
	if len(b.plain) > 4096 {
		var z bytes.Buffer
		w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
		if _, err := w.Write(b.plain); err == nil && w.Close() == nil {
			b.gz = z.Bytes()
		}
	}
	return b, nil
}

func siteLine(ext, typ, qx, v string) string {
	switch ext {
	case "yaml":
		return "  - " + typ + "," + v
	case "qx":
		return qx + ", " + v + ", proxy"
	}
	return typ + "," + v
}

// ipSuffix keeps clients from resolving names for list IP lines (the rule
// that uses the list decides that).
func ipSuffix(ext string) string {
	if ext == "list" || ext == "yaml" {
		return ",no-resolve"
	}
	return ""
}

func geoDir(dataDir string) string { return filepath.Join(dataDir, "geodata") }
