package node

import "testing"

func TestValidHost(t *testing.T) {
	for h, want := range map[string]bool{
		"1.2.3.4":             true,
		"2001:db8::1":         true,
		"node.example.com":    true,
		"my-home.ddns.net":    true,
		"localhost":           true,
		"https://example.com": false,
		"example.com:443":     false,
		"example.com/path":    false,
		"exa mple.com":        false,
		"-bad.example.com":    false,
		"example..com":        false,
		"1.2.3.999":           false,
		"[2001:db8::1]":       false,
		"例子.com":              false,
	} {
		if got := ValidHost(h); got != want {
			t.Errorf("ValidHost(%q) = %v, want %v", h, got, want)
		}
	}
}
