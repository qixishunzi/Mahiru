package version

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type bundleEntry struct {
	size int64
	mod  time.Time
	ver  string
}

var bundleCache struct {
	sync.Mutex
	m map[string]bundleEntry
}

// AgentBundle is the version of the agent binaries in dir (the panel's agent
// binary directory), read from the VERSION file that the install script and
// `make agent` write next to them. "" when unknown. Cached by file size and
// modification time so server listings do not re-read disk per row.
func AgentBundle(dir string) string {
	if dir == "" {
		return ""
	}
	p := filepath.Join(dir, "VERSION")
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		bundleCache.Lock()
		delete(bundleCache.m, p)
		bundleCache.Unlock()
		return ""
	}
	bundleCache.Lock()
	defer bundleCache.Unlock()
	if c, ok := bundleCache.m[p]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.ver
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(b))
	if len(v) > 64 || strings.ContainsAny(v, " \t\r\n") {
		v = ""
	}
	if bundleCache.m == nil {
		bundleCache.m = map[string]bundleEntry{}
	}
	bundleCache.m[p] = bundleEntry{size: st.Size(), mod: st.ModTime(), ver: v}
	return v
}
