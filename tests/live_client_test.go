package tests

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agent/xrayrt"
	"mahiru/internal/core"
	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
)

// TestLiveShareLinks checks real deployments from the client side: each share
// link in MAHIRU_LIVE_URIS (whitespace separated) is turned into a client
// config with the panel's own compiler, run in the embedded Xray, and used to
// fetch MAHIRU_LIVE_URL (default: Cloudflare's trace, which shows the exit
// IP). Skipped unless MAHIRU_LIVE_URIS is set; it never runs in CI.
func TestLiveShareLinks(t *testing.T) {
	uris := strings.Fields(os.Getenv("MAHIRU_LIVE_URIS"))
	if len(uris) == 0 {
		t.Skip("set MAHIRU_LIVE_URIS to share links of a real deployment")
	}
	target := os.Getenv("MAHIRU_LIVE_URL")
	if target == "" {
		target = "https://www.cloudflare.com/cdn-cgi/trace"
	}
	for _, uri := range uris {
		n, err := format.ParseURI(uri)
		if err != nil {
			t.Errorf("parse %.40s…: %v", uri, err)
			continue
		}
		t.Run(n.Name, func(t *testing.T) {
			spec := n.Spec
			a, _ := core.Get("xray")
			out, err := a.Compile(&core.CompileInput{FinalTag: "proxy",
				Outbounds: []core.OutboundInput{{Tag: "proxy", Kind: model.OutboundProxy, Proxy: &spec}}})
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
			var cfg map[string]any
			if err := json.Unmarshal(out.Config, &cfg); err != nil {
				t.Fatal(err)
			}
			ln, _ := net.Listen("tcp", "127.0.0.1:0")
			port := ln.Addr().(*net.TCPAddr).Port
			ln.Close()
			cfg["inbounds"] = []any{map[string]any{"tag": "http", "listen": "127.0.0.1", "port": port, "protocol": "http"}}
			raw, _ := json.Marshal(cfg)
			rt := xrayrt.New()
			defer rt.Stop()
			if _, err := rt.Apply(raw, false); err != nil {
				t.Fatalf("client core: %v", err)
			}
			pu, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(port))
			c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}, Timeout: 60 * time.Second}
			start := time.Now()
			resp, err := c.Get(target)
			if err != nil {
				t.Fatalf("%s %s:%d: %v", spec.Protocol, spec.Server, spec.Port, err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			el := time.Since(start)
			exit := ""
			for _, l := range strings.Split(string(body), "\n") {
				if strings.HasPrefix(l, "ip=") || strings.HasPrefix(l, "loc=") {
					exit += l + " "
				}
			}
			t.Logf("%s via %s:%d → HTTP %d, %d bytes in %v (%.1f Mbit/s) %s", spec.Protocol, spec.Server, spec.Port, resp.StatusCode,
				len(body), el.Round(time.Millisecond), float64(len(body))*8/el.Seconds()/1e6, exit)
			if resp.StatusCode != 200 {
				t.Fatalf("HTTP %d", resp.StatusCode)
			}
		})
	}
}
