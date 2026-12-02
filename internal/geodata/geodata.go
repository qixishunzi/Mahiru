// Package geodata keeps Xray's geo databases (geoip.dat, geosite.dat) for the
// agents. geoip:/geosite: routing and DNS rules need them on every server;
// the panel downloads one copy (from the first source that answers), refreshes it
// weekly and serves it to authenticated agents, which fetch it only when their
// configuration uses such rules. An operator may also place the files in the
// directory by hand (for panels without access to the source).
package geodata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mahiru/pkg/safehttp"
)

// DefaultSources serve geoip.dat and geosite.dat (the v2fly lists plus
// common extras such as category-ads-all and openai): the release branch on
// jsDelivr's endpoints first (its Cloudflare-backed ones are also fast from
// mainland China, where GitHub downloads often stall), then the GitHub
// release itself. A source that stalls is abandoned for the next one.
var DefaultSources = []string{
	"https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release",
	"https://testingcf.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release",
	"https://gcore.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release",
	"https://fastly.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release",
	"https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download",
}

// A download slower than minRate once slowAfter has passed is abandoned.
var (
	slowAfter = 20 * time.Second
	minRate   = int64(100 << 10) // bytes per second
)

// Files are the databases served to agents.
var Files = []string{"geoip.dat", "geosite.dat"}

// Valid reports whether name is a served database.
func Valid(name string) bool {
	for _, f := range Files {
		if f == name {
			return true
		}
	}
	return false
}

// ErrPending: the file is being downloaded; ask again shortly.
var ErrPending = errors.New("geo database is being downloaded")

// File is a cached database.
type File struct {
	Path    string
	SHA256  string
	ModTime time.Time
}

// Store is the panel's copy of the databases.
type Store struct {
	Dir     string
	Sources []string      // base URLs tried in order
	MaxAge  time.Duration // refresh after (default 7 days)
	Client  *safehttp.Client

	mu      sync.Mutex
	sums    map[string]string // path|size|mtime -> sha256
	running map[string]chan struct{}
	lastErr map[string]error
	lastTry map[string]time.Time
}

// New creates a store in dir fetching from baseURL ("" = DefaultSources).
func New(dir, baseURL string) *Store {
	src := DefaultSources
	if baseURL != "" {
		src = []string{strings.TrimSuffix(baseURL, "/")}
	}
	return &Store{
		Dir: dir, Sources: src, MaxAge: 7 * 24 * time.Hour,
		Client: safehttp.New(safehttp.Options{Timeout: 3 * time.Minute, MaxBodyBytes: 128 << 20, MaxRedirects: 5}),
	}
}

// Get returns a database, downloading it when missing (waiting up to wait for
// the download, then ErrPending). An outdated copy is returned at once while
// a refresh runs in the background.
func (s *Store) Get(ctx context.Context, name string, wait time.Duration) (File, error) {
	if !Valid(name) {
		return File{}, fmt.Errorf("unknown geo database %q", name)
	}
	p := filepath.Join(s.Dir, name)
	if f, ok := s.local(p); ok {
		if time.Since(f.ModTime) > s.MaxAge {
			s.start(name)
		}
		return f, nil
	}
	done := s.start(name)
	if done == nil { // recently failed
		return File{}, s.failure(name)
	}
	select {
	case <-done:
	case <-time.After(wait):
		return File{}, ErrPending
	case <-ctx.Done():
		return File{}, ctx.Err()
	}
	if f, ok := s.local(p); ok {
		return f, nil
	}
	return File{}, s.failure(name)
}

// RefreshStale refreshes outdated databases (run periodically).
func (s *Store) RefreshStale() {
	for _, name := range Files {
		if f, ok := s.local(filepath.Join(s.Dir, name)); ok && time.Since(f.ModTime) > s.MaxAge {
			s.start(name)
		}
	}
}

func (s *Store) failure(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.lastErr[name]; err != nil {
		return fmt.Errorf("the panel could not download %s: %v (set agent.geodata_url, or place the file in %s)", name, err, s.Dir)
	}
	return fmt.Errorf("%s is not available on the panel", name)
}

// start begins a download unless one is running; it returns the channel
// closed when that download ends, or nil when the last attempt failed less
// than ten minutes ago.
func (s *Store) start(name string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running, s.lastErr, s.lastTry = map[string]chan struct{}{}, map[string]error{}, map[string]time.Time{}
	}
	if ch, ok := s.running[name]; ok {
		return ch
	}
	if s.lastErr[name] != nil && time.Since(s.lastTry[name]) < 10*time.Minute {
		return nil
	}
	ch := make(chan struct{})
	s.running[name] = ch
	s.lastTry[name] = time.Now()
	go func() {
		err := s.download(name)
		if err != nil {
			slog.Warn("geo database download failed", "file", name, "err", err)
		} else {
			slog.Info("geo database downloaded", "file", name)
		}
		s.mu.Lock()
		s.lastErr[name] = err
		delete(s.running, name)
		s.mu.Unlock()
		close(ch)
	}()
	return ch
}

// download tries each source in turn.
func (s *Store) download(name string) error {
	var errs []string
	for _, src := range s.Sources {
		err := s.downloadFrom(src, name)
		if err == nil {
			return nil
		}
		errs = append(errs, src+": "+err.Error())
	}
	return errors.New(strings.Join(errs, "; "))
}

func (s *Store) downloadFrom(base, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	body, err := s.fetch(ctx, cancel, base+"/"+name)
	if err != nil {
		return err
	}
	if len(body) < 1024 {
		return fmt.Errorf("file too small (%d bytes)", len(body))
	}
	sum := sha256.Sum256(body)
	got := hex.EncodeToString(sum[:])
	// releases that publish <file>.sha256sum are checked against it
	if sb, _, c, err := s.Client.Get(ctx, base+"/"+name+".sha256sum", nil); err == nil && c == http.StatusOK {
		if want := strings.Fields(string(sb)); len(want) > 0 && len(want[0]) == 64 && !strings.EqualFold(want[0], got) {
			return errors.New("checksum mismatch")
		}
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(s.Dir, name)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// fetch downloads url, giving up when it is slower than minRate after
// slowAfter (a stalled mirror must not hold up the next source).
func (s *Store) fetch(ctx context.Context, cancel context.CancelFunc, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var (
		got   int64
		slow  bool
		mu    sync.Mutex
		start = time.Now()
	)
	watch := time.AfterFunc(slowAfter, func() {
		mu.Lock()
		defer mu.Unlock()
		if float64(got) < float64(minRate)*slowAfter.Seconds() {
			slow = true
			cancel()
		}
	})
	defer watch.Stop()
	var buf []byte
	chunk := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(chunk)
		buf = append(buf, chunk[:n]...)
		mu.Lock()
		got += int64(n)
		mu.Unlock()
		if int64(len(buf)) > 128<<20 {
			return nil, safehttp.ErrTooLarge
		}
		if rerr == io.EOF {
			return buf, nil
		}
		if rerr != nil {
			mu.Lock()
			defer mu.Unlock()
			if slow {
				return nil, fmt.Errorf("too slow (%d bytes in %s)", got, time.Since(start).Round(time.Second))
			}
			return nil, rerr
		}
	}
}

// local returns the cached file with its checksum (cached by size and time).
func (s *Store) local(p string) (File, bool) {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() < 1024 {
		return File{}, false
	}
	key := fmt.Sprintf("%s|%d|%d", p, st.Size(), st.ModTime().UnixNano())
	s.mu.Lock()
	sum, ok := s.sums[key]
	s.mu.Unlock()
	if !ok {
		f, err := os.Open(p)
		if err != nil {
			return File{}, false
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return File{}, false
		}
		sum = hex.EncodeToString(h.Sum(nil))
		s.mu.Lock()
		if s.sums == nil {
			s.sums = map[string]string{}
		}
		s.sums[key] = sum
		s.mu.Unlock()
	}
	return File{Path: p, SHA256: sum, ModTime: st.ModTime()}, true
}
