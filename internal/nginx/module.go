// Package nginx manages Mahiru-owned nginx sites and streams. Configuration
// files are rendered on the panel, delivered in the desired state and written
// by the agent only as "mahiru-*.conf" files; foreign configuration is never
// touched.
package nginx

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/portalloc"
	"mahiru/internal/server"
)

var kinds = []string{"static", "http_proxy", "ws_proxy", "grpc_proxy", "stream_tcp", "stream_udp"}

// Every value written into a managed file is checked against these patterns
// (when saving and again when rendering): the agent writes the file and
// reloads nginx as root, so a value carrying `;`, `{`, `}`, `#`, quotes,
// whitespace or a line break could add arbitrary directives (access_log into
// /root/.ssh, include, load_module …). Go's `$` matches only at the end of
// the text, so a trailing newline cannot slip through.
var (
	// server_name: a host name, "*.example.com", ".example.com" or "_"
	reHost = regexp.MustCompile(`^(\*\.|\.)?[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,62}))*$`)
	// upstream host name (IP addresses are checked with net.ParseIP)
	reUpstreamHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9_-]{0,62})(\.[A-Za-z0-9]([A-Za-z0-9_-]{0,62}))*\.?$`)
	rePath         = regexp.MustCompile(`^/[A-Za-z0-9._~/\-]*$`)
	reRoot         = regexp.MustCompile(`^/var/www/[A-Za-z0-9._/-]+$`)
	reID           = regexp.MustCompile(`^[A-Za-z0-9_]{1,40}$`)
)

func validHost(h string) bool {
	return len(h) <= 253 && reHost.MatchString(h)
}

// splitUpstream checks a "host:port" upstream (IPv6 in brackets) and returns
// it in canonical form.
func splitUpstream(u string) (string, error) {
	host, port, err := net.SplitHostPort(u)
	if err != nil {
		return "", err
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 || strconv.Itoa(p) != port {
		return "", errors.New("invalid port")
	}
	if net.ParseIP(host) == nil && (len(host) > 253 || !reUpstreamHost.MatchString(host)) {
		return "", errors.New("invalid host")
	}
	return net.JoinHostPort(host, port), nil
}

func validRoot(r string) bool {
	return len(r) <= 255 && reRoot.MatchString(r) && !strings.Contains(r, "..")
}

func validACL(c string) bool {
	if _, _, err := net.ParseCIDR(c); err == nil {
		return true
	}
	return net.ParseIP(c) != nil
}

// commentSafe drops control characters (line breaks above all) from text put
// into a "#" comment, so it cannot end the comment.
func commentSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\uFEFF' {
			return -1
		}
		return r
	}, s)
}

// checkRenderable re-checks every value that ends up in the file. It runs on
// save (through validate) and before every render, so rows stored before the
// stricter checks never reach a node unchecked.
func checkRenderable(n *model.NginxService) error {
	if !reID.MatchString(n.ID) {
		return httpx.InvalidField("id", "invalid id")
	}
	known := false
	for _, k := range kinds {
		if n.Kind == k {
			known = true
		}
	}
	if !known {
		return httpx.InvalidField("kind", "unknown kind")
	}
	if n.ListenPort < 1 || n.ListenPort > 65535 {
		return httpx.InvalidField("listen_port", "must be 1-65535")
	}
	for _, h := range n.ServerNames.V {
		if !validHost(h) {
			return httpx.InvalidField("server_names", "invalid host "+strconv.Quote(h))
		}
	}
	if n.Path != "" && !rePath.MatchString(n.Path) {
		return httpx.InvalidField("path", "invalid path")
	}
	if n.Root != "" && !validRoot(n.Root) {
		return httpx.InvalidField("root", "static roots must live under /var/www/ (letters, digits, . _ - / only)")
	}
	if n.Kind == "static" && n.Root == "" {
		return httpx.InvalidField("root", "is required")
	}
	if n.Kind != "static" {
		for _, u := range n.Upstreams.V {
			if _, err := splitUpstream(u); err != nil {
				return httpx.InvalidField("upstreams", "upstreams must be host:port, got "+strconv.Quote(u))
			}
		}
	}
	if n.TLS && !reID.MatchString(model.Deref(n.CertificateID)) {
		return httpx.InvalidField("certificate_id", "invalid certificate")
	}
	for _, c := range append(append([]string{}, n.ACL.V.Allow...), n.ACL.V.Deny...) {
		if !validACL(c) {
			return httpx.InvalidField("acl", "invalid CIDR "+strconv.Quote(c))
		}
	}
	return nil
}

// Register mounts nginx endpoints and installs the renderer into the desired builder.
func Register(d *deps.Deps) {
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.NginxService]{
		Name: "nginx-services", Perm: "nginx",
		Fields: []crud.Field{
			{Name: "server_id", Type: crud.TRef, Ref: "servers", Required: true, List: true, Filter: true, Immutable: true},
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "kind", Type: crud.TEnum, Enum: kinds, Required: true, List: true, Filter: true},
			{Name: "server_names", Type: crud.TTags, List: true},
			{Name: "listen_port", Type: crud.TInt, Min: crud.I64(1), Max: crud.I64(65535), List: true},
			{Name: "tls", Type: crud.TBool, List: true},
			{Name: "certificate_id", Type: crud.TRef, Ref: "certificates"},
			{Name: "upstreams", Type: crud.TTags},
			{Name: "path", Type: crud.TString},
			{Name: "root", Type: crud.TString},
			{Name: "acl", Type: crud.TJSON},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "version", Type: crud.TInt, ReadOnly: true},
			{Name: "status", Type: crud.TString, ReadOnly: true, List: true},
			{Name: "error", Type: crud.TText, ReadOnly: true},
		},
		Defaults: func(c *crud.Ctx, n *model.NginxService) { n.Enabled = true },
		Validate: func(c *crud.Ctx, n *model.NginxService, old *model.NginxService) error {
			if err := validate(c.DB, n, old); err != nil {
				return err
			}
			n.Version++
			return nil
		},
	})
	d.Admin.POST("/nginx-services/:id/apply", auth.Perm("nginx:write"), httpx.Handler(func(c *gin.Context) error {
		var n model.NginxService
		if err := d.DB.Where("id = ?", c.Param("id")).Take(&n).Error; err != nil {
			return err
		}
		d.Desired.Invalidate(n.ServerID)
		httpx.OK(c, gin.H{"scheduled": true})
		return nil
	}))
	d.Admin.POST("/servers/:id/nginx/install", auth.Perm("servers:exec_task"), httpx.Handler(func(c *gin.Context) error {
		t, err := server.CreateTask(c.Request.Context(), d, c.Param("id"), agentproto.TaskNginxInstall, nil, 900, 1, nil, auth.FromGin(c).ID)
		if err != nil {
			return err
		}
		httpx.Created(c, t)
		return nil
	}))
	d.Admin.GET("/nginx-services/:id/preview", auth.Perm("nginx:read"), httpx.Handler(func(c *gin.Context) error {
		var n model.NginxService
		if err := d.DB.Where("id = ?", c.Param("id")).Take(&n).Error; err != nil {
			return err
		}
		f, err := Render(&n)
		if err != nil {
			return httpx.BadRequest(err.Error())
		}
		httpx.OK(c, f)
		return nil
	}))
	d.Desired.NginxRender = RenderServer
}

func validate(db *gorm.DB, n *model.NginxService, old *model.NginxService) error {
	if n.Name != commentSafe(n.Name) {
		return httpx.InvalidField("name", "must not contain control characters or line breaks")
	}
	for _, h := range n.ServerNames.V {
		if !validHost(h) {
			return httpx.InvalidField("server_names", "invalid host "+strconv.Quote(h))
		}
	}
	if n.Path != "" && !rePath.MatchString(n.Path) {
		return httpx.InvalidField("path", "invalid path")
	}
	if n.Root != "" && !validRoot(n.Root) {
		return httpx.InvalidField("root", "static roots must live under /var/www/ (letters, digits, . _ - / only)")
	}
	switch n.Kind {
	case "static":
		if n.Root == "" {
			return httpx.InvalidField("root", "is required")
		}
	default:
		if len(n.Upstreams.V) == 0 {
			return httpx.InvalidField("upstreams", "at least one upstream host:port")
		}
		for _, u := range n.Upstreams.V {
			if _, err := splitUpstream(u); err != nil {
				return httpx.InvalidField("upstreams", "upstreams must be host:port, got "+strconv.Quote(u))
			}
		}
	}
	if n.TLS && model.Deref(n.CertificateID) == "" {
		return httpx.InvalidField("certificate_id", "TLS needs a certificate")
	}
	if strings.HasPrefix(n.Kind, "stream_") && n.TLS && n.Kind == "stream_udp" {
		return httpx.InvalidField("tls", "UDP streams cannot terminate TLS")
	}
	if n.ListenPort == 0 {
		if strings.HasPrefix(n.Kind, "stream_") {
			return httpx.InvalidField("listen_port", "is required for streams")
		}
		n.ListenPort = 80
		if n.TLS {
			n.ListenPort = 443
		}
	}
	if strings.HasPrefix(n.Kind, "stream_") {
		u, err := portalloc.Load(db, n.ServerID, "", "")
		if err != nil {
			return err
		}
		netw := "tcp"
		if n.Kind == "stream_udp" {
			netw = "udp"
		}
		if cf := u.Conflicts(netw, n.ListenPort, 1); len(cf) > 0 {
			return httpx.InvalidField("listen_port", "conflicts with "+portalloc.Describe(cf))
		}
	}
	for _, c := range append(append([]string{}, n.ACL.V.Allow...), n.ACL.V.Deny...) {
		if !validACL(c) {
			return httpx.InvalidField("acl", "invalid CIDR "+strconv.Quote(c))
		}
	}
	chk := *n
	if chk.ID == "" {
		chk.ID = "ngx_new" // the id is assigned on insert
	}
	return checkRenderable(&chk)
}

func acl(a model.ForwardACL, indent string) string {
	var b strings.Builder
	for _, x := range a.Deny {
		fmt.Fprintf(&b, "%sdeny %s;\n", indent, x)
	}
	for _, x := range a.Allow {
		fmt.Fprintf(&b, "%sallow %s;\n", indent, x)
	}
	if len(a.Allow) > 0 {
		fmt.Fprintf(&b, "%sdeny all;\n", indent)
	}
	return b.String()
}

// Render renders one managed file. It refuses services whose values could
// change the file's structure (see checkRenderable).
func Render(n *model.NginxService) (*agentproto.ManagedFile, error) {
	if err := checkRenderable(n); err != nil {
		return nil, err
	}
	ups := make([]string, 0, len(n.Upstreams.V))
	for _, u := range n.Upstreams.V {
		c, err := splitUpstream(u)
		if err != nil {
			return nil, err
		}
		ups = append(ups, c)
	}
	name := fmt.Sprintf("mahiru-%s.conf", strings.ToLower(strings.TrimPrefix(n.ID, "ngx_")))
	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by Mahiru (%s) — changes are overwritten\n", commentSafe(n.Name))
	upName := "mahiru_" + strings.ToLower(strings.TrimPrefix(n.ID, "ngx_"))
	if strings.HasPrefix(n.Kind, "stream_") {
		fmt.Fprintf(&b, "upstream %s {\n", upName)
		for _, u := range ups {
			fmt.Fprintf(&b, "    server %s;\n", u)
		}
		b.WriteString("}\nserver {\n")
		udp := ""
		if n.Kind == "stream_udp" {
			udp = " udp"
		}
		fmt.Fprintf(&b, "    listen %d%s;\n    listen [::]:%d%s;\n", n.ListenPort, udp, n.ListenPort, udp)
		if n.TLS {
			cid := model.Deref(n.CertificateID)
			fmt.Fprintf(&b, "    ssl_certificate %s/%s/fullchain.pem;\n    ssl_certificate_key %s/%s/privkey.pem;\n", agentproto.PlaceholderCertDir, cid, agentproto.PlaceholderCertDir, cid)
			b.WriteString("    ssl_protocols TLSv1.2 TLSv1.3;\n")
		}
		b.WriteString(acl(n.ACL.V, "    "))
		fmt.Fprintf(&b, "    proxy_pass %s;\n}\n", upName)
		return &agentproto.ManagedFile{Name: name, Kind: "stream", Content: b.String()}, nil
	}
	if n.Kind != "static" {
		fmt.Fprintf(&b, "upstream %s {\n", upName)
		for _, u := range ups {
			fmt.Fprintf(&b, "    server %s;\n", u)
		}
		b.WriteString("    keepalive 16;\n}\n")
	}
	b.WriteString("server {\n")
	ssl := ""
	if n.TLS {
		ssl = " ssl"
	}
	fmt.Fprintf(&b, "    listen %d%s;\n    listen [::]:%d%s;\n", n.ListenPort, ssl, n.ListenPort, ssl)
	if n.TLS && n.Kind == "grpc_proxy" {
		b.WriteString("    http2 on;\n")
	}
	names := n.ServerNames.V
	if len(names) == 0 {
		names = []string{"_"}
	}
	fmt.Fprintf(&b, "    server_name %s;\n", strings.Join(names, " "))
	if n.TLS {
		cid := model.Deref(n.CertificateID)
		fmt.Fprintf(&b, "    ssl_certificate %s/%s/fullchain.pem;\n    ssl_certificate_key %s/%s/privkey.pem;\n", agentproto.PlaceholderCertDir, cid, agentproto.PlaceholderCertDir, cid)
		b.WriteString("    ssl_protocols TLSv1.2 TLSv1.3;\n    ssl_prefer_server_ciphers off;\n")
	}
	b.WriteString(acl(n.ACL.V, "    "))
	loc := n.Path
	if loc == "" {
		loc = "/"
	}
	fmt.Fprintf(&b, "    location %s {\n", loc)
	switch n.Kind {
	case "static":
		fmt.Fprintf(&b, "        root %s;\n        try_files $uri $uri/ =404;\n", n.Root)
	case "http_proxy":
		fmt.Fprintf(&b, "        proxy_pass http://%s;\n        proxy_set_header Host $host;\n        proxy_set_header X-Real-IP $remote_addr;\n        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n        proxy_set_header X-Forwarded-Proto $scheme;\n", upName)
	case "ws_proxy":
		fmt.Fprintf(&b, "        proxy_pass http://%s;\n        proxy_http_version 1.1;\n        proxy_set_header Upgrade $http_upgrade;\n        proxy_set_header Connection \"upgrade\";\n        proxy_set_header Host $host;\n        proxy_read_timeout 600s;\n", upName)
	case "grpc_proxy":
		fmt.Fprintf(&b, "        grpc_pass grpc://%s;\n        grpc_set_header Host $host;\n        grpc_read_timeout 600s;\n", upName)
	}
	b.WriteString("    }\n}\n")
	return &agentproto.ManagedFile{Name: name, Kind: "http", Content: b.String()}, nil
}

// RenderServer renders all enabled services of a server for the desired state.
func RenderServer(db *gorm.DB, serverID string) (*agentproto.NginxConfig, []string, error) {
	var svcs []model.NginxService
	if err := db.Where("server_id = ? AND enabled = ?", serverID, true).Find(&svcs).Error; err != nil {
		return nil, nil, err
	}
	if len(svcs) == 0 {
		return nil, nil, nil
	}
	sort.Slice(svcs, func(i, j int) bool { return svcs[i].ID < svcs[j].ID })
	cfg := &agentproto.NginxConfig{}
	var certs []string
	for i := range svcs {
		f, err := Render(&svcs[i])
		if err != nil {
			// an unsafe or broken service is left out instead of blocking
			// the server's whole desired state
			slog.Warn("nginx service not rendered", "id", svcs[i].ID, "err", err)
			continue
		}
		cfg.Files = append(cfg.Files, *f)
		if cid := model.Deref(svcs[i].CertificateID); cid != "" && svcs[i].TLS {
			certs = append(certs, cid)
		}
	}
	return cfg, certs, nil
}
