package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mahiru/pkg/safehttp"
)

// fakeGitHub stands in for the GitHub releases API.
type fakeGitHub struct {
	srv    *httptest.Server
	mu     sync.Mutex
	code   int
	body   string
	hits   int
	accept string
}

func (f *fakeGitHub) set(code int, body string) {
	f.mu.Lock()
	f.code, f.body = code, body
	f.mu.Unlock()
}

func (f *fakeGitHub) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

const releaseOK = `{"tag_name":"v1.2.3","name":"Mahiru v1.2.3","body":"notes","html_url":"https://example.invalid/r","published_at":"2026-12-01T00:00:00Z"}`

// newFakeGitHub points ReleaseAPI and releaseClient at a local server and
// empties the release cache; both are restored when the test ends.
func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{code: 200, body: releaseOK}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits++
		f.accept = r.Header.Get("Accept")
		code, body := f.code, f.body
		f.mu.Unlock()
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body)) // the client sees a short body at worst
	}))
	t.Cleanup(f.srv.Close)
	oldAPI, oldClient := ReleaseAPI, releaseClient
	ReleaseAPI = f.srv.URL
	releaseClient = func() *safehttp.Client { return safehttp.New(safehttp.Options{AllowPrivate: true}) }
	resetReleaseCache()
	t.Cleanup(func() {
		ReleaseAPI, releaseClient = oldAPI, oldClient
		resetReleaseCache()
	})
	return f
}

func resetReleaseCache() {
	relMu.Lock()
	relCache = map[string]*relEntry{}
	relMu.Unlock()
}

// age moves the last check of api back by d.
func age(api string, d time.Duration) {
	relMu.Lock()
	relCache[api].checked = time.Now().Add(-d)
	relMu.Unlock()
}

func TestLatestReleaseParsesAnswer(t *testing.T) {
	f := newFakeGitHub(t)
	long := strings.Repeat("n", 9000)
	f.set(200, `{"tag_name":"v2.0.0-rc.1","name":"RC","body":"`+long+`","html_url":"https://example.invalid/rc","published_at":"2026-11-30T12:00:00Z"}`)
	r, err := latestRelease(context.Background(), ReleaseAPI, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "v2.0.0-rc.1" || r.Name != "RC" || r.URL != "https://example.invalid/rc" ||
		!r.PublishedAt.Equal(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v", r)
	}
	if len(r.Notes) != 8000 {
		t.Fatalf("notes are capped at 8000 bytes, got %d", len(r.Notes))
	}
	if f.accept != "application/vnd.github+json" {
		t.Fatalf("Accept %q", f.accept)
	}
}

func TestLatestReleaseErrors(t *testing.T) {
	f := newFakeGitHub(t)
	for _, c := range []struct {
		code int
		body string
		want string
	}{
		{404, `{"message":"Not Found"}`, "no release has been published yet"},
		{500, `oops`, "GitHub answered HTTP 500"},
		{403, `{"message":"API rate limit exceeded"}`, "GitHub answered HTTP 403"},
		{200, `not json`, "unexpected answer from GitHub"},
		{200, `{"tag_name":""}`, "unexpected answer from GitHub"},
		{200, `{"tag_name":"1.2.3"}`, "unexpected answer from GitHub"}, // no leading v
	} {
		f.set(c.code, c.body)
		r, err := latestRelease(context.Background(), ReleaseAPI, true)
		if err == nil || err.Error() != c.want || r != nil {
			t.Errorf("%d %s: got %+v, %v; want %q", c.code, c.body, r, err, c.want)
		}
	}
	// the API cannot be reached at all
	f.srv.Close()
	if _, err := latestRelease(context.Background(), ReleaseAPI, true); err == nil {
		t.Fatal("an unreachable API must be reported")
	}
}

// A release is cached for 10 minutes; force skips the cache.
func TestLatestReleaseCache(t *testing.T) {
	f := newFakeGitHub(t)
	ctx := context.Background()
	if _, err := latestRelease(ctx, ReleaseAPI, false); err != nil {
		t.Fatal(err)
	}
	f.set(200, strings.Replace(releaseOK, "v1.2.3", "v1.2.4", 1))
	r, err := latestRelease(ctx, ReleaseAPI, false)
	if err != nil || r.Version != "v1.2.3" || f.count() != 1 {
		t.Fatalf("cache hit expected: %+v %v, %d requests", r, err, f.count())
	}
	age(ReleaseAPI, 9*time.Minute)
	if r, _ := latestRelease(ctx, ReleaseAPI, false); r.Version != "v1.2.3" || f.count() != 1 {
		t.Fatalf("still fresh after 9 minutes: %+v, %d requests", r, f.count())
	}
	age(ReleaseAPI, 11*time.Minute)
	if r, _ := latestRelease(ctx, ReleaseAPI, false); r.Version != "v1.2.4" || f.count() != 2 {
		t.Fatalf("stale after 11 minutes: %+v, %d requests", r, f.count())
	}
	f.set(200, strings.Replace(releaseOK, "v1.2.3", "v1.2.5", 1))
	if r, _ := latestRelease(ctx, ReleaseAPI, true); r.Version != "v1.2.5" || f.count() != 3 {
		t.Fatalf("force must ask again: %+v, %d requests", r, f.count())
	}
}

// A failure is remembered for 30 seconds only, so a GitHub hiccup does not
// hide a release for ten minutes.
func TestLatestReleaseFailureCachedBriefly(t *testing.T) {
	f := newFakeGitHub(t)
	ctx := context.Background()
	f.set(502, "bad gateway")
	if _, err := latestRelease(ctx, ReleaseAPI, false); err == nil {
		t.Fatal("502 must fail")
	}
	f.set(200, releaseOK)
	if _, err := latestRelease(ctx, ReleaseAPI, false); err == nil || f.count() != 1 {
		t.Fatalf("failure cached briefly: %v, %d requests", err, f.count())
	}
	age(ReleaseAPI, 20*time.Second)
	if _, err := latestRelease(ctx, ReleaseAPI, false); err == nil || f.count() != 1 {
		t.Fatalf("still cached after 20s: %v, %d requests", err, f.count())
	}
	age(ReleaseAPI, 31*time.Second)
	r, err := latestRelease(ctx, ReleaseAPI, false)
	if err != nil || r.Version != "v1.2.3" || f.count() != 2 {
		t.Fatalf("asked again after 31s: %+v %v, %d requests", r, err, f.count())
	}
}

// A caller that went away (page reloaded mid-check) must not leave
// "context canceled" in the cache for everyone.
func TestLatestReleaseCanceledCaller(t *testing.T) {
	f := newFakeGitHub(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := latestRelease(ctx, ReleaseAPI, false)
	if err != nil || r == nil || r.Version != "v1.2.3" {
		t.Fatalf("canceled caller: %+v %v", r, err)
	}
	r, err = latestRelease(context.Background(), ReleaseAPI, false)
	if err != nil || r.Version != "v1.2.3" || f.count() != 1 {
		t.Fatalf("cache after canceled caller: %+v %v, %d requests", r, err, f.count())
	}
}

// Each API URL has its own cache entry.
func TestLatestReleaseCachePerAPI(t *testing.T) {
	f := newFakeGitHub(t)
	ctx := context.Background()
	if _, err := latestRelease(ctx, f.srv.URL+"/a", false); err != nil {
		t.Fatal(err)
	}
	f.set(404, "{}")
	if _, err := latestRelease(ctx, f.srv.URL+"/b", false); err == nil {
		t.Fatal("b has no release")
	}
	if r, err := latestRelease(ctx, f.srv.URL+"/a", false); err != nil || r.Version != "v1.2.3" {
		t.Fatalf("a keeps its release: %+v %v", r, err)
	}
	if f.count() != 2 {
		t.Fatalf("%d requests", f.count())
	}
}
