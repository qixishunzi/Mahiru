package version

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentBundleCache(t *testing.T) {
	dir := t.TempDir()
	if got := AgentBundle(dir); got != "" {
		t.Fatalf("missing VERSION should return empty, got %q", got)
	}
	p := filepath.Join(dir, "VERSION")
	if err := os.WriteFile(p, []byte("0.2.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := AgentBundle(dir); got != "0.2.1" {
		t.Fatalf("got %q, want 0.2.1", got)
	}
	// Second read hits cache.
	if got := AgentBundle(dir); got != "0.2.1" {
		t.Fatalf("cached read got %q, want 0.2.1", got)
	}
	// Updating VERSION with a newer mtime invalidates the cache.
	if err := os.WriteFile(p, []byte("0.3.0-rc1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(p, future, future)
	if got := AgentBundle(dir); got != "0.3.0-rc1" {
		t.Fatalf("updated VERSION got %q, want 0.3.0-rc1", got)
	}
	// Removing VERSION clears cache and returns empty.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if got := AgentBundle(dir); got != "" {
		t.Fatalf("removed VERSION should return empty, got %q", got)
	}
}
