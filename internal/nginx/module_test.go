package nginx

import (
	"strings"
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/model"
)

func svc(kind string) model.NginxService {
	n := model.NginxService{Base: model.Base{ID: "ngx_01ABC"}, Name: "站点 site", Kind: kind, ListenPort: 443, TLS: true,
		CertificateID: model.Ptr("crt_01XYZ"), ServerNames: model.J([]string{"example.com", "*.example.org", "_"}),
		Upstreams: model.J([]string{"127.0.0.1:8080", "[::1]:8081", "backend.internal:9000"}), Path: "/api",
		ACL: model.J(model.ForwardACL{Allow: []string{"10.0.0.0/8", "2001:db8::1"}, Deny: []string{"10.1.2.3"}})}
	if kind == "static" {
		n.Upstreams = model.J([]string(nil))
		n.Root = "/var/www/site-1/public_html"
	}
	if kind == "stream_udp" {
		n.TLS = false
		n.ListenPort = 5353
	}
	return n
}

// Normal services render exactly as before the stricter checks.
func TestRenderUnchanged(t *testing.T) {
	cd := agentproto.PlaceholderCertDir
	n := svc("http_proxy")
	f, err := Render(&n)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Managed by Mahiru (站点 site) — changes are overwritten\n" +
		"upstream mahiru_01abc {\n    server 127.0.0.1:8080;\n    server [::1]:8081;\n    server backend.internal:9000;\n    keepalive 16;\n}\n" +
		"server {\n    listen 443 ssl;\n    listen [::]:443 ssl;\n    server_name example.com *.example.org _;\n" +
		"    ssl_certificate " + cd + "/crt_01XYZ/fullchain.pem;\n    ssl_certificate_key " + cd + "/crt_01XYZ/privkey.pem;\n" +
		"    ssl_protocols TLSv1.2 TLSv1.3;\n    ssl_prefer_server_ciphers off;\n" +
		"    deny 10.1.2.3;\n    allow 10.0.0.0/8;\n    allow 2001:db8::1;\n    deny all;\n" +
		"    location /api {\n        proxy_pass http://mahiru_01abc;\n        proxy_set_header Host $host;\n" +
		"        proxy_set_header X-Real-IP $remote_addr;\n        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n" +
		"        proxy_set_header X-Forwarded-Proto $scheme;\n    }\n}\n"
	if f.Name != "mahiru-01abc.conf" || f.Kind != "http" || f.Content != want {
		t.Fatalf("http_proxy rendered\n%s\nwant\n%s", f.Content, want)
	}

	n = svc("static")
	f, err = Render(&n)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.Content, "        root /var/www/site-1/public_html;\n        try_files $uri $uri/ =404;\n") {
		t.Fatalf("static rendered\n%s", f.Content)
	}

	n = svc("stream_udp")
	f, err = Render(&n)
	if err != nil {
		t.Fatal(err)
	}
	wantStream := "# Managed by Mahiru (站点 site) — changes are overwritten\n" +
		"upstream mahiru_01abc {\n    server 127.0.0.1:8080;\n    server [::1]:8081;\n    server backend.internal:9000;\n}\n" +
		"server {\n    listen 5353 udp;\n    listen [::]:5353 udp;\n" +
		"    deny 10.1.2.3;\n    allow 10.0.0.0/8;\n    allow 2001:db8::1;\n    deny all;\n    proxy_pass mahiru_01abc;\n}\n"
	if f.Kind != "stream" || f.Content != wantStream {
		t.Fatalf("stream rendered\n%s\nwant\n%s", f.Content, wantStream)
	}

	for _, kind := range []string{"http_proxy", "ws_proxy", "grpc_proxy", "static"} {
		n := svc(kind)
		if err := validate(nil, &n, nil); err != nil {
			t.Errorf("%s: a normal service is refused: %v", kind, err)
		}
	}
}

// Values that would add directives to the file are refused both when saving
// and when rendering (rows stored before the checks).
func TestInjectionRefused(t *testing.T) {
	const evil = "access_log /root/.ssh/authorized_keys"
	cases := map[string]func(n *model.NginxService){
		"root newline":       func(n *model.NginxService) { n.Kind, n.Root = "static", "/var/www/x;\n"+evil+";" },
		"root semicolon":     func(n *model.NginxService) { n.Kind, n.Root = "static", "/var/www/x; "+evil },
		"root space":         func(n *model.NginxService) { n.Kind, n.Root = "static", "/var/www/a b" },
		"root brace":         func(n *model.NginxService) { n.Kind, n.Root = "static", "/var/www/x}" },
		"root dotdot":        func(n *model.NginxService) { n.Kind, n.Root = "static", "/var/www/../../root" },
		"root outside":       func(n *model.NginxService) { n.Kind, n.Root = "static", "/etc/nginx" },
		"root trailing nl":   func(n *model.NginxService) { n.Kind, n.Root = "static", "/var/www/x\n" },
		"upstream semicolon": func(n *model.NginxService) { n.Upstreams = model.J([]string{"1.2.3.4:80;\n" + evil}) },
		"upstream brace host": func(n *model.NginxService) {
			n.Upstreams = model.J([]string{"a}" + evil + ";server{b:80"})
		},
		"upstream newline host": func(n *model.NginxService) { n.Upstreams = model.J([]string{"a\n" + evil + ";#:80"}) },
		"upstream space":        func(n *model.NginxService) { n.Upstreams = model.J([]string{"1.2.3.4:80 backup"}) },
		"upstream port":         func(n *model.NginxService) { n.Upstreams = model.J([]string{"1.2.3.4:80;"}) },
		"upstream port 0":       func(n *model.NginxService) { n.Upstreams = model.J([]string{"1.2.3.4:0"}) },
		"upstream port big":     func(n *model.NginxService) { n.Upstreams = model.J([]string{"1.2.3.4:70000"}) },
		"upstream hash":         func(n *model.NginxService) { n.Upstreams = model.J([]string{"a#b:80"}) },
		"upstream quote":        func(n *model.NginxService) { n.Upstreams = model.J([]string{`"a":80`}) },
		"server_name newline":   func(n *model.NginxService) { n.ServerNames = model.J([]string{"a.com\n" + evil}) },
		"server_name semi":      func(n *model.NginxService) { n.ServerNames = model.J([]string{"a.com;" + evil}) },
		"server_name trailing":  func(n *model.NginxService) { n.ServerNames = model.J([]string{"a.com\n"}) },
		"server_name space":     func(n *model.NginxService) { n.ServerNames = model.J([]string{"a.com b.com"}) },
		"path":                  func(n *model.NginxService) { n.Path = "/x {\n" + evil + ";\n" },
		"path newline":          func(n *model.NginxService) { n.Path = "/x\n" },
		"acl":                   func(n *model.NginxService) { n.ACL = model.J(model.ForwardACL{Allow: []string{"1.2.3.4;\n" + evil}}) },
		"certificate path":      func(n *model.NginxService) { n.CertificateID = model.Ptr("../../../root") },
		"certificate newline":   func(n *model.NginxService) { n.CertificateID = model.Ptr("crt_1/x;\n" + evil) },
	}
	for name, mut := range cases {
		n := svc("http_proxy")
		mut(&n)
		if err := validate(nil, &n, nil); err == nil {
			t.Errorf("%s: saved", name)
		}
		if f, err := Render(&n); err == nil {
			t.Errorf("%s: rendered\n%s", name, f.Content)
		}
	}
}

// The name only goes into a comment: line breaks are refused on save and
// stripped when rendering, so it can never start a directive.
func TestNameCannotLeaveComment(t *testing.T) {
	for _, name := range []string{"x\naccess_log /root/.ssh/authorized_keys;", "x\raccess_log /tmp/a;", "x include /etc/passwd;"} {
		n := svc("http_proxy")
		n.Name = name
		if err := validate(nil, &n, nil); err == nil {
			t.Errorf("name %q saved", name)
		}
		f, err := Render(&n)
		if err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(f.Content, "\n")
		if !strings.HasPrefix(first, "# Managed by Mahiru (x") || strings.Count(f.Content, "\n") != strings.Count(mustRender(t, "http_proxy"), "\n") {
			t.Errorf("name %q escaped the comment:\n%s", name, f.Content)
		}
		for _, l := range strings.Split(f.Content, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "access_log") || strings.HasPrefix(strings.TrimSpace(l), "include") {
				t.Errorf("name %q injected %q", name, l)
			}
		}
	}
}

func mustRender(t *testing.T, kind string) string {
	t.Helper()
	n := svc(kind)
	f, err := Render(&n)
	if err != nil {
		t.Fatal(err)
	}
	return f.Content
}
