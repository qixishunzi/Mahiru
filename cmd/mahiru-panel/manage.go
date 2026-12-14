package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/model"
	"mahiru/internal/panel"
	"mahiru/internal/settings"
	"mahiru/internal/tlspin"
)

// Commands used by the management script (scripts/mahiru.sh): they work on
// the database directly, so they also work while the service is stopped.

// randomPassword returns a password that meets the password policy: 18
// characters from an unambiguous alphabet with at least one upper-case
// letter, one lower-case letter and one digit.
func randomPassword() string {
	const upper, lower, digits = "ABCDEFGHJKLMNPQRSTUVWXYZ", "abcdefghijkmnpqrstuvwxyz", "23456789"
	pick := func(set string) byte {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		return set[n.Int64()]
	}
	b := []byte{pick(upper), pick(lower), pick(digits)}
	for len(b) < 18 {
		b = append(b, pick(upper+lower+digits))
	}
	for i := len(b) - 1; i > 0; i-- {
		j, _ := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		b[i], b[j.Int64()] = b[j.Int64()], b[i]
	}
	return string(b)
}

// newPassword is a random password (printed by the caller) or the one typed,
// piped or given in MAHIRU_ADMIN_PASSWORD, checked against the policy.
func newPassword(random bool) (string, error) {
	if random {
		return randomPassword(), nil
	}
	pw, err := readPassword("Password: ")
	if err != nil {
		return "", err
	}
	return pw, auth.ValidatePasswordPolicy(pw)
}

func checkPublicURL(v string) error {
	if v == "" {
		return nil
	}
	if p, err := url.Parse(v); err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
		return fmt.Errorf("--public-url must be an http(s) URL")
	}
	return nil
}

// initCmd performs the first-run setup without the web wizard: the first super
// administrator and the site settings. It refuses an initialised panel.
func initCmd(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	username := fs.String("username", "admin", "administrator username")
	random := fs.Bool("random", false, "generate the password and print it")
	publicURL := fs.String("public-url", "", "panel address users and agents reach, e.g. https://panel.example.com")
	siteName := fs.String("site-name", "", "site name")
	locale := fs.String("locale", "zh-CN", "default language")
	cfg, err := loadConfig(fs, args)
	if err != nil {
		return err
	}
	u := strings.TrimSpace(*username)
	if len(u) < 3 || len(u) > 64 {
		return fmt.Errorf("--username must be 3-64 characters")
	}
	if err := checkPublicURL(*publicURL); err != nil {
		return err
	}
	db, err := panel.OpenStorage(cfg)
	if err != nil {
		return err
	}
	pw, err := newPassword(*random)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&model.Admin{}).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("the panel is already initialised (use admin reset-password)")
		}
		var role model.Role
		if err := tx.Where("name = ?", "super_admin").Take(&role).Error; err != nil {
			return err
		}
		return tx.Create(&model.Admin{Username: u, PasswordHash: hash, RoleID: role.ID, Status: model.StatusActive}).Error
	})
	if err != nil {
		return err
	}
	st := settings.New(db)
	site := st.Site()
	if *siteName != "" {
		site.Name = *siteName
	}
	site.PublicURL = strings.TrimSuffix(*publicURL, "/")
	site.DefaultLocale = *locale
	site.Initialized = true
	if err := st.SetSite(site); err != nil {
		return err
	}
	fmt.Println("username:", u)
	if *random {
		fmt.Println("password:", pw)
	}
	return nil
}

// siteCmd shows the site settings or changes the public URL / name.
func siteCmd(args []string) error {
	fs := flag.NewFlagSet("site", flag.ExitOnError)
	publicURL := fs.String("public-url", "", "new panel address")
	name := fs.String("name", "", "new site name")
	insecure := fs.String("insecure-agents", "", "on: let agents connect over plain HTTP (test setups only); off")
	cfg, err := loadConfig(fs, args)
	if err != nil {
		return err
	}
	if err := checkPublicURL(*publicURL); err != nil {
		return err
	}
	db, err := panel.OpenStorage(cfg)
	if err != nil {
		return err
	}
	st := settings.New(db)
	site := st.Site()
	if *insecure != "" && *insecure != "on" && *insecure != "off" {
		return fmt.Errorf("--insecure-agents is on or off")
	}
	if *publicURL != "" || *name != "" || *insecure != "" {
		if *insecure != "" {
			site.AllowInsecureAgent = *insecure == "on"
		}
		if *publicURL != "" {
			site.PublicURL = strings.TrimSuffix(*publicURL, "/")
		}
		if *name != "" {
			site.Name = *name
		}
		if err := st.SetSite(site); err != nil {
			return err
		}
	}
	var admins int64
	db.Model(&model.Admin{}).Count(&admins)
	fmt.Printf("name=%s\npublic_url=%s\ninitialized=%v\nadmins=%d\ninsecure_agents=%v\n", site.Name, site.PublicURL, admins > 0, admins, site.AllowInsecureAgent)
	return nil
}

// setupBaseURL resolves the base URL for `mahiru-panel setup-token`:
// site setting PublicURL -> config PublicURL (panel.yaml / MAHIRU_PUBLIC_URL)
// -> constructed http(s)://<host>:<port> when Listen has a concrete host/port
// -> placeholder <面板地址> when the host is wildcard/unknown.
func setupBaseURL(sitePublicURL string, cfg config.Panel) string {
	if u := strings.TrimSpace(sitePublicURL); u != "" {
		return strings.TrimSuffix(u, "/")
	}
	if u := strings.TrimSpace(cfg.PublicURL); u != "" {
		return strings.TrimSuffix(u, "/")
	}
	listen := strings.TrimSpace(cfg.Listen)
	if listen == "" {
		return ""
	}
	scheme := "http"
	if strings.TrimSpace(cfg.TLS.CertFile) != "" {
		scheme = "https"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || port == "0" {
		return ""
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	isDefaultPort := (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
	switch host {
	case "", "0.0.0.0", "::", "*":
		if isDefaultPort {
			return scheme + "://<面板地址>"
		}
		return scheme + "://<面板地址>:" + port
	default:
		if isDefaultPort {
			if strings.Contains(host, ":") {
				return scheme + "://[" + host + "]"
			}
			return scheme + "://" + host
		}
		return scheme + "://" + net.JoinHostPort(host, port)
	}
}

// setupTokenCmd prints the setup link of a panel that has no administrator
// yet (the token is created if missing).
func setupTokenCmd(args []string) error {
	fs := flag.NewFlagSet("setup-token", flag.ExitOnError)
	cfg, err := loadConfig(fs, args)
	if err != nil {
		return err
	}
	db, err := panel.OpenStorage(cfg)
	if err != nil {
		return err
	}
	var admins int64
	if err := db.Model(&model.Admin{}).Count(&admins).Error; err != nil {
		return err
	}
	if admins > 0 {
		return fmt.Errorf("the panel is already set up")
	}
	tok, err := panel.EnsureSetupToken(cfg.DataDir, false)
	if err != nil {
		return err
	}
	base := setupBaseURL(settings.New(db).Site().PublicURL, cfg)
	fmt.Println(panel.SetupLink(base, tok))
	return nil
}

// adminList prints the administrators.
func adminList(db *gorm.DB) error {
	var admins []model.Admin
	if err := db.Order("created_at").Find(&admins).Error; err != nil {
		return err
	}
	roles := map[string]string{}
	var rs []model.Role
	db.Find(&rs)
	for _, r := range rs {
		roles[r.ID] = r.Name
	}
	fmt.Printf("%-24s %-14s %-9s %s\n", "USERNAME", "ROLE", "STATUS", "2FA")
	for _, a := range admins {
		tfa := "off"
		if a.TOTPEnabled {
			tfa = "on"
		}
		fmt.Printf("%-24s %-14s %-9s %s\n", a.Username, roles[a.RoleID], a.Status, tfa)
	}
	return nil
}

// tlsCmd manages the panel's own certificate for installs without a domain:
// "self-signed" writes one (default <data_dir>/tls) and prints its pin, "pin"
// prints the pin of the configured certificate when it is self-signed.
func tlsCmd(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: mahiru-panel tls self-signed --host IP_OR_NAME[,...] | tls pin")
	}
	sub := args[0]
	fs := flag.NewFlagSet("tls "+sub, flag.ExitOnError)
	hosts := fs.String("host", "", "comma separated IP addresses / names the certificate is for")
	certFile := fs.String("cert", "", "certificate path (default <data_dir>/tls/cert.pem)")
	keyFile := fs.String("key", "", "key path (default <data_dir>/tls/key.pem)")
	cfg, err := loadConfig(fs, args[1:])
	if err != nil {
		return err
	}
	switch sub {
	case "self-signed":
		var hs []string
		for _, h := range strings.Split(*hosts, ",") {
			if h = strings.TrimSpace(h); h != "" {
				hs = append(hs, h)
			}
		}
		dir := filepath.Join(cfg.DataDir, "tls")
		if *certFile == "" {
			*certFile = filepath.Join(dir, "cert.pem")
		}
		if *keyFile == "" {
			*keyFile = filepath.Join(dir, "key.pem")
		}
		if err := os.MkdirAll(filepath.Dir(*certFile), 0o700); err != nil {
			return err
		}
		pin, err := tlspin.Generate(*certFile, *keyFile, hs, 10)
		if err != nil {
			return err
		}
		fmt.Printf("cert=%s\nkey=%s\npin=%s\n", *certFile, *keyFile, pin)
	case "pin":
		if cfg.TLS.CertFile == "" {
			return fmt.Errorf("the panel serves no TLS certificate (tls.cert_file is empty)")
		}
		pin, err := tlspin.SelfSignedPin(cfg.TLS.CertFile)
		if err != nil {
			return err
		}
		if pin == "" {
			return fmt.Errorf("%s is issued by a CA: agents verify it without a pin", cfg.TLS.CertFile)
		}
		fmt.Println(pin)
	default:
		return fmt.Errorf("unknown tls subcommand %q", sub)
	}
	return nil
}
