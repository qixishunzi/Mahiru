package backup

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"mahiru/internal/settings"
)

func TestR2IsS3WithTheAccountEndpoint(t *testing.T) {
	c, err := r2S3(map[string]string{"account_id": "0123456789ABCDEF0123456789abcdef", "bucket": "b", "access_key": "a", "secret_key": "s"})
	if err != nil {
		t.Fatal(err)
	}
	if c["endpoint"] != "https://0123456789abcdef0123456789abcdef.r2.cloudflarestorage.com" || c["region"] != "auto" || c["bucket"] != "b" {
		t.Fatalf("R2 config: %v", c)
	}
	if _, err := r2S3(map[string]string{"account_id": "https://evil.example"}); err == nil {
		t.Fatal("an account ID that is not one was accepted")
	}
}

func TestGoogleDrive(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.Form.Get("refresh_token") != "rt" || r.Form.Get("grant_type") != "refresh_token" {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
				return
			}
			_, _ = io.WriteString(w, `{"access_token":"at"}`)
		case r.Header.Get("Authorization") != "Bearer at":
			w.WriteHeader(401)
		case r.URL.Path == "/upload/files":
			b, _ := io.ReadAll(r.Body)
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/related") || !strings.Contains(string(b), `"parents":["fld"]`) || !strings.Contains(string(b), "DATA") {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"id":"f1"}`)
		case r.URL.Path == "/api/files" && r.Method == http.MethodGet:
			if !strings.Contains(r.URL.Query().Get("q"), "name = 'b.tar.gz'") {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"files":[{"id":"f1"}]}`)
		case r.URL.Path == "/api/files/f1" && r.Method == http.MethodDelete:
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	gdriveToken, gdriveAPI, gdriveUpload = srv.URL+"/token", srv.URL+"/api", srv.URL+"/upload"
	b := settings.Backup{Storage: "gdrive", GDrive: map[string]string{"client_id": "c", "client_secret": "s", "refresh_token": "rt", "folder_id": "fld"}}
	if err := remotePut(context.Background(), nil, b, "b.tar.gz", []byte("DATA")); err != nil {
		t.Fatal(err)
	}
	if err := remoteDelete(context.Background(), b, "b.tar.gz"); err != nil {
		t.Fatal(err)
	}
	want := "POST /token,POST /upload/files,POST /token,GET /api/files,DELETE /api/files/f1"
	if got := strings.Join(calls, ","); got != want {
		t.Fatalf("calls:\n%s\nwant\n%s", got, want)
	}
	b.GDrive["refresh_token"] = "bad"
	if err := remotePut(context.Background(), nil, b, "b.tar.gz", []byte("DATA")); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("a bad refresh token: %v", err)
	}
}

// A backup goes to every chosen target; one that fails does not stop the
// others, and pruning removes the old copies from each target it reached.
func TestSeveralTargets(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	note := func(s string) {
		mu.Lock()
		calls = append(calls, s)
		mu.Unlock()
	}
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note("dav " + r.Method)
		w.WriteHeader(201)
	}))
	defer dav.Close()
	gd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_, _ = io.WriteString(w, `{"access_token":"at"}`)
		case r.URL.Path == "/upload/files":
			note("gdrive PUT")
			_, _ = io.WriteString(w, `{"id":"f"}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"files":[{"id":"f"}]}`)
		case r.Method == http.MethodDelete:
			note("gdrive DELETE")
			w.WriteHeader(204)
		}
	}))
	defer gd.Close()
	gdriveToken, gdriveAPI, gdriveUpload = gd.URL+"/token", gd.URL+"/api", gd.URL+"/upload"

	p := openPanel(t, t.TempDir())
	cfg := settings.Backup{Keep: 1, Storage: "webdav", Targets: []string{"telegram", "webdav", "gdrive"},
		WebDAV: map[string]string{"url": dav.URL}, GDrive: map[string]string{"client_id": "c", "client_secret": "s", "refresh_token": "r"}}
	if err := p.m.saveCfg(cfg); err != nil {
		t.Fatal(err)
	}
	rec, err := p.m.Run(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != "partial_failed" || rec.Storage != "local,webdav,gdrive" || !strings.Contains(rec.Error, "telegram:") {
		t.Fatalf("record: status %s storage %s error %q", rec.Status, rec.Storage, rec.Error)
	}
	if _, err := p.m.Run(context.Background(), "test"); err != nil { // keep 1: the first one is pruned
		t.Fatal(err)
	}
	got := strings.Join(calls, ",")
	for _, want := range []string{"dav PUT", "gdrive PUT", "dav DELETE", "gdrive DELETE"} {
		if !strings.Contains(got, want) {
			t.Fatalf("calls %s lack %s", got, want)
		}
	}
	if n := len(targets(settings.Backup{Storage: "s3"})); n != 1 {
		t.Fatalf("older single-storage settings: %d targets", n)
	}
}
