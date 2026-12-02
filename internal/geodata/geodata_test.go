package geodata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahiru/pkg/safehttp"
)

func TestGetDownloadsOnceAndServesCache(t *testing.T) {
	body := strings.Repeat("g", 4096)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".sha256sum") {
			http.NotFound(w, r)
			return
		}
		hits++
		w.Write([]byte(body))
	}))
	defer srv.Close()
	s := New(t.TempDir(), srv.URL)
	s.Client = safehttp.New(safehttp.Options{AllowPrivate: true})
	f, err := s.Get(context.Background(), "geosite.dat", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.Path); string(b) != body || f.SHA256 == "" {
		t.Fatalf("bad file %q", f.Path)
	}
	if _, err := s.Get(context.Background(), "geosite.dat", time.Second); err != nil || hits != 1 {
		t.Fatalf("err=%v hits=%d", err, hits)
	}
	if _, err := s.Get(context.Background(), "../x", time.Second); err == nil {
		t.Fatal("unknown names must be refused")
	}
}

func TestGetReportsFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	dir := t.TempDir()
	s := New(dir, srv.URL)
	s.Client = safehttp.New(safehttp.Options{AllowPrivate: true})
	_, err := s.Get(context.Background(), "geoip.dat", 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") || !strings.Contains(err.Error(), filepath.Clean(dir)) {
		t.Fatalf("err = %v", err)
	}
}

func TestFallsBackToTheNextSource(t *testing.T) {
	bad := httptest.NewServer(http.NotFoundHandler())
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".sha256sum") {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(strings.Repeat("i", 2048)))
	}))
	defer good.Close()
	s := New(t.TempDir(), "")
	s.Sources = []string{bad.URL, good.URL}
	s.Client = safehttp.New(safehttp.Options{AllowPrivate: true})
	if _, err := s.Get(context.Background(), "geoip.dat", 10*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestAbandonsAStalledSource(t *testing.T) {
	slowAfter, minRate = 300*time.Millisecond, 1<<20
	defer func() { slowAfter, minRate = 20*time.Second, 100<<10 }()
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("x"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer stalled.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".sha256sum") {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(strings.Repeat("s", 2048)))
	}))
	defer good.Close()
	s := New(t.TempDir(), "")
	s.Sources = []string{stalled.URL, good.URL}
	s.Client = safehttp.New(safehttp.Options{AllowPrivate: true})
	start := time.Now()
	if _, err := s.Get(context.Background(), "geosite.dat", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("stalled source held the download for %s", time.Since(start))
	}
}
