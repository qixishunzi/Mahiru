// Package tlspin generates the panel's self-signed certificate and computes
// public-key pins ("sha256//<base64 SHA-256 of the SPKI>", the curl
// --pinnedpubkey format) that agents use to trust such a panel.
package tlspin

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/url"
	"os"
	"sync"
	"time"
)

// Pin is the public-key pin of a certificate.
func Pin(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

// Generate writes a self-signed ECDSA certificate for hosts (IP addresses or
// names) valid for years to certFile / keyFile (key 0600) and returns its pin.
func Generate(certFile, keyFile string, hosts []string, years int) (string, error) {
	if len(hosts) == 0 {
		return "", errors.New("at least one host name or IP address")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: hosts[0], Organization: []string{"Mahiru panel"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(years, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return "", err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return "", err
	}
	leaf, _ := x509.ParseCertificate(der)
	return Pin(leaf), nil
}

// SelfSignedPin returns the pin of the leaf certificate in certFile when it
// is self-signed (clients cannot verify it through a CA), "" otherwise.
func SelfSignedPin(certFile string) (string, error) {
	raw, err := os.ReadFile(certFile)
	if err != nil {
		return "", err
	}
	b, _ := pem.Decode(raw)
	if b == nil {
		return "", errors.New("no PEM certificate in " + certFile)
	}
	leaf, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return "", err
	}
	// signed by its own key (CheckSignatureFrom would also demand a CA flag)
	if leaf.Issuer.String() != leaf.Subject.String() || leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
		return "", nil
	}
	return Pin(leaf), nil
}

var cache struct {
	sync.Mutex
	file string
	mod  time.Time
	pin  string
}

// CachedSelfSignedPin is SelfSignedPin, re-read only when the file changes.
func CachedSelfSignedPin(certFile string) string {
	st, err := os.Stat(certFile)
	if err != nil {
		return ""
	}
	cache.Lock()
	defer cache.Unlock()
	if cache.file == certFile && cache.mod.Equal(st.ModTime()) {
		return cache.pin
	}
	pin, _ := SelfSignedPin(certFile)
	cache.file, cache.mod, cache.pin = certFile, st.ModTime(), pin
	return pin
}

// servedCache remembers, per address, whether it served a pin (10 minutes for
// positive pins, 15 seconds for transient failures).
var servedCache struct {
	sync.Mutex
	m map[string]servedEntry
}

type servedEntry struct {
	pin string
	at  time.Time
}

var localTLS struct {
	sync.RWMutex
	listenAddr string
	certFile   string
}

// SetLocalTLS records the panel's own TLS listener address and certificate
// file so ServedPin can fall back to the local listener / certificate when the
// host runs inside a cloud VPC without Hairpin NAT.
func SetLocalTLS(listenAddr, certFile string) {
	localTLS.Lock()
	localTLS.listenAddr = listenAddr
	localTLS.certFile = certFile
	localTLS.Unlock()
	servedCache.Lock()
	servedCache.m = nil
	servedCache.Unlock()
}

func dialCertPin(d *net.Dialer, addr, serverName string) (string, error) {
	// the certificate is only inspected, never trusted for anything here
	conn, err := tls.DialWithDialer(d, "tcp", addr, &tls.Config{ServerName: serverName, InsecureSkipVerify: true}) //nolint:gosec
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if certs := conn.ConnectionState().PeerCertificates; len(certs) > 0 {
		return Pin(certs[0]), nil
	}
	return "", nil
}

func certFilePin(certFile string) string {
	raw, err := os.ReadFile(certFile)
	if err != nil {
		return ""
	}
	b, _ := pem.Decode(raw)
	if b == nil {
		return ""
	}
	leaf, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return ""
	}
	return Pin(leaf)
}

// ServedPin returns the key pin of the certificate an https URL presents
// ("" when it cannot be reached). A panel behind a CDN or with a public
// certificate does not present its self-signed certificate at that address,
// so its agents must not pin it. When a non-hairpin VPC prevents the panel
// from dialing its own public address, ServedPin falls back to the local TLS
// listener or certificate file.
func ServedPin(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	host := u.Host
	urlPort := u.Port()
	if urlPort == "" {
		urlPort = "443"
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	servedCache.Lock()
	if servedCache.m == nil {
		servedCache.m = map[string]servedEntry{}
	}
	if e, ok := servedCache.m[host]; ok {
		ttl := 10 * time.Minute
		if e.pin == "" {
			ttl = 15 * time.Second
		}
		if time.Since(e.at) < ttl {
			servedCache.Unlock()
			return e.pin
		}
	}
	servedCache.Unlock()

	d := &net.Dialer{Timeout: 3 * time.Second}
	pin, err := dialCertPin(d, host, u.Hostname())
	if err != nil {
		pin = localFallbackPin(d, u.Hostname(), urlPort)
	}
	servedCache.Lock()
	servedCache.m[host] = servedEntry{pin: pin, at: time.Now()}
	servedCache.Unlock()
	return pin
}

func localFallbackPin(d *net.Dialer, serverName, urlPort string) string {
	localTLS.RLock()
	lAddr, cFile := localTLS.listenAddr, localTLS.certFile
	localTLS.RUnlock()
	if cFile == "" && lAddr == "" {
		return ""
	}
	// If the URL already targeted a loopback address directly, external dial already tested loopback.
	if ip := net.ParseIP(serverName); ip != nil && ip.IsLoopback() {
		return ""
	}
	var lHost, lPort string
	if lAddr != "" {
		if h, p, err := net.SplitHostPort(lAddr); err == nil {
			lHost, lPort = h, p
		}
	}
	// 1. Try dialing local listener on urlPort (e.g. local reverse proxy on 127.0.0.1:443 or panel itself)
	localTargets := []string{net.JoinHostPort("127.0.0.1", urlPort)}
	if lPort != "" && lPort == urlPort {
		if lHost != "" && lHost != "0.0.0.0" && lHost != "::" && lHost != "127.0.0.1" {
			localTargets = append([]string{net.JoinHostPort(lHost, lPort)}, localTargets...)
		}
		localTargets = append(localTargets, net.JoinHostPort("::1", lPort))
	}
	ld := &net.Dialer{Timeout: 1500 * time.Millisecond}
	for _, target := range localTargets {
		if pin, err := dialCertPin(ld, target, serverName); err == nil && pin != "" {
			return pin
		}
	}
	// 2. If the URL targets the panel's own TLS port directly (or no port mismatch) and the panel serves TLS, use certFile SPKI pin
	if cFile != "" && (lPort == "" || urlPort == lPort) {
		return certFilePin(cFile)
	}
	return ""
}
