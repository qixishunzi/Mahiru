package captcha

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"mahiru/pkg/safehttp"
)

func TestVerify(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = r.PostForm.Get("secret") + "|" + r.PostForm.Get("response") + "|" + r.PostForm.Get("remoteip")
		if r.PostForm.Get("response") == "good" {
			w.Write([]byte(`{"success":true}`))
			return
		}
		w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	defer srv.Close()
	oldURL, oldClient := VerifyURL, client
	VerifyURL = srv.URL
	client = func() *safehttp.Client { return safehttp.New(safehttp.Options{AllowPrivate: true}) }
	defer func() { VerifyURL, client = oldURL, oldClient }()

	if err := Verify(context.Background(), "sec", "good", "203.0.113.9"); err != nil || got != "sec|good|203.0.113.9" {
		t.Fatalf("%v %q", err, got)
	}
	if err := Verify(context.Background(), "sec", "bad", ""); err == nil {
		t.Fatal("a failed check must be refused")
	}
	if err := Verify(context.Background(), "sec", "", ""); err == nil {
		t.Fatal("a missing token must be refused")
	}
}

func TestEnabled(t *testing.T) {
	c := Config{SiteKey: "site", SecretEnc: "enc"}
	if !c.Enabled() {
		t.Fatal("both keys set: on")
	}
	if (Config{SiteKey: "site"}).Enabled() {
		t.Fatal("one key: off")
	}
	t.Setenv("MAHIRU_DISABLE_CAPTCHA", "1")
	if c.Enabled() {
		t.Fatal("the environment switch turns it off")
	}
}
