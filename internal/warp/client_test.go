package warp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahiru/pkg/safehttp"
)

func fakeAPI(t *testing.T) (*client, *[]string) {
	t.Helper()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/reg":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["key"] == "" || body["tos"] == "" {
				http.Error(w, "bad", 400)
				return
			}
			w.Write([]byte(`{"id":"reg1","token":"tok1","account":{"account_type":"free"},
				"config":{"client_id":"AQID","peers":[{"public_key":"peerkey=","endpoint":{"v4":"162.159.192.1:0","host":"engage.cloudflareclient.com:2408"}}],
				"interface":{"addresses":{"v4":"172.16.0.2","v6":"2606:4700::2"}}}}`))
		case r.Method == http.MethodPut && r.URL.Path == "/reg/reg1/account":
			w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == "/reg/reg1/account":
			w.Write([]byte(`{"account_type":"unlimited"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/reg/reg1":
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := API
	API = srv.URL
	t.Cleanup(func() { API = old })
	return &client{hc: safehttp.New(safehttp.Options{AllowPrivate: true})}, &calls
}

func TestRegisterAndOutbound(t *testing.T) {
	c, calls := fakeAPI(t)
	reg, err := c.register(context.Background(), "pubkey=")
	if err != nil {
		t.Fatal(err)
	}
	if reg.Endpoint != "162.159.192.1" || reg.PeerPublicKey != "peerkey=" || len(reg.Reserved) != 3 || reg.Reserved[2] != 3 {
		t.Fatalf("registration %+v", reg)
	}
	ob := outboundFor("srv_1", "privkey=", reg)
	w := ob.Proxy.V.WireGuard
	if ob.Tag != Tag || ob.Proxy.V.Port != 2408 || w.PrivateKey != "privkey=" || len(w.Address) != 2 || w.Address[0] != "172.16.0.2/32" || w.MTU != 1280 {
		t.Fatalf("outbound %+v / %+v", ob, w)
	}
	typ, err := c.setLicense(context.Background(), reg.ID, reg.Token, "abcd-efgh-ijkl")
	if err != nil || typ != "unlimited" {
		t.Fatalf("license: %q %v", typ, err)
	}
	if err := c.deregister(context.Background(), reg.ID, reg.Token); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, "\n"); !strings.Contains(got, "DELETE /reg/reg1 Bearer tok1") || !strings.Contains(got, "PUT /reg/reg1/account Bearer tok1") {
		t.Fatalf("calls:\n%s", got)
	}
}

func TestRegisterError(t *testing.T) {
	c, _ := fakeAPI(t)
	API += "/nowhere"
	if _, err := c.register(context.Background(), "k"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err = %v", err)
	}
}
