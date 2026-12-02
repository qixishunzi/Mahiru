package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	fixedNow   = time.Date(2026, 11, 30, 8, 9, 10, 0, time.UTC)
	fixedNonce = "fixed-nonce-0001"
)

func fixedClock() time.Time { return fixedNow }

// withFixedNonce makes nonceFunc deterministic for the duration of the test.
func withFixedNonce(t *testing.T) {
	t.Helper()
	old := nonceFunc
	nonceFunc = func() string { return fixedNonce }
	t.Cleanup(func() { nonceFunc = old })
}

func readJSON(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Errorf("body is not JSON: %v: %s", err, b)
	}
	return m
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func assertNoSecrets(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		return
	}
	for _, s := range secrets {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error leaks credential %q: %v", s, err)
		}
	}
}

func TestRegistry(t *testing.T) {
	want := []string{"cloudflare", "aliyun", "dnspod", "huaweicloud"}
	if got := Kinds(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Kinds() = %v, want %v", got, want)
	}
	for _, k := range want {
		fields := CredentialFields(k)
		if len(fields) == 0 {
			t.Errorf("%s: no credential fields", k)
		}
		hasSecret := false
		for _, f := range fields {
			hasSecret = hasSecret || f.Secret
		}
		if !hasSecret {
			t.Errorf("%s: no secret field", k)
		}
	}
	if CredentialFields("nope") != nil {
		t.Error("unknown kind should have nil fields")
	}
	if _, err := New("nope", nil, Options{}); !errors.Is(err, ErrUnknownKind) {
		t.Errorf("New(unknown) err = %v", err)
	}
	if _, err := New(KindAliyun, map[string]string{"access_key_id": "id"}, Options{}); !errors.Is(err, ErrMissingCredential) {
		t.Errorf("New(missing secret) err = %v", err)
	}
	if _, err := New(KindCloudflare, map[string]string{"api_token": "a\nb"}, Options{}); !errors.Is(err, ErrInvalidCredential) {
		t.Errorf("New(control chars) err = %v", err)
	}
	if _, err := New(KindHuaweiCloud, map[string]string{"access_key": "a", "secret_key": "b", "region": "cn north"}, Options{}); !errors.Is(err, ErrInvalidCredential) {
		t.Errorf("New(bad region) err = %v", err)
	}
	for _, k := range want {
		creds := map[string]string{}
		for _, f := range CredentialFields(k) {
			if f.Required {
				creds[f.Name] = "  value-" + f.Name + "  "
			}
		}
		p, err := New(k, creds, Options{})
		if err != nil {
			t.Fatalf("New(%s): %v", k, err)
		}
		if p.Kind() != k {
			t.Errorf("Kind() = %q, want %q", p.Kind(), k)
		}
	}
}

func TestHuaweiEndpointFromRegion(t *testing.T) {
	p, _ := New(KindHuaweiCloud, map[string]string{"access_key": "a", "secret_key": "b"}, Options{})
	if ep := p.(*huaweiCloud).endpoint; ep != "https://dns.myhuaweicloud.com" {
		t.Errorf("default endpoint = %s", ep)
	}
	p, _ = New(KindHuaweiCloud, map[string]string{"access_key": "a", "secret_key": "b", "region": "AP-Southeast-1"}, Options{})
	if ep := p.(*huaweiCloud).endpoint; ep != "https://dns.ap-southeast-1.myhuaweicloud.com" {
		t.Errorf("regional endpoint = %s", ep)
	}
}

func TestNormalizeRecord(t *testing.T) {
	z := Zone{ID: "z", Name: "Example.COM."}
	ok := []struct {
		in   Record
		want Record
	}{
		{Record{Name: "WWW.example.com.", Type: "a", Content: " 192.0.2.1 "}, Record{Name: "www.example.com", Type: "A", Content: "192.0.2.1"}},
		{Record{Name: "example.com", Type: "AAAA", Content: "2001:DB8::0001"}, Record{Name: "example.com", Type: "AAAA", Content: "2001:db8::1"}},
		{Record{Name: "*.example.com", Type: "CNAME", Content: "Target.Example.net."}, Record{Name: "*.example.com", Type: "CNAME", Content: "target.example.net"}},
		{Record{Name: "_acme-challenge.example.com", Type: "TXT", Content: `say "hi"`, TTL: 120}, Record{Name: "_acme-challenge.example.com", Type: "TXT", Content: `say "hi"`, TTL: 120}},
	}
	for _, tc := range ok {
		got, err := normalizeRecord(z, tc.in)
		if err != nil {
			t.Errorf("normalizeRecord(%+v): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("normalizeRecord(%+v) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
	bad := []Record{
		{Name: "www.example.com", Type: "MX", Content: "mail.example.com"},
		{Name: "www.example.com", Type: "A", Content: "2001:db8::1"},
		{Name: "www.example.com", Type: "A", Content: "300.1.1.1"},
		{Name: "www.example.com", Type: "A", Content: "example.org"},
		{Name: "www.example.com", Type: "AAAA", Content: "192.0.2.1"},
		{Name: "www.example.com", Type: "AAAA", Content: "::ffff:192.0.2.1"},
		{Name: "www.example.com", Type: "AAAA", Content: "fe80::1%eth0"},
		{Name: "www.example.com", Type: "CNAME", Content: "not a host"},
		{Name: "www.example.com", Type: "TXT", Content: ""},
		{Name: "www.example.com", Type: "TXT", Content: "a\nb"},
		{Name: "www.example.org", Type: "A", Content: "192.0.2.1"},
		{Name: "notexample.com", Type: "A", Content: "192.0.2.1"},
		{Name: "a.*.example.com", Type: "A", Content: "192.0.2.1"},
		{Name: "bad_label!.example.com", Type: "A", Content: "192.0.2.1"},
		{Name: "www.example.com", Type: "A", Content: "192.0.2.1", TTL: -1},
		{Name: "www.example.com", Type: "A", Content: "192.0.2.1", TTL: 86401},
	}
	for _, r := range bad {
		if _, err := normalizeRecord(z, r); !errors.Is(err, ErrInvalidRecord) {
			t.Errorf("normalizeRecord(%+v) err = %v, want ErrInvalidRecord", r, err)
		}
	}
}

func TestRelativeNames(t *testing.T) {
	cases := []struct{ fqdn, zone, rr string }{
		{"example.com", "example.com", "@"},
		{"www.example.com", "example.com", "www"},
		{"a.b.example.com", "example.com", "a.b"},
		{"*.example.com", "example.com", "*"},
	}
	for _, c := range cases {
		if got := relativeName(c.fqdn, c.zone); got != c.rr {
			t.Errorf("relativeName(%q) = %q, want %q", c.fqdn, got, c.rr)
		}
		if got := absoluteName(c.rr, c.zone); got != c.fqdn {
			t.Errorf("absoluteName(%q) = %q, want %q", c.rr, got, c.fqdn)
		}
	}
	if got := absoluteName("", "example.com"); got != "example.com" {
		t.Errorf("absoluteName(empty) = %q", got)
	}
}

func TestRFC3986Escape(t *testing.T) {
	cases := map[string]string{
		"AZaz09-_.~":           "AZaz09-_.~",
		"a b":                  "a%20b",
		"a*b":                  "a%2Ab",
		"a+b/c=d&e":            "a%2Bb%2Fc%3Dd%26e",
		"2016-02-23T12:46:24Z": "2016-02-23T12%3A46%3A24Z",
		"默认":                   "%E9%BB%98%E8%AE%A4",
	}
	for in, want := range cases {
		if got := rfc3986Escape(in); got != want {
			t.Errorf("rfc3986Escape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindZoneLongestSuffix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"success": true, "errors": []any{},
			"result": []map[string]string{
				{"id": "z1", "name": "example.com"},
				{"id": "z2", "name": "dev.example.com"},
				{"id": "z3", "name": "ample.com"},
			},
			"result_info": map[string]int{"page": 1, "per_page": 50, "total_pages": 1},
		})
	}))
	defer srv.Close()
	p, _ := New(KindCloudflare, map[string]string{"api_token": "tok-123456"}, Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	ctx := context.Background()
	cases := map[string]string{
		"a.b.dev.example.com.": "z2",
		"dev.example.com":      "z2",
		"www.example.com":      "z1",
		"EXAMPLE.com":          "z1",
		"x.ample.com":          "z3",
	}
	for name, want := range cases {
		z, err := p.FindZone(ctx, name)
		if err != nil || z.ID != want {
			t.Errorf("FindZone(%q) = %+v, %v; want %s", name, z, err, want)
		}
	}
	if _, err := p.FindZone(ctx, "www.example.org"); !errors.Is(err, ErrZoneNotFound) {
		t.Errorf("FindZone(unknown) err = %v", err)
	}
}

func TestTransportErrorHidesURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // connection refused from now on
	withFixedNonce(t)
	p, _ := New(KindAliyun, map[string]string{"access_key_id": "LTAIkeyid0001", "access_key_secret": "supersecretvalue"},
		Options{BaseURL: url, Now: fixedClock})
	err := p.Verify(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	assertNoSecrets(t, err, "LTAIkeyid0001", "supersecretvalue", "Signature=")
}
