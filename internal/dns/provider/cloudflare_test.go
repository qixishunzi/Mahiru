package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func cfOK(result any, info map[string]int) map[string]any {
	m := map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": result}
	if info != nil {
		m["result_info"] = info
	}
	return m
}

func TestCloudflare(t *testing.T) {
	const token = "cf-token-abcdef"
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("Authorization = %q", got)
		}
		q := r.URL.Query()
		seen = append(seen, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones":
			if q.Get("per_page") == "5" { // Verify
				writeJSON(w, 200, cfOK([]any{}, map[string]int{"page": 1, "total_pages": 0}))
				return
			}
			if q.Get("per_page") != "50" {
				t.Errorf("zones per_page = %q", q.Get("per_page"))
			}
			switch q.Get("page") {
			case "1":
				writeJSON(w, 200, cfOK([]map[string]string{{"id": "z1", "name": "example.com"}},
					map[string]int{"page": 1, "per_page": 50, "total_pages": 2, "count": 1, "total_count": 2}))
			case "2":
				writeJSON(w, 200, cfOK([]map[string]string{{"id": "z2", "name": "example.net"}},
					map[string]int{"page": 2, "per_page": 50, "total_pages": 2, "count": 1, "total_count": 2}))
			default:
				t.Errorf("unexpected page %q", q.Get("page"))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/dns_records":
			if q.Get("name") != "www.example.com" || q.Get("type") != "A" || q.Get("page") != "1" || q.Get("per_page") != "100" {
				t.Errorf("list query = %v", q)
			}
			writeJSON(w, 200, cfOK([]map[string]any{
				{"id": "r1", "type": "A", "name": "www.example.com", "content": "192.0.2.1", "ttl": 1, "proxied": true},
				{"id": "r2", "type": "A", "name": "www2.example.com", "content": "192.0.2.2", "ttl": 300, "proxied": false},
			}, map[string]int{"page": 1, "total_pages": 1}))
		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/dns_records":
			body := readJSON(t, r)
			if body["type"] != "TXT" || body["name"] != "_acme-challenge.example.com" || body["content"] != "token-value" || body["ttl"] != float64(120) {
				t.Errorf("create body = %v", body)
			}
			if _, ok := body["proxied"]; ok {
				t.Errorf("TXT create must not send proxied: %v", body)
			}
			writeJSON(w, 200, cfOK(map[string]any{"id": "r9", "type": "TXT", "name": "_acme-challenge.example.com", "content": "token-value", "ttl": 120}, nil))
		case r.Method == http.MethodPut && r.URL.Path == "/zones/z1/dns_records/r1":
			body := readJSON(t, r)
			if body["type"] != "AAAA" || body["content"] != "2001:db8::1" || body["proxied"] != true || body["ttl"] != float64(1) {
				t.Errorf("update body = %v", body)
			}
			writeJSON(w, 200, cfOK(map[string]any{"id": "r1", "type": "AAAA", "name": "www.example.com", "content": "2001:db8::1", "ttl": 1, "proxied": true}, nil))
		case r.Method == http.MethodDelete && r.URL.Path == "/zones/z1/dns_records/r1":
			writeJSON(w, 200, cfOK(map[string]string{"id": "r1"}, nil))
		case r.Method == http.MethodDelete && r.URL.Path == "/zones/z1/dns_records/missing":
			writeJSON(w, 404, map[string]any{"success": false, "errors": []map[string]any{{"code": 81044, "message": "Record does not exist."}}, "result": nil})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()

	p, err := New(KindCloudflare, map[string]string{"api_token": token}, Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := p.Verify(ctx); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	zones, err := p.ListZones(ctx)
	if err != nil || len(zones) != 2 || zones[1] != (Zone{ID: "z2", Name: "example.net"}) {
		t.Fatalf("ListZones = %v, %v", zones, err)
	}
	z := zones[0]
	recs, err := p.ListRecords(ctx, z, "WWW.example.com.", "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0] != (Record{ID: "r1", Name: "www.example.com", Type: "A", Content: "192.0.2.1", TTL: 1, Proxied: true}) {
		t.Fatalf("ListRecords = %+v", recs)
	}
	rec, err := p.CreateRecord(ctx, z, Record{Name: "_acme-challenge.example.com", Type: "TXT", Content: "token-value", TTL: 120})
	if err != nil || rec.ID != "r9" {
		t.Fatalf("CreateRecord = %+v, %v", rec, err)
	}
	if _, err := p.CreateRecord(ctx, z, Record{Name: "x.example.com", Type: "TXT", Content: "v", Proxied: true}); !errors.Is(err, ErrInvalidRecord) {
		t.Errorf("proxied TXT err = %v", err)
	}
	rec, err = p.UpdateRecord(ctx, z, Record{ID: "r1", Name: "www.example.com", Type: "AAAA", Content: "2001:DB8::1", TTL: 300, Proxied: true})
	if err != nil || rec.Content != "2001:db8::1" || !rec.Proxied {
		t.Fatalf("UpdateRecord = %+v, %v", rec, err)
	}
	if _, err := p.UpdateRecord(ctx, z, Record{Name: "www.example.com", Type: "A", Content: "192.0.2.1"}); !errors.Is(err, ErrInvalidRecord) {
		t.Errorf("update without ID err = %v", err)
	}
	if err := p.DeleteRecord(ctx, z, "r1"); err != nil {
		t.Fatalf("DeleteRecord: %v", err)
	}
	err = p.DeleteRecord(ctx, z, "missing")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "81044" || apiErr.HTTPStatus != 404 || apiErr.Message != "Record does not exist." {
		t.Fatalf("DeleteRecord(missing) err = %#v", err)
	}
	assertNoSecrets(t, err, token)
	// validation must not reach the server
	before := len(seen)
	if _, err := p.CreateRecord(ctx, z, Record{Name: "www.example.com", Type: "A", Content: "::1"}); !errors.Is(err, ErrInvalidRecord) {
		t.Errorf("invalid A err = %v", err)
	}
	if len(seen) != before {
		t.Error("invalid record reached the API")
	}
}

func TestCloudflareAuthError(t *testing.T) {
	const token = "cf-bad-token-xyz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Some error pages echo input; make sure it is redacted.
		writeJSON(w, 403, map[string]any{"success": false, "errors": []map[string]any{{"code": 9109, "message": "Invalid access token " + token}}})
	}))
	defer srv.Close()
	p, _ := New(KindCloudflare, map[string]string{"api_token": token}, Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	err := p.Verify(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "9109" {
		t.Fatalf("err = %v", err)
	}
	assertNoSecrets(t, err, token)
}
