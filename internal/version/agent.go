package version

import (
	"os"
	"path/filepath"
	"strings"
)

// AgentBundle is the version of the agent binaries in dir (the panel's agent
// binary directory), read from the VERSION file that the install script and
// `make agent` write next to them. "" when unknown.
func AgentBundle(dir string) string {
	if dir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(b))
	if len(v) > 64 || strings.ContainsAny(v, " \t\r\n") {
		return ""
	}
	return v
}
