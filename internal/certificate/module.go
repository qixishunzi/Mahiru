// Package certificate manages TLS certificates: import, self-signed, ACME
// (DNS-01 through Mahiru's DNS provider adapters, or HTTP-01 served by the
// panel), renewal, revocation and access control for private keys.
package certificate

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/challenge/http01"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/dns/provider"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/safehttp"
	"mahiru/pkg/secret"
)

type module struct {
	d       *deps.Deps
	mu      sync.Mutex
	issuing map[string]bool
	http01  sync.Map // token -> keyAuth
}

// Register mounts certificate endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d, issuing: map[string]bool{}}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Certificate]{
		Name: "certificates", Perm: "certificates", NoCreate: true,
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "domains", Type: crud.TTags, List: true, Search: true},
			{Name: "source", Type: crud.TEnum, Enum: []string{"acme", "import", "self_signed"}, List: true, Filter: true, ReadOnly: true},
			{Name: "challenge_type", Type: crud.TEnum, Enum: []string{"dns01", "http01"}},
			{Name: "dns_provider_id", Type: crud.TRef, Ref: "dns-providers"},
			{Name: "acme_email", Type: crud.TString},
			{Name: "ca_url", Type: crud.TString},
			{Name: "issuer", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "serial", Type: crud.TString, ReadOnly: true},
			{Name: "not_before", Type: crud.TTime, ReadOnly: true},
			{Name: "not_after", Type: crud.TTime, List: true, ReadOnly: true, Sort: true},
			{Name: "status", Type: crud.TString, List: true, Filter: true, ReadOnly: true},
			{Name: "auto_renew", Type: crud.TBool, List: true},
			{Name: "renew_before_days", Type: crud.TInt, Min: crud.I64(1), Max: crud.I64(60)},
			{Name: "version", Type: crud.TInt, ReadOnly: true},
			{Name: "last_error", Type: crud.TText, ReadOnly: true},
			{Name: "cert_pem", Type: crud.TText, ReadOnly: true, Hidden: true},
			{Name: "remark", Type: crud.TText},
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var out []httpx.Reference
			var ibs []model.Inbound
			if err := db.Where("CAST(security AS TEXT) LIKE ?", "%\""+id+"\"%").Limit(20).Find(&ibs).Error; err != nil {
				return nil, err
			}
			for _, ib := range ibs {
				out = append(out, httpx.Reference{Type: "inbounds", ID: ib.ID, Name: ib.Name})
			}
			var ngx []model.NginxService
			if err := db.Where("certificate_id = ?", id).Limit(20).Find(&ngx).Error; err != nil {
				return nil, err
			}
			for _, n := range ngx {
				out = append(out, httpx.Reference{Type: "nginx-services", ID: n.ID, Name: n.Name})
			}
			return out, nil
		},
		Validate: func(c *crud.Ctx, ct *model.Certificate, old *model.Certificate) error {
			if err := validateCAURL(ct.CAURL); err != nil {
				return httpx.InvalidField("ca_url", err.Error())
			}
			return nil
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, ct *model.Certificate) error {
			return tx.Where("certificate_id = ?", ct.ID).Delete(&model.CertificateBinding{}).Error
		},
	})
	a := d.Admin
	a.POST("/certificates/import", auth.Perm("certificates:write"), httpx.Handler(m.importCert))
	a.POST("/certificates/self-signed", auth.Perm("certificates:write"), httpx.Handler(m.selfSigned))
	a.POST("/certificates/acme", auth.Perm("certificates:write"), httpx.Handler(m.createACME))
	a.POST("/certificates/:id/issue", auth.Perm("certificates:write"), httpx.Handler(m.issue))
	a.POST("/certificates/:id/renew", auth.Perm("certificates:write"), httpx.Handler(m.issue))
	a.POST("/certificates/:id/revoke", auth.Perm("certificates:write"), httpx.Handler(m.revoke))
	a.POST("/certificates/:id/deploy", auth.Perm("certificates:write"), httpx.Handler(func(c *gin.Context) error {
		d.Desired.InvalidateAll()
		httpx.OK(c, gin.H{"scheduled": true})
		return nil
	}))
	a.GET("/certificates/:id/key", auth.Perm("certificates:read_key"), httpx.Handler(m.readKey))
	// a literal pattern: http01.ChallengePath only accepts real (base64url)
	// tokens and turns ":token" into ".../invalid"
	d.Root.GET(http01.PathPrefix+":token", m.serveChallenge)
	d.Background(m.renewLoop)
}

// serveChallenge answers an ACME HTTP-01 request with the key authorization
// of a pending challenge.
func (m *module) serveChallenge(c *gin.Context) {
	if v, ok := m.http01.Load(c.Param("token")); ok {
		c.String(200, v.(string))
		return
	}
	c.String(404, "")
}

// ParseBundle validates a PEM certificate chain and key and extracts metadata.
func ParseBundle(certPEM, keyPEM string) (*x509.Certificate, error) {
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, fmt.Errorf("certificate and key do not match or are invalid: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	return leaf, nil
}

func apply(ct *model.Certificate, leaf *x509.Certificate, certPEM, keyPEM string) {
	ct.CertPEM = certPEM
	ct.KeyPEM = secret.String(keyPEM)
	nb, na := leaf.NotBefore.UTC(), leaf.NotAfter.UTC()
	ct.NotBefore, ct.NotAfter = &nb, &na
	ct.Issuer = leaf.Issuer.CommonName
	if ct.Issuer == "" && len(leaf.Issuer.Organization) > 0 {
		ct.Issuer = leaf.Issuer.Organization[0]
	}
	ct.Serial = hex.EncodeToString(leaf.SerialNumber.Bytes())
	doms := append([]string{}, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		doms = append(doms, ip.String())
	}
	if len(doms) == 0 && leaf.Subject.CommonName != "" {
		doms = []string{leaf.Subject.CommonName}
	}
	ct.Domains = model.J(doms)
	ct.Status = "valid"
	if time.Now().After(na) {
		ct.Status = "expired"
	}
	ct.Version++
	ct.LastError = ""
}

func (m *module) importCert(c *gin.Context) error {
	var in struct {
		Name    string `json:"name"`
		CertPEM string `json:"cert_pem"`
		KeyPEM  string `json:"key_pem"`
		ID      string `json:"id"` // replace an existing certificate (new version)
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	leaf, err := ParseBundle(in.CertPEM, in.KeyPEM)
	if err != nil {
		return httpx.InvalidField("cert_pem", err.Error())
	}
	ct := &model.Certificate{Source: "import", AutoRenew: false, RenewBeforeDays: 30}
	if in.ID != "" {
		if err := m.d.DB.Where("id = ?", in.ID).Take(ct).Error; err != nil {
			return err
		}
		ct.Source = "import"
		ct.AutoRenew = false
	}
	if in.Name != "" {
		ct.Name = in.Name
	}
	if ct.Name == "" {
		ct.Name = leaf.Subject.CommonName
	}
	apply(ct, leaf, strings.TrimSpace(in.CertPEM)+"\n", strings.TrimSpace(in.KeyPEM)+"\n")
	err = m.d.DB.Save(ct).Error
	if err == nil {
		err = m.d.DB.Model(ct).Update("auto_renew", ct.AutoRenew).Error // auto_renew defaults to true in the schema
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "certificates.import", ResourceType: "certificates", ResourceID: ct.ID, Summary: ct.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.InvalidateAll()
	httpx.Created(c, ct)
	return nil
}

// selfSigned creates an ECDSA certificate (useful for internal links).
func (m *module) selfSigned(c *gin.Context) error {
	var in struct {
		Name    string   `json:"name"`
		Domains []string `json:"domains"`
		Days    int      `json:"days"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if len(in.Domains) == 0 {
		return httpx.InvalidField("domains", "at least one domain or IP")
	}
	ct, err := NewSelfSigned(in.Name, in.Domains, in.Days)
	if err != nil {
		return err
	}
	err = SaveSelfSigned(m.d.DB, ct)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "certificates.self_signed", ResourceType: "certificates", ResourceID: ct.ID, Summary: ct.Name, Err: err})
	if err != nil {
		return err
	}
	httpx.Created(c, ct)
	return nil
}

// NewSelfSigned returns an unsaved self-signed ECDSA certificate for domains
// (host names or IP addresses), valid for days (825 when out of 1..3650).
func NewSelfSigned(name string, domains []string, days int) (*model.Certificate, error) {
	if len(domains) == 0 {
		return nil, fmt.Errorf("at least one domain or IP")
	}
	if days <= 0 || days > 3650 {
		days = 825
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: domains[0], Organization: []string{"Mahiru self-signed"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 0, days), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, d := range domains {
		if ip := net.ParseIP(d); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, d)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	leaf, _ := x509.ParseCertificate(der)
	ct := &model.Certificate{Name: name, Source: "self_signed", RenewBeforeDays: 30}
	if ct.Name == "" {
		ct.Name = domains[0] + "（自签名）"
	}
	apply(ct, leaf, certPEM, keyPEM)
	return ct, nil
}

// SaveSelfSigned stores a certificate from NewSelfSigned (never auto-renewed).
func SaveSelfSigned(db *gorm.DB, ct *model.Certificate) error {
	if err := db.Create(ct).Error; err != nil {
		return err
	}
	ct.AutoRenew = false
	return db.Model(ct).Update("auto_renew", false).Error
}

// PinSHA256 is the hex SHA-256 of the first certificate in certPEM (the
// fingerprint clients pin for self-signed certificates); "" if unparsable.
func PinSHA256(certPEM string) string {
	b, _ := pem.Decode([]byte(certPEM))
	if b == nil || b.Type != "CERTIFICATE" {
		return ""
	}
	sum := sha256.Sum256(b.Bytes)
	return hex.EncodeToString(sum[:])
}

func (m *module) createACME(c *gin.Context) error {
	var in struct {
		Name          string   `json:"name"`
		Domains       []string `json:"domains"`
		ChallengeType string   `json:"challenge_type"`
		DNSProviderID string   `json:"dns_provider_id"`
		Email         string   `json:"acme_email"`
		CAURL         string   `json:"ca_url"`
		AgreeTOS      bool     `json:"agree_tos"`
		AutoRenew     *bool    `json:"auto_renew"`
		RenewBefore   int      `json:"renew_before_days"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if !in.AgreeTOS {
		return httpx.InvalidField("agree_tos", "you must accept the certificate authority's terms of service")
	}
	if len(in.Domains) == 0 {
		return httpx.InvalidField("domains", "at least one domain")
	}
	for _, d := range in.Domains {
		if strings.HasPrefix(d, "*.") && in.ChallengeType != "dns01" {
			return httpx.InvalidField("challenge_type", "wildcard certificates require DNS-01")
		}
	}
	if in.ChallengeType == "dns01" && in.DNSProviderID == "" {
		return httpx.InvalidField("dns_provider_id", "DNS-01 needs a DNS provider")
	}
	// optional: Let's Encrypt registers accounts without a contact
	in.Email = strings.TrimSpace(in.Email)
	if in.Email != "" && !strings.Contains(in.Email, "@") {
		return httpx.InvalidField("acme_email", "not an email address")
	}
	if in.ChallengeType != "dns01" && in.ChallengeType != "http01" {
		return httpx.InvalidField("challenge_type", "dns01 or http01")
	}
	if in.RenewBefore == 0 {
		in.RenewBefore = 30
	}
	if in.RenewBefore < 1 || in.RenewBefore > 60 {
		return httpx.InvalidField("renew_before_days", "1 to 60")
	}
	in.CAURL = strings.TrimSpace(in.CAURL)
	if err := validateCAURL(in.CAURL); err != nil {
		return httpx.InvalidField("ca_url", err.Error())
	}
	ct := &model.Certificate{Name: in.Name, Domains: model.J(in.Domains), Source: "acme", ChallengeType: in.ChallengeType, ACMEEmail: in.Email,
		CAURL: in.CAURL, Status: "pending", AutoRenew: in.AutoRenew == nil || *in.AutoRenew, RenewBeforeDays: in.RenewBefore}
	if in.DNSProviderID != "" {
		ct.DNSProviderID = &in.DNSProviderID
	}
	if ct.Name == "" {
		ct.Name = in.Domains[0]
	}
	if err := m.d.DB.Create(ct).Error; err != nil {
		return err
	}
	if !ct.AutoRenew { // auto_renew defaults to true in the schema: a false is not inserted
		if err := m.d.DB.Model(ct).Update("auto_renew", false).Error; err != nil {
			return err
		}
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "certificates.acme_create", ResourceType: "certificates", ResourceID: ct.ID, Summary: ct.Name})
	go m.obtain(ct.ID)
	httpx.Created(c, ct)
	return nil
}

func (m *module) issue(c *gin.Context) error {
	var ct model.Certificate
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&ct).Error; err != nil {
		return err
	}
	if ct.Source != "acme" {
		return httpx.BadRequest("only ACME certificates can be issued or renewed automatically; import a new version instead")
	}
	m.mu.Lock()
	busy := m.issuing[ct.ID]
	m.mu.Unlock()
	if busy {
		return httpx.Conflict("issuance already running")
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "certificates.issue", ResourceType: "certificates", ResourceID: ct.ID, Summary: ct.Name})
	go m.obtain(ct.ID)
	httpx.OK(c, gin.H{"status": "issuing"})
	return nil
}

// acmeUser implements registration.User.
type acmeUser struct {
	Email string                 `json:"email"`
	Key   string                 `json:"key"`
	Reg   *registration.Resource `json:"registration"`
	key   crypto.PrivateKey
}

func (u *acmeUser) GetEmail() string                        { return u.Email }
func (u *acmeUser) GetRegistration() *registration.Resource { return u.Reg }
func (u *acmeUser) GetPrivateKey() crypto.PrivateKey        { return u.key }

// validateCAURL accepts "" (Let's Encrypt) or an https:// ACME directory URL
// that does not name a private address. The ACME client's dialer refuses
// private addresses as well (names resolving to them, DNS rebinding).
func validateCAURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "" {
		return errors.New("must be an https:// ACME directory URL")
	}
	if u.User != nil {
		return errors.New("must not contain credentials")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errors.New("must not point to a private address")
	}
	if ip, err := netip.ParseAddr(host); err == nil && !safehttp.IsPublic(ip) {
		return errors.New("must not point to a private address")
	}
	return nil
}

// acmeHTTPClient is the HTTP client for the ACME CA: public addresses only.
func acmeHTTPClient() *http.Client {
	return safehttp.NewHTTPClient(safehttp.Options{Timeout: 2 * time.Minute})
}

func (m *module) account(email, caURL string) (*acmeUser, *lego.Client, error) {
	if err := validateCAURL(caURL); err != nil {
		return nil, nil, fmt.Errorf("ca_url %w", err)
	}
	accounts := map[string]*acmeUser{}
	_ = m.d.Settings.Get("acme_accounts", &accounts)
	key := email + "|" + caURL
	u := accounts[key]
	if u == nil {
		pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		kb, _ := x509.MarshalECPrivateKey(pk)
		u = &acmeUser{Email: email, Key: string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})), key: pk}
	} else {
		blk, _ := pem.Decode([]byte(u.Key))
		if blk == nil {
			return nil, nil, errors.New("stored ACME account key is corrupt")
		}
		pk, err := x509.ParseECPrivateKey(blk.Bytes)
		if err != nil {
			return nil, nil, err
		}
		u.key = pk
	}
	cfg := lego.NewConfig(u)
	if caURL != "" {
		cfg.CADirURL = caURL
	}
	cfg.HTTPClient = acmeHTTPClient()
	cfg.Certificate.KeyType = certcrypto.EC256
	client, err := lego.NewClient(cfg)
	if err != nil {
		return nil, nil, err
	}
	if u.Reg == nil {
		reg, err := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return nil, nil, fmt.Errorf("ACME registration: %w", err)
		}
		u.Reg = reg
		accounts[key] = u
		if err := m.d.Settings.Set("acme_accounts", accounts); err != nil {
			return nil, nil, err
		}
	}
	return u, client, nil
}

// dnsChallenge solves DNS-01 through Mahiru's provider adapters.
type dnsChallenge struct {
	p       provider.Provider
	records sync.Map // fqdn+value -> record
	allowed []string
}

func (d *dnsChallenge) allowedZone(z string) bool {
	if len(d.allowed) == 0 {
		return true
	}
	for _, a := range d.allowed {
		if strings.EqualFold(strings.TrimSuffix(a, "."), z) {
			return true
		}
	}
	return false
}

func (d *dnsChallenge) Present(domain, token, keyAuth string) error {
	info := dns01.GetChallengeInfo(domain, keyAuth)
	fqdn := strings.TrimSuffix(info.EffectiveFQDN, ".")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	z, err := d.p.FindZone(ctx, fqdn)
	if err != nil {
		return err
	}
	if !d.allowedZone(z.Name) {
		return fmt.Errorf("zone %s is not in the provider's allowed zone list", z.Name)
	}
	rec, err := d.p.CreateRecord(ctx, z, provider.Record{Name: fqdn, Type: "TXT", Content: info.Value, TTL: 60})
	if err != nil {
		return err
	}
	d.records.Store(fqdn+"|"+info.Value, struct {
		z provider.Zone
		r provider.Record
	}{z, rec})
	return nil
}

func (d *dnsChallenge) CleanUp(domain, token, keyAuth string) error {
	info := dns01.GetChallengeInfo(domain, keyAuth)
	k := strings.TrimSuffix(info.EffectiveFQDN, ".") + "|" + info.Value
	v, ok := d.records.LoadAndDelete(k)
	if !ok {
		return nil
	}
	e := v.(struct {
		z provider.Zone
		r provider.Record
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return d.p.DeleteRecord(ctx, e.z, e.r.ID)
}

func (d *dnsChallenge) Timeout() (time.Duration, time.Duration) {
	return 5 * time.Minute, 10 * time.Second
}

// http01Provider stores tokens for the panel's challenge handler.
type http01Provider struct{ m *module }

func (h http01Provider) Present(domain, token, keyAuth string) error {
	h.m.http01.Store(token, keyAuth)
	return nil
}
func (h http01Provider) CleanUp(domain, token, keyAuth string) error {
	h.m.http01.Delete(token)
	return nil
}

func (m *module) fail(id string, err error) {
	slog.Error("certificate issuance failed", "certificate", id, "err", err)
	m.d.DB.Model(&model.Certificate{}).Where("id = ?", id).Updates(map[string]any{"status": "failed", "last_error": truncate(err.Error(), 1000)})
	m.d.Bus.Publish("alert.certificate_failed", map[string]any{"certificate_id": id, "error": err.Error()})
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// obtain runs an ACME order.
func (m *module) obtain(id string) {
	m.mu.Lock()
	if m.issuing[id] {
		m.mu.Unlock()
		return
	}
	m.issuing[id] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.issuing, id)
		m.mu.Unlock()
	}()
	var ct model.Certificate
	if err := m.d.DB.Where("id = ?", id).Take(&ct).Error; err != nil {
		return
	}
	_, client, err := m.account(ct.ACMEEmail, ct.CAURL)
	if err != nil {
		m.fail(id, err)
		return
	}
	switch ct.ChallengeType {
	case "dns01":
		var dp model.DNSProvider
		if err := m.d.DB.Where("id = ?", model.Deref(ct.DNSProviderID)).Take(&dp).Error; err != nil {
			m.fail(id, errors.New("DNS provider not found"))
			return
		}
		p, err := provider.New(dp.Kind, dp.Credentials.V, provider.Options{})
		if err != nil {
			m.fail(id, err)
			return
		}
		if err := client.Challenge.SetDNS01Provider(&dnsChallenge{p: p, allowed: dp.AllowedZones.V}); err != nil {
			m.fail(id, err)
			return
		}
	default:
		if err := client.Challenge.SetHTTP01Provider(http01Provider{m: m}); err != nil {
			m.fail(id, err)
			return
		}
	}
	res, err := client.Certificate.Obtain(certificate.ObtainRequest{Domains: ct.Domains.V, Bundle: true})
	if err != nil {
		m.fail(id, err)
		return
	}
	leaf, err := ParseBundle(string(res.Certificate), string(res.PrivateKey))
	if err != nil {
		m.fail(id, err)
		return
	}
	apply(&ct, leaf, string(res.Certificate), string(res.PrivateKey))
	if err := m.d.DB.Save(&ct).Error; err != nil {
		m.fail(id, err)
		return
	}
	slog.Info("certificate issued", "certificate", ct.Name, "not_after", ct.NotAfter)
	m.d.Desired.InvalidateAll() // agents receive the new version and cores reload
	m.d.Bus.Publish("certificate.renewed", map[string]any{"certificate_id": ct.ID})
}

func (m *module) revoke(c *gin.Context) error {
	var ct model.Certificate
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&ct).Error; err != nil {
		return err
	}
	if ct.Source != "acme" || ct.CertPEM == "" {
		return httpx.BadRequest("only issued ACME certificates can be revoked at the CA")
	}
	_, client, err := m.account(ct.ACMEEmail, ct.CAURL)
	if err == nil {
		err = client.Certificate.Revoke([]byte(ct.CertPEM))
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "certificates.revoke", ResourceType: "certificates", ResourceID: ct.ID, Summary: ct.Name, Err: err})
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	m.d.DB.Model(&ct).Updates(map[string]any{"status": "revoked", "auto_renew": false})
	httpx.NoContent(c)
	return nil
}

func (m *module) readKey(c *gin.Context) error {
	var ct model.Certificate
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&ct).Error; err != nil {
		return err
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "certificates.read_key", ResourceType: "certificates", ResourceID: ct.ID, Summary: ct.Name})
	httpx.OK(c, gin.H{"key_pem": ct.KeyPEM.Plain(), "cert_pem": ct.CertPEM})
	return nil
}

// renewLoop renews ACME certificates before expiry and flags expiring ones.
func (m *module) renewLoop(ctx context.Context) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		var certs []model.Certificate
		m.d.DB.Where("not_after IS NOT NULL").Find(&certs)
		now := time.Now().UTC()
		for _, ct := range certs {
			before := time.Duration(ct.RenewBeforeDays) * 24 * time.Hour
			if before <= 0 {
				before = 30 * 24 * time.Hour
			}
			if ct.NotAfter.Sub(now) < before {
				if ct.Source == "acme" && ct.AutoRenew && ct.Status != "revoked" {
					go m.obtain(ct.ID)
				} else if ct.Status == "valid" {
					m.d.DB.Model(&model.Certificate{}).Where("id = ?", ct.ID).Update("status", "expiring")
					m.d.Bus.Publish("alert.certificate_expiring", map[string]any{"certificate_id": ct.ID, "name": ct.Name, "not_after": ct.NotAfter})
				}
			}
			if now.After(*ct.NotAfter) && ct.Status != "expired" {
				m.d.DB.Model(&model.Certificate{}).Where("id = ?", ct.ID).Update("status", "expired")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
