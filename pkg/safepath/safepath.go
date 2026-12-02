// Package safepath joins untrusted path components under a root directory
// and rejects anything that would escape it.
package safepath

import (
	"errors"
	"path/filepath"
	"strings"
)

// ErrEscape is returned when the joined path leaves the root.
var ErrEscape = errors.New("safepath: path escapes root")

// Join returns root/name after verifying the result stays within root.
func Join(root string, name ...string) (string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	parts := append([]string{rootAbs}, name...)
	p := filepath.Clean(filepath.Join(parts...))
	rel, err := filepath.Rel(rootAbs, p)
	if err != nil {
		return "", ErrEscape
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", ErrEscape
	}
	return p, nil
}

// CleanName validates a single file name component (no separators, no dots-only).
func CleanName(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`+"\x00") {
		return "", ErrEscape
	}
	return name, nil
}
