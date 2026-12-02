package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/audit"
	"mahiru/internal/httpx"
	"mahiru/internal/version"
	"mahiru/pkg/safehttp"
)

// Panel online update. The panel runs unprivileged, so it never replaces its
// own binary: it writes the wanted version to <data>/update/request, a
// systemd path unit (installed by scripts/mahiru.sh) starts a root oneshot
// that runs `mahiru update` — database backup, checksum-verified download
// from the GitHub release, restart, rollback when the new version does not
// come up — and its output lands in <data>/update/log and status.

// ReleaseAPI is where the latest panel release is looked up.
var ReleaseAPI = "https://api.github.com/repos/qixishunzi/Mahiru/releases/latest"

var reVersion = regexp.MustCompile(`^v[0-9][0-9A-Za-z.+-]{0,40}$`)

// releaseClient fetches ReleaseAPI (tests point it at a local server).
var releaseClient = func() *safehttp.Client {
	return safehttp.New(safehttp.Options{Timeout: 20 * time.Second, MaxBodyBytes: 1 << 20})
}

type releaseInfo struct {
	Version     string    `json:"version"`
	Name        string    `json:"name"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
}

type relEntry struct {
	info    *releaseInfo
	err     error
	checked time.Time
}

var (
	relMu    sync.Mutex
	relCache = map[string]*relEntry{}
)

// latestRelease asks GitHub for the latest release at api (cached for 10
// minutes, a failure for 30 seconds; force skips the cache). The request
// outlives the caller's: a page reloaded mid-check must not leave a
// "context canceled" behind for everyone.
func latestRelease(ctx context.Context, api string, force bool) (*releaseInfo, error) {
	relMu.Lock()
	defer relMu.Unlock()
	e := relCache[api]
	if e == nil {
		e = &relEntry{}
		relCache[api] = e
	}
	ttl := 10 * time.Minute
	if e.err != nil {
		ttl = 30 * time.Second
	}
	if !force && time.Since(e.checked) < ttl {
		return e.info, e.err
	}
	body, _, code, err := releaseClient().Get(context.WithoutCancel(ctx), api, map[string]string{"Accept": "application/vnd.github+json"})
	e.checked = time.Now()
	switch {
	case err != nil:
		e.info, e.err = nil, err
	case code == http.StatusNotFound:
		e.info, e.err = nil, errors.New("no release has been published yet")
	case code != http.StatusOK:
		e.info, e.err = nil, fmt.Errorf("GitHub answered HTTP %d", code)
	default:
		var r struct {
			TagName     string    `json:"tag_name"`
			Name        string    `json:"name"`
			Body        string    `json:"body"`
			HTMLURL     string    `json:"html_url"`
			PublishedAt time.Time `json:"published_at"`
		}
		if err := json.Unmarshal(body, &r); err != nil || !reVersion.MatchString(r.TagName) {
			e.info, e.err = nil, errors.New("unexpected answer from GitHub")
		} else {
			if len(r.Body) > 8000 {
				r.Body = r.Body[:8000]
			}
			e.info, e.err = &releaseInfo{Version: r.TagName, Name: r.Name, Notes: r.Body, URL: r.HTMLURL, PublishedAt: r.PublishedAt}, nil
		}
	}
	return e.info, e.err
}

// updateDir is where the panel leaves its request (it owns the directory).
func (m *module) updateDir() string { return filepath.Join(m.d.Cfg.DataDir, "update") }

// stateDir is where the root updater keeps its status and log: a directory
// of root's next to the data directory (/var/lib/mahiru-update), which the
// panel only reads. MAHIRU_UPDATE_STATE_DIR overrides it.
func (m *module) stateDir() string {
	if v := os.Getenv("MAHIRU_UPDATE_STATE_DIR"); v != "" {
		return v
	}
	return filepath.Clean(m.d.Cfg.DataDir) + "-update"
}

// updaterState is what the panel knows about the updater on this machine.
type updaterState struct {
	Installed bool   `json:"installed"` // mahiru-update.path present (installed by `mahiru update` / install)
	Pending   bool   `json:"pending"`   // a request waits for the updater
	Status    string `json:"status"`    // "" | running | ok | failed (last run)
	Log       string `json:"log"`
}

func (m *module) updater() updaterState {
	dir, state := m.updateDir(), m.stateDir()
	var st updaterState
	if _, err := os.Stat(filepath.Join(state, ".enabled")); err == nil {
		st.Installed = true
	}
	if _, err := os.Lstat(filepath.Join(dir, "request")); err == nil {
		st.Pending = true
	}
	if b, err := os.ReadFile(filepath.Join(state, "status")); err == nil {
		st.Status = strings.TrimSpace(string(b))
	}
	if st.Pending && st.Status != "running" {
		st.Status = "queued" // what is on disk belongs to the previous request
		return st
	}
	if b, err := os.ReadFile(filepath.Join(state, "log")); err == nil {
		if len(b) > 64<<10 {
			b = b[len(b)-64<<10:]
		}
		st.Log = stripANSI(string(b))
	}
	return st
}

var reANSI = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func stripANSI(s string) string { return reANSI.ReplaceAllString(s, "") }

// panelStatus: current version, the latest release and the updater.
func (m *module) panelStatus(c *gin.Context) error {
	force := c.Query("refresh") == "1"
	out := gin.H{"current": version.Version, "updater": m.updater()}
	rel, err := latestRelease(c.Request.Context(), ReleaseAPI, force)
	if err != nil {
		out["check_error"] = err.Error()
	} else {
		out["latest"] = rel
		out["available"] = rel.Version != version.Version && version.Version != "dev"
	}
	httpx.OK(c, out)
	return nil
}

// panelUpdate asks the updater for a panel version ("" = the latest release;
// the agent program follows), or with target "agent" for the latest agent
// program only (installed again when it is already current).
func (m *module) panelUpdate(c *gin.Context) error {
	var in struct {
		Version   string `json:"version"`
		Target    string `json:"target"`    // "" / "panel" | "agent"
		Reinstall bool   `json:"reinstall"` // panel: install the latest release again
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	v := strings.TrimSpace(in.Version)
	switch in.Target {
	case "agent":
		v = "agent"
	case "", "panel":
		if v == "" {
			v = "latest"
		}
		if v != "latest" && !reVersion.MatchString(v) {
			return httpx.InvalidField("version", "a release tag like v1.2.3")
		}
		if in.Reinstall && v == "latest" {
			v = "reinstall"
		}
	default:
		return httpx.InvalidField("target", "panel or agent")
	}
	st := m.updater()
	if !st.Installed {
		return httpx.BadRequest("the updater is not installed on this server: run `mahiru update` once as root")
	}
	if st.Pending || st.Status == "running" {
		return httpx.Conflict("an update is already running")
	}
	dir := m.updateDir()
	tmp := filepath.Join(dir, ".request.tmp")
	err := os.WriteFile(tmp, []byte(v+"\n"), 0o640)
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, "request"))
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "updates.panel", ResourceType: "system", Summary: updateSummary(v), Err: err})
	if err != nil {
		return err
	}
	c.JSON(http.StatusAccepted, gin.H{"data": m.updater()})
	return nil
}

func updateSummary(v string) string {
	if v == "agent" {
		return "在线更新 Agent 程序"
	}
	return "在线更新面板到 " + v
}
