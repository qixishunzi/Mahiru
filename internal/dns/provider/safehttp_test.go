package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"mahiru/pkg/safehttp"
)

// Without Options.HTTPClient, providers use the SSRF-safe client and cannot
// reach private addresses.
func TestDefaultClientRefusesPrivate(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		writeJSON(w, 200, map[string]any{"success": true, "result": map[string]string{"status": "active"}})
	}))
	defer srv.Close()
	p, err := New(KindCloudflare, map[string]string{"api_token": "tok-123456"}, Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Verify(context.Background()); !errors.Is(err, safehttp.ErrBlockedAddress) {
		t.Fatalf("Verify: err = %v, want ErrBlockedAddress", err)
	}
	if hit {
		t.Fatal("private address was contacted")
	}
}
