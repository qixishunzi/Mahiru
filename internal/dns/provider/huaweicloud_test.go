package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
)

// Known answer from Huawei Cloud's APIG signing documentation (VPC list
// example, X-Sdk-Date 20191115T033655Z, signed headers
// content-type;host;x-sdk-date). The documented SK is masked, so the HMAC step
// is verified by independent recomputation below.
func TestHuaweiCanonicalRequestDocVector(t *testing.T) {
	q := url.Values{"limit": {"2"}, "marker": {"13551d6b-755d-4757-b956-536f674975c0"}}
	headers := []hwHeader{
		{"content-type", "application/json"},
		{"host", "service.region.example.com"},
		{"x-sdk-date", "20191115T033655Z"},
	}
	cr := huaweiCanonicalRequest("GET", "/v1/77b6a44cba5143ab91d13ab9a8ff44fd/vpcs", q, headers, nil)
	want := "GET\n/v1/77b6a44cba5143ab91d13ab9a8ff44fd/vpcs/\nlimit=2&marker=13551d6b-755d-4757-b956-536f674975c0\n" +
		"content-type:application/json\nhost:service.region.example.com\nx-sdk-date:20191115T033655Z\n\n" +
		"content-type;host;x-sdk-date\ne3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if cr != want {
		t.Fatalf("canonical request\n got %q\nwant %q", cr, want)
	}
	sts := huaweiStringToSign("20191115T033655Z", cr)
	if sts != "SDK-HMAC-SHA256\n20191115T033655Z\nb25362e603ee30f4f25e7858e8a7160fd36e803bb2dfe206278659d71a9bcd7a" {
		t.Fatalf("string to sign = %q", sts)
	}
}

// independentHuaweiAuth recomputes the Authorization header for a received
// request following the documented steps.
func independentHuaweiAuth(r *http.Request, ak, sk string, body []byte) string {
	esc := func(s string) string {
		return strings.NewReplacer("+", "%20", "*", "%2A", "%7E", "~").Replace(url.QueryEscape(s))
	}
	// CanonicalURI: escaped segments, trailing slash.
	segs := strings.Split(r.URL.Path, "/")
	for i := range segs {
		segs[i] = esc(segs[i])
	}
	uri := strings.Join(segs, "/")
	if !strings.HasSuffix(uri, "/") {
		uri += "/"
	}
	// CanonicalQueryString: sorted keys, escaped.
	q := r.URL.Query()
	var keys []string
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			pairs = append(pairs, esc(k)+"="+esc(v))
		}
	}
	date := r.Header.Get("X-Sdk-Date")
	bh := sha256.Sum256(body)
	canonical := fmt.Sprintf("%s\n%s\n%s\nhost:%s\nx-sdk-date:%s\n\nhost;x-sdk-date\n%x",
		r.Method, uri, strings.Join(pairs, "&"), r.Host, date, bh)
	ch := sha256.Sum256([]byte(canonical))
	m := hmac.New(sha256.New, []byte(sk))
	fmt.Fprintf(m, "SDK-HMAC-SHA256\n%s\n%x", date, ch)
	return "SDK-HMAC-SHA256 Access=" + ak + ", SignedHeaders=host;x-sdk-date, Signature=" + hex.EncodeToString(m.Sum(nil))
}

func TestHuaweiSignKnownAnswer(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://dns.myhuaweicloud.com/v2/zones/abc/recordsets?type=TXT&name=_acme-challenge.example.com.&limit=500", nil)
	huaweiSign(req, "AKEXAMPLE", "SKEXAMPLE", nil, fixedNow)
	if got := req.Header.Get("X-Sdk-Date"); got != "20261130T080910Z" {
		t.Fatalf("X-Sdk-Date = %s", got)
	}
	req.Host = req.URL.Host
	if got, want := req.Header.Get("Authorization"), independentHuaweiAuth(req, "AKEXAMPLE", "SKEXAMPLE", nil); got != want {
		t.Fatalf("Authorization\n got %s\nwant %s", got, want)
	}
}

func TestHuaweiTXTQuoting(t *testing.T) {
	cases := map[string]string{
		"hello":         `"hello"`,
		`say "hi" \ ok`: `"say \"hi\" \\ ok"`,
	}
	for in, want := range cases {
		if got := hwQuoteTXT(in); got != want {
			t.Errorf("hwQuoteTXT(%q) = %s, want %s", in, got, want)
		}
		if back := hwUnquoteTXT(want); back != in {
			t.Errorf("hwUnquoteTXT(%s) = %q, want %q", want, back, in)
		}
	}
	long := strings.Repeat("a", 300)
	q := hwQuoteTXT(long)
	if q != `"`+strings.Repeat("a", 255)+`" "`+strings.Repeat("a", 45)+`"` {
		t.Errorf("long TXT not split: %s", q)
	}
	if hwUnquoteTXT(q) != long {
		t.Error("long TXT round trip failed")
	}
	if hwUnquoteTXT("bare") != "bare" {
		t.Error("unquoted value changed")
	}
}

// fakeHuawei is a tiny in-memory Huawei DNS v2 API.
type fakeHuawei struct {
	t      *testing.T
	ak, sk string
	mu     sync.Mutex
	sets   map[string]hwRecordset
	nextID int
	log    []string
}

func (f *fakeHuawei) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	if r.Header.Get("X-Sdk-Date") != "20261130T080910Z" {
		f.t.Errorf("X-Sdk-Date = %q", r.Header.Get("X-Sdk-Date"))
	}
	if got, want := r.Header.Get("Authorization"), independentHuaweiAuth(r, f.ak, f.sk, body); got != want {
		f.t.Errorf("%s %s Authorization\n got %s\nwant %s", r.Method, r.URL, got, want)
		writeJSON(w, 401, map[string]string{"error_code": "APIGW.0301", "error_msg": "Incorrect IAM authentication information", "request_id": "r"})
		return
	}
	f.log = append(f.log, r.Method+" "+r.URL.Path)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == "GET" && r.URL.Path == "/v2/zones":
		if r.URL.Query().Get("type") != "public" {
			f.t.Errorf("zones query = %v", r.URL.Query())
		}
		writeJSON(w, 200, map[string]any{
			"zones":    []map[string]string{{"id": "zone-1", "name": "example.com."}, {"id": "zone-2", "name": "sub.example.com."}},
			"metadata": map[string]int{"total_count": 2},
		})
	case len(parts) == 4 && parts[3] == "recordsets" && r.Method == "GET":
		q := r.URL.Query()
		var out []hwRecordset
		ids := make([]string, 0, len(f.sets))
		for id := range f.sets {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			s := f.sets[id]
			if t := q.Get("type"); t != "" && s.Type != t {
				continue
			}
			if n := q.Get("name"); n != "" && !strings.Contains(s.Name, n) { // fuzzy
				continue
			}
			out = append(out, s)
		}
		writeJSON(w, 200, map[string]any{"recordsets": out, "metadata": map[string]int{"total_count": len(out)}})
	case len(parts) == 4 && parts[3] == "recordsets" && r.Method == "POST":
		var s hwRecordset
		if err := json.Unmarshal(body, &s); err != nil {
			f.t.Errorf("POST body: %v", err)
		}
		f.nextID++
		s.ID = fmt.Sprintf("rs%03d", f.nextID)
		f.sets[s.ID] = s
		writeJSON(w, 202, s)
	case len(parts) == 5 && parts[3] == "recordsets":
		s, ok := f.sets[parts[4]]
		if !ok {
			writeJSON(w, 404, map[string]string{"code": "DNS.0313", "message": "The record set does not exist."})
			return
		}
		switch r.Method {
		case "GET":
			writeJSON(w, 200, s)
		case "PUT":
			var u hwRecordset
			if err := json.Unmarshal(body, &u); err != nil {
				f.t.Errorf("PUT body: %v", err)
			}
			if u.Name != s.Name || u.Type != s.Type {
				f.t.Errorf("PUT changed name/type: %+v vs %+v", u, s)
			}
			s.TTL, s.Records = u.TTL, u.Records
			f.sets[s.ID] = s
			writeJSON(w, 202, s)
		case "DELETE":
			delete(f.sets, s.ID)
			writeJSON(w, 202, s)
		}
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL)
		w.WriteHeader(500)
	}
}

func TestHuaweiCloud(t *testing.T) {
	const ak, sk = "HWAKEXAMPLE0001", "hwSecretKeyExample"
	f := &fakeHuawei{t: t, ak: ak, sk: sk, sets: map[string]hwRecordset{
		"rs-a": {ID: "rs-a", Name: "www.example.com.", Type: "A", TTL: 300, Records: []string{"192.0.2.1", "192.0.2.2"}},
		"rs-c": {ID: "rs-c", Name: "alias.example.com.", Type: "CNAME", TTL: 300, Records: []string{"target.example.net."}},
		"rs-s": {ID: "rs-s", Name: "example.com.", Type: "SOA", TTL: 300, Records: []string{"ns1.example.com. admin 1 2 3 4 5"}},
		"rs-w": {ID: "rs-w", Name: "wwwx.example.com.", Type: "A", TTL: 300, Records: []string{"192.0.2.99"}},
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p, err := New(KindHuaweiCloud, map[string]string{"access_key": ak, "secret_key": sk},
		Options{BaseURL: srv.URL, HTTPClient: srv.Client(), Now: fixedClock})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := p.Verify(ctx); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	z, err := p.FindZone(ctx, "www.example.com")
	if err != nil || z != (Zone{ID: "zone-1", Name: "example.com"}) {
		t.Fatalf("FindZone = %+v, %v", z, err)
	}

	// Multi-value set expands to one Record per value with composite IDs;
	// fuzzy API matches (wwwx) and unsupported types (SOA) are dropped.
	recs, err := p.ListRecords(ctx, z, "www.example.com", "A")
	if err != nil {
		t.Fatal(err)
	}
	k1, k2 := hwValueKey("192.0.2.1"), hwValueKey("192.0.2.2")
	want := []Record{
		{ID: "rs-a#" + k1, Name: "www.example.com", Type: "A", Content: "192.0.2.1", TTL: 300},
		{ID: "rs-a#" + k2, Name: "www.example.com", Type: "A", Content: "192.0.2.2", TTL: 300},
	}
	if fmt.Sprint(recs) != fmt.Sprint(want) {
		t.Fatalf("ListRecords = %+v\nwant %+v", recs, want)
	}
	all, err := p.ListRecords(ctx, z, "", "")
	if err != nil || len(all) != 4 {
		t.Fatalf("ListRecords(all) = %+v, %v", all, err)
	}
	for _, r := range all {
		if r.Type == "CNAME" && (r.ID != "rs-c#"+hwValueKey("target.example.net") || r.Content != "target.example.net") {
			t.Errorf("CNAME record = %+v", r)
		}
	}

	// Create a TXT in a new set: POST with quoted value and composite value-scoped ID.
	txt, err := p.CreateRecord(ctx, z, Record{Name: "_acme-challenge.example.com", Type: "TXT", Content: `tok "1"`})
	if err != nil || txt.ID != "rs001#"+hwValueKey(`tok "1"`) || txt.TTL != 300 {
		t.Fatalf("CreateRecord(TXT) = %+v, %v", txt, err)
	}
	if got := f.sets["rs001"]; got.Name != "_acme-challenge.example.com." || got.Records[0] != `"tok \"1\""` {
		t.Fatalf("stored TXT set = %+v", got)
	}
	// Second value appends to the same set (PUT) and yields composite IDs.
	txt2, err := p.CreateRecord(ctx, z, Record{Name: "_acme-challenge.example.com", Type: "TXT", Content: "tok2"})
	if err != nil || txt2.ID != "rs001#"+hwValueKey("tok2") {
		t.Fatalf("CreateRecord(TXT 2) = %+v, %v", txt2, err)
	}
	if got := f.sets["rs001"].Records; len(got) != 2 || got[1] != `"tok2"` {
		t.Fatalf("set after append = %v", got)
	}
	// Updating the FIRST record via its returned ID after a second value was appended
	// replaces ONLY the first value, preserving tok2!
	txtUpdated, err := p.UpdateRecord(ctx, z, Record{ID: txt.ID, Name: "_acme-challenge.example.com", Type: "TXT", Content: `tok "1-new"`})
	if err != nil || txtUpdated.ID != "rs001#"+hwValueKey(`tok "1-new"`) {
		t.Fatalf("UpdateRecord(TXT 1 after append) = %+v, %v", txtUpdated, err)
	}
	if got := f.sets["rs001"].Records; len(got) != 2 || got[0] != `"tok \"1-new\""` || got[1] != `"tok2"` {
		t.Fatalf("set after updating 1st value = %v", got)
	}
	txt = txtUpdated
	// Idempotent create.
	again, err := p.CreateRecord(ctx, z, Record{Name: "_acme-challenge.example.com", Type: "TXT", Content: "tok2"})
	if err != nil || again.ID != txt2.ID || len(f.sets["rs001"].Records) != 2 {
		t.Fatalf("idempotent create = %+v, %v", again, err)
	}

	// Update a single value of the multi-value A set.
	upd, err := p.UpdateRecord(ctx, z, Record{ID: "rs-a#" + k2, Name: "www.example.com", Type: "A", Content: "198.51.100.5", TTL: 600})
	if err != nil || upd.ID != "rs-a#"+hwValueKey("198.51.100.5") || upd.TTL != 600 {
		t.Fatalf("UpdateRecord(composite) = %+v, %v", upd, err)
	}
	if got := f.sets["rs-a"]; fmt.Sprint(got.Records) != "[192.0.2.1 198.51.100.5]" || got.TTL != 600 {
		t.Fatalf("set after update = %+v", got)
	}
	// Plain ID replaces the whole set and returns composite ID.
	upd, err = p.UpdateRecord(ctx, z, Record{ID: "rs-c", Name: "alias.example.com", Type: "CNAME", Content: "other.example.org"})
	if err != nil || upd.ID != "rs-c#"+hwValueKey("other.example.org") || f.sets["rs-c"].Records[0] != "other.example.org." {
		t.Fatalf("UpdateRecord(plain) = %+v, %v; set %+v", upd, err, f.sets["rs-c"])
	}
	if _, err := p.UpdateRecord(ctx, z, Record{ID: "rs-c", Name: "alias2.example.com", Type: "CNAME", Content: "x.example.org"}); !errors.Is(err, ErrInvalidRecord) {
		t.Errorf("rename err = %v", err)
	}
	if _, err := p.UpdateRecord(ctx, z, Record{ID: "rs-a#0000000000000000", Name: "www.example.com", Type: "A", Content: "192.0.2.3"}); !errors.Is(err, ErrRecordNotFound) {
		t.Errorf("unknown value key err = %v", err)
	}

	// Delete the FIRST value of a multi-value set via its returned ID: PUT with remaining tok2.
	if err := p.DeleteRecord(ctx, z, txt.ID); err != nil {
		t.Fatalf("DeleteRecord(1st composite): %v", err)
	}
	if got := f.sets["rs001"].Records; len(got) != 1 || got[0] != `"tok2"` {
		t.Fatalf("set after 1st value delete = %v", got)
	}
	// Deleting the last value via composite ID removes the set.
	if err := p.DeleteRecord(ctx, z, txt2.ID); err != nil {
		t.Fatalf("DeleteRecord(last value): %v", err)
	}
	if _, ok := f.sets["rs001"]; ok {
		t.Fatal("set not deleted")
	}
	// Plain ID deletes the whole set.
	if err := p.DeleteRecord(ctx, z, "rs-a"); err != nil {
		t.Fatalf("DeleteRecord(plain): %v", err)
	}
	if _, ok := f.sets["rs-a"]; ok {
		t.Fatal("rs-a not deleted")
	}
	err = p.DeleteRecord(ctx, z, "nope")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "DNS.0313" || apiErr.HTTPStatus != 404 {
		t.Fatalf("DeleteRecord(nope) err = %v", err)
	}
}

func TestHuaweiAuthError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 401, map[string]string{"error_code": "APIGW.0301", "error_msg": "Incorrect IAM authentication information: AK HWAKBAD0001 not found", "request_id": "x"})
	}))
	defer srv.Close()
	p, _ := New(KindHuaweiCloud, map[string]string{"access_key": "HWAKBAD0001", "secret_key": "hwbadsecret"}, Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	err := p.Verify(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "APIGW.0301" || apiErr.HTTPStatus != 401 {
		t.Fatalf("err = %v", err)
	}
	assertNoSecrets(t, err, "HWAKBAD0001", "hwbadsecret")
}
