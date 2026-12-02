package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mahiru/internal/config"
	"mahiru/internal/deps"
	"mahiru/pkg/safehttp"
)

func TestLatestRelease(t *testing.T) {
	answer := `{"tag_name":"v1.2.3","name":"Mahiru v1.2.3","body":"notes","html_url":"https://example.invalid/r","published_at":"2026-12-01T00:00:00Z"}`
	code := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		w.Write([]byte(answer))
	}))
	defer srv.Close()
	oldAPI, oldClient := ReleaseAPI, releaseClient
	ReleaseAPI = srv.URL
	releaseClient = func() *safehttp.Client { return safehttp.New(safehttp.Options{AllowPrivate: true}) }
	defer func() { ReleaseAPI, releaseClient = oldAPI, oldClient }()

	r, err := latestRelease(context.Background(), ReleaseAPI, true)
	if err != nil || r.Version != "v1.2.3" || r.Notes != "notes" {
		t.Fatalf("%+v %v", r, err)
	}
	code = 404
	if _, err := latestRelease(context.Background(), ReleaseAPI, true); err == nil {
		t.Fatal("no release must be reported")
	}
	code, answer = 200, `{"tag_name":"v1; rm -rf /"}`
	if _, err := latestRelease(context.Background(), ReleaseAPI, true); err == nil {
		t.Fatal("a tag that is not a version must be refused")
	}
}

func TestUpdaterState(t *testing.T) {
	dir := t.TempDir()
	m := &module{d: &deps.Deps{Cfg: config.Panel{DataDir: dir}}}
	if st := m.updater(); st.Installed {
		t.Fatal("no updater installed yet")
	}
	ud := filepath.Clean(dir) + "-update"
	t.Cleanup(func() { os.RemoveAll(ud) })
	os.MkdirAll(ud, 0o750)
	os.WriteFile(filepath.Join(ud, ".enabled"), nil, 0o640)
	os.WriteFile(filepath.Join(ud, "status"), []byte("ok\n"), 0o640)
	os.WriteFile(filepath.Join(ud, "log"), []byte("\x1b[32m✓\x1b[0m 面板已更新到 v1.2.3\n"), 0o640)
	st := m.updater()
	if !st.Installed || st.Status != "ok" || st.Log != "✓ 面板已更新到 v1.2.3\n" {
		t.Fatalf("%+v", st)
	}
	_ = time.Second
}
