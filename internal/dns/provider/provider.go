// Package provider implements adapters for DNS hosting provider APIs
// (Cloudflare, Alibaba Cloud DNS, Tencent Cloud DNSPod and Huawei Cloud DNS)
// behind one Provider interface.
//
// Conventions at the interface boundary:
//   - Names (zone names, record names, CNAME targets) are fully qualified,
//     lower-case and carry no trailing dot. Each adapter converts to the
//     provider's native form (a relative RR with "@" for the apex on Alibaba
//     Cloud and DNSPod, a trailing-dot FQDN on Huawei Cloud).
//   - Only A, AAAA, CNAME and TXT records are managed. ListRecords leaves out
//     records of every other type.
//   - TTL 0 means "provider default" (Cloudflare: 1 = automatic; Alibaba Cloud
//     and DNSPod: 600; Huawei Cloud: 300).
//   - Proxied is only meaningful on Cloudflare; other providers ignore it and
//     always return Proxied=false.
//
// Errors returned by a provider API are *APIError values carrying the
// provider's own error code and message. Credentials are never included in
// error strings.
package provider

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mahiru/pkg/safehttp"
)

// Zone is a DNS zone hosted at a provider.
type Zone struct {
	ID   string
	Name string // FQDN without trailing dot
}

// Record is a single DNS record value.
type Record struct {
	ID      string
	Name    string // FQDN without trailing dot
	Type    string // A, AAAA, CNAME or TXT
	Content string
	TTL     int
	Proxied bool // Cloudflare only
}

// Options tunes a provider instance. The zero value is ready for production.
type Options struct {
	// HTTPClient overrides the default client (pkg/safehttp, 15s timeout).
	HTTPClient *http.Client
	// BaseURL overrides the provider API endpoint (tests).
	BaseURL string
	// Now overrides the clock used for request signing (tests).
	Now func() time.Time
}

// Provider is a DNS hosting API adapter.
type Provider interface {
	Kind() string
	// Verify checks that the credentials are accepted and can read zones.
	Verify(ctx context.Context) error
	ListZones(ctx context.Context) ([]Zone, error)
	// FindZone returns the zone whose name is the longest suffix of fqdn.
	FindZone(ctx context.Context, fqdn string) (Zone, error)
	// ListRecords lists records of z; name (FQDN) and typ are optional exact filters.
	ListRecords(ctx context.Context, z Zone, name, typ string) ([]Record, error)
	CreateRecord(ctx context.Context, z Zone, r Record) (Record, error)
	// UpdateRecord replaces the record identified by r.ID.
	UpdateRecord(ctx context.Context, z Zone, r Record) (Record, error)
	DeleteRecord(ctx context.Context, z Zone, id string) error
}

// CredentialField describes one credential a provider kind needs.
type CredentialField struct {
	Name     string
	Label    string
	Secret   bool
	Required bool
}

// Provider kinds.
const (
	KindCloudflare  = "cloudflare"
	KindAliyun      = "aliyun"
	KindDNSPod      = "dnspod"
	KindHuaweiCloud = "huaweicloud"
)

// Sentinel errors.
var (
	ErrUnknownKind        = errors.New("dns provider: unknown kind")
	ErrMissingCredential  = errors.New("dns provider: missing credential")
	ErrInvalidCredential  = errors.New("dns provider: invalid credential")
	ErrInvalidRecord      = errors.New("dns provider: invalid record")
	ErrZoneNotFound       = errors.New("dns provider: no zone matches name")
	ErrRecordNotFound     = errors.New("dns provider: record not found")
	ErrUnexpectedResponse = errors.New("dns provider: unexpected response")
)

// APIError is an error reported by the provider API.
type APIError struct {
	Provider   string
	HTTPStatus int    // 0 when the API reports errors inside a 200 response
	Code       string // provider error code, may be empty
	Message    string
}

func (e *APIError) Error() string {
	var b strings.Builder
	b.WriteString(e.Provider)
	b.WriteString(": API error")
	if e.Code != "" {
		b.WriteString(" ")
		b.WriteString(e.Code)
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	if e.HTTPStatus != 0 {
		fmt.Fprintf(&b, " (HTTP %d)", e.HTTPStatus)
	}
	return b.String()
}

type kindSpec struct {
	fields []CredentialField
	build  func(creds map[string]string, opt Options) (Provider, error)
}

var kindOrder = []string{KindCloudflare, KindAliyun, KindDNSPod, KindHuaweiCloud}

var registry = map[string]kindSpec{
	KindCloudflare: {
		fields: []CredentialField{
			{Name: "api_token", Label: "API Token (Zone:Read, DNS:Edit)", Secret: true, Required: true},
		},
		build: newCloudflare,
	},
	KindAliyun: {
		fields: []CredentialField{
			{Name: "access_key_id", Label: "AccessKey ID", Required: true},
			{Name: "access_key_secret", Label: "AccessKey Secret", Secret: true, Required: true},
		},
		build: newAliyun,
	},
	KindDNSPod: {
		fields: []CredentialField{
			{Name: "secret_id", Label: "SecretId", Required: true},
			{Name: "secret_key", Label: "SecretKey", Secret: true, Required: true},
		},
		build: newDNSPod,
	},
	KindHuaweiCloud: {
		fields: []CredentialField{
			{Name: "access_key", Label: "Access Key (AK)", Required: true},
			{Name: "secret_key", Label: "Secret Key (SK)", Secret: true, Required: true},
			{Name: "region", Label: "Region (optional; empty uses the global endpoint dns.myhuaweicloud.com)"},
		},
		build: newHuaweiCloud,
	},
}

// Kinds returns the supported provider kinds in a stable order.
func Kinds() []string { return append([]string(nil), kindOrder...) }

// CredentialFields returns the credentials a kind needs, or nil for an unknown kind.
func CredentialFields(kind string) []CredentialField {
	spec, ok := registry[kind]
	if !ok {
		return nil
	}
	return append([]CredentialField(nil), spec.fields...)
}

// New builds a provider. Credentials are trimmed; unknown keys are ignored.
func New(kind string, creds map[string]string, opt Options) (Provider, error) {
	spec, ok := registry[kind]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	clean := make(map[string]string, len(spec.fields))
	for _, f := range spec.fields {
		v := strings.TrimSpace(creds[f.Name])
		if v == "" && f.Required {
			return nil, fmt.Errorf("%w: %s requires %s", ErrMissingCredential, kind, f.Name)
		}
		if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, fmt.Errorf("%w: %s contains control characters", ErrInvalidCredential, f.Name)
		}
		clean[f.Name] = v
	}
	if opt.BaseURL != "" {
		u, err := url.Parse(opt.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("dns provider: invalid BaseURL")
		}
	}
	return spec.build(clean, opt)
}

// ---------------------------------------------------------------------------
// shared HTTP plumbing

const (
	maxResponseBytes = 4 << 20
	defaultTimeout   = 15 * time.Second
	maxPages         = 1000
)

// nonceFunc generates request nonces (Alibaba Cloud SignatureNonce). Tests
// replace it to get deterministic signatures.
var nonceFunc = func() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

type base struct {
	kind    string
	hc      *http.Client
	now     func() time.Time
	secrets []string
}

func newBase(kind string, opt Options, secrets ...string) base {
	hc := opt.HTTPClient
	if hc == nil {
		hc = safehttp.NewHTTPClient(safehttp.Options{Timeout: defaultTimeout, MaxBodyBytes: maxResponseBytes})
	}
	now := opt.Now
	if now == nil {
		now = time.Now
	}
	var sec []string
	for _, s := range secrets {
		if len(s) < 4 {
			continue
		}
		sec = append(sec, s)
		if e := url.QueryEscape(s); e != s {
			sec = append(sec, e)
		}
		if e := rfc3986Escape(s); e != s {
			sec = append(sec, e)
		}
	}
	return base{kind: kind, hc: hc, now: now, secrets: sec}
}

func (b *base) Kind() string { return b.kind }

func (b *base) redact(s string) string {
	for _, sec := range b.secrets {
		s = strings.ReplaceAll(s, sec, "***")
	}
	return s
}

// opError keeps the wrapped error for errors.Is/As while presenting a
// redacted message.
type opError struct {
	msg string
	err error
}

func (e *opError) Error() string { return e.msg }
func (e *opError) Unwrap() error { return e.err }

// roundTrip performs req and returns the status and (size-limited) body.
// Transport errors drop the request URL, which may carry signed credentials.
func (b *base) roundTrip(req *http.Request) (int, []byte, error) {
	resp, err := b.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, nil, &opError{msg: b.kind + ": request failed: " + b.redact(err.Error()), err: err}
	}
	defer resp.Body.Close()
	body, err := safehttp.ReadLimited(resp.Body, maxResponseBytes)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("%s: reading response: %w", b.kind, err)
	}
	return resp.StatusCode, body, nil
}

func (b *base) apiError(status int, code, msg string) error {
	return &APIError{
		Provider:   b.kind,
		HTTPStatus: status,
		Code:       truncate(b.redact(code), 100),
		Message:    truncate(b.redact(msg), 500),
	}
}

// bodySnippet renders an unparseable response body for an error message.
func (b *base) bodySnippet(body []byte) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, string(body))
	return truncate(b.redact(strings.TrimSpace(s)), 200)
}

func (b *base) decodeError(err error) error {
	return fmt.Errorf("%w: %s: decoding response: %v", ErrUnexpectedResponse, b.kind, err)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// flexString accepts a JSON string or number (IDs differ between APIs and
// API versions).
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*f = ""
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexString(n.String())
	return nil
}

// ---------------------------------------------------------------------------
// crypto helpers

// rfc3986Escape percent-encodes everything except the RFC 3986 unreserved
// characters (A-Z a-z 0-9 - _ . ~), with upper-case hex. Space becomes %20.
// Both Alibaba Cloud (signature v1) and Huawei Cloud APIG use this encoding.
func rfc3986Escape(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&15])
	}
	return b.String()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// ---------------------------------------------------------------------------
// names and records

var supportedTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "TXT": true}

const maxTTL = 86400

// normalizeName lower-cases a DNS name, strips one trailing dot and checks
// its syntax (LDH labels plus "_", "*" only as the leftmost label).
func normalizeName(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ".")
	if s == "" || len(s) > 253 {
		return "", fmt.Errorf("%w: invalid name length", ErrInvalidRecord)
	}
	for i, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("%w: invalid label in %q", ErrInvalidRecord, s)
		}
		if label == "*" {
			if i != 0 {
				return "", fmt.Errorf("%w: wildcard must be the leftmost label in %q", ErrInvalidRecord, s)
			}
			continue
		}
		for j := 0; j < len(label); j++ {
			c := label[j]
			if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
				return "", fmt.Errorf("%w: invalid character in %q (use punycode for IDNs)", ErrInvalidRecord, s)
			}
		}
	}
	return s, nil
}

func inZone(name, zone string) bool {
	return name == zone || strings.HasSuffix(name, "."+zone)
}

// relativeName converts an FQDN inside zone to a relative RR ("@" for apex).
func relativeName(fqdn, zone string) string {
	if fqdn == zone {
		return "@"
	}
	return strings.TrimSuffix(fqdn, "."+zone)
}

// absoluteName converts a relative RR to an FQDN.
func absoluteName(rr, zone string) string {
	rr = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rr), "."))
	if rr == "" || rr == "@" {
		return zone
	}
	return rr + "." + zone
}

func zoneName(z Zone) (string, error) {
	n, err := normalizeName(z.Name)
	if err != nil {
		return "", fmt.Errorf("%w: invalid zone name", ErrInvalidRecord)
	}
	return n, nil
}

// normalizeRecord validates r for creation/update in zone z and returns the
// canonical form (upper-case type, normalized name and content).
func normalizeRecord(z Zone, r Record) (Record, error) {
	zone, err := zoneName(z)
	if err != nil {
		return r, err
	}
	r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
	if !supportedTypes[r.Type] {
		return r, fmt.Errorf("%w: unsupported type %q", ErrInvalidRecord, r.Type)
	}
	if r.Name, err = normalizeName(r.Name); err != nil {
		return r, err
	}
	if !inZone(r.Name, zone) {
		return r, fmt.Errorf("%w: %q is not inside zone %q", ErrInvalidRecord, r.Name, zone)
	}
	if r.TTL < 0 || r.TTL > maxTTL {
		return r, fmt.Errorf("%w: ttl must be between 0 and %d", ErrInvalidRecord, maxTTL)
	}
	switch r.Type {
	case "A":
		ip, err := netip.ParseAddr(strings.TrimSpace(r.Content))
		if err != nil || !ip.Is4() {
			return r, fmt.Errorf("%w: A record content must be an IPv4 address", ErrInvalidRecord)
		}
		r.Content = ip.String()
	case "AAAA":
		ip, err := netip.ParseAddr(strings.TrimSpace(r.Content))
		if err != nil || !ip.Is6() || ip.Is4In6() || ip.Zone() != "" {
			return r, fmt.Errorf("%w: AAAA record content must be an IPv6 address", ErrInvalidRecord)
		}
		r.Content = ip.String()
	case "CNAME":
		target, err := normalizeName(r.Content)
		if err != nil || strings.HasPrefix(target, "*") {
			return r, fmt.Errorf("%w: CNAME content must be a host name", ErrInvalidRecord)
		}
		r.Content = target
	case "TXT":
		if r.Content == "" || len(r.Content) > 4096 {
			return r, fmt.Errorf("%w: TXT content must be 1-4096 bytes", ErrInvalidRecord)
		}
		if !utf8.ValidString(r.Content) || strings.ContainsAny(r.Content, "\r\n\x00") {
			return r, fmt.Errorf("%w: TXT content contains invalid characters", ErrInvalidRecord)
		}
	}
	return r, nil
}

// normalizeFilter validates the optional ListRecords filters.
func normalizeFilter(z Zone, name, typ string) (zone, fname, ftyp string, err error) {
	if zone, err = zoneName(z); err != nil {
		return
	}
	if strings.TrimSpace(name) != "" {
		if fname, err = normalizeName(name); err != nil {
			return
		}
		if !inZone(fname, zone) {
			err = fmt.Errorf("%w: %q is not inside zone %q", ErrInvalidRecord, fname, zone)
			return
		}
	}
	if strings.TrimSpace(typ) != "" {
		ftyp = strings.ToUpper(strings.TrimSpace(typ))
		if !supportedTypes[ftyp] {
			err = fmt.Errorf("%w: unsupported type %q", ErrInvalidRecord, ftyp)
		}
	}
	return
}

// readContent normalizes record content as returned by a provider.
func readContent(typ, content string) string {
	switch typ {
	case "A", "AAAA":
		if ip, err := netip.ParseAddr(strings.TrimSpace(content)); err == nil {
			return ip.String()
		}
	case "CNAME":
		return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(content), "."))
	}
	return content
}

// keepRecord applies the supported-type rule and the exact filters.
func keepRecord(r Record, name, typ string) bool {
	if !supportedTypes[r.Type] {
		return false
	}
	if name != "" && r.Name != name {
		return false
	}
	if typ != "" && r.Type != typ {
		return false
	}
	return true
}

func requireID(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: record ID is required", ErrInvalidRecord)
	}
	return nil
}

// findZone picks the zone with the longest name that is a suffix of fqdn.
func findZone(ctx context.Context, p Provider, fqdn string) (Zone, error) {
	name, err := normalizeName(fqdn)
	if err != nil {
		return Zone{}, err
	}
	zones, err := p.ListZones(ctx)
	if err != nil {
		return Zone{}, err
	}
	best, bestLen := -1, -1
	for i, z := range zones {
		zn, err := normalizeName(z.Name)
		if err != nil {
			continue
		}
		if inZone(name, zn) && len(zn) > bestLen {
			best, bestLen = i, len(zn)
		}
	}
	if best < 0 {
		return Zone{}, fmt.Errorf("%w: %s", ErrZoneNotFound, name)
	}
	z := zones[best]
	z.Name, _ = normalizeName(z.Name)
	return z, nil
}
