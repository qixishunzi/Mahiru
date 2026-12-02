package subscription

import (
	"strings"
	"testing"

	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
)

func builtinNodes() []format.Node {
	tr := func(name, server string) format.Node {
		return format.Node{Name: name, Spec: model.ProxySpec{Protocol: "trojan", Server: server, Port: 443, Password: "pw-example-1",
			TLS: model.SecuritySpec{Type: "tls", SNI: server}, UDP: true}}
	}
	ss := func(name, server string) format.Node {
		return format.Node{Name: name, Spec: model.ProxySpec{Protocol: "shadowsocks", Server: server, Port: 8388,
			Method: "aes-128-gcm", Password: "pw-example-2", UDP: true}}
	}
	return []format.Node{
		tr("🇭🇰 香港 01", "hk.example.net"), tr("🇯🇵 日本 01", "jp.example.net"),
		ss("🇺🇸 美国 01", "us.example.net"), ss("🇸🇬 新加坡 01", "sg.example.net"),
	}
}

// Every bundled template renders for every client of its format, with the
// nodes in it.
func TestBuiltinTemplatesRender(t *testing.T) {
	list, err := builtinTemplates()
	if err != nil || len(list) == 0 {
		t.Fatalf("manifest: %v", err)
	}
	for _, b := range list {
		body, err := builtinFS.ReadFile("builtin/" + b.File)
		if err != nil {
			t.Fatalf("%s: %v", b.Key, err)
		}
		if got := format.DetectFileFormat(body); got != b.Format {
			t.Errorf("%s: detected as %q, manifest says %q", b.Key, got, b.Format)
		}
		for _, ff := range FileFormatInfo() {
			if ff.Format != b.Format {
				continue
			}
			for _, client := range ff.Clients {
				out, err := format.GenerateFile(client, body, builtinNodes(), format.Options{})
				if err != nil {
					t.Errorf("%s for %s: %v", b.Key, client, err)
					continue
				}
				text := string(out.Body)
				hits := 0
				for _, n := range builtinNodes() {
					// YAML writes the flag emoji escaped
					_, plain, _ := strings.Cut(n.Name, " ")
					if strings.Contains(text, plain) {
						hits++
					}
				}
				if hits == 0 {
					t.Errorf("%s for %s: no node in the output", b.Key, client)
				}
				if strings.Contains(text, "your-service-provider") || strings.Contains(text, "{all}") ||
					strings.Contains(text, "include-all:") || strings.Contains(text, "__PROXY_NODES__") {
					t.Errorf("%s for %s: template syntax left in the output", b.Key, client)
				}
				if len(out.Warnings) > 0 {
					t.Logf("%s for %s: %v", b.Key, client, out.Warnings)
				}
			}
		}
	}
}
