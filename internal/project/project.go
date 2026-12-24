// Package project resolves and vets the host folder shared with a sandbox.
package project

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Resolve returns the absolute, symlink-free path of dir, or an error when
// sharing it would expose the home folder or one of the protected folders.
func Resolve(dir string, protected ...string) (string, error) {
	path, err := Canonical(dir)
	if err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if inside(path, home) {
		return "", fmt.Errorf("refusing to share %s: it contains your home folder", path)
	}
	for _, p := range protected {
		// A protected folder that does not exist yet still counts: an agent
		// that can write to its parent could create it.
		if c, err := Canonical(p); err == nil {
			p = c
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if inside(path, p) || inside(p, path) {
			return "", fmt.Errorf("refusing to share %s: it overlaps the protected folder %s", path, p)
		}
	}
	return path, nil
}

// Canonical returns the absolute, symlink-free path of an existing folder.
func Canonical(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	path, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", path)
	}
	return path, nil
}

// Contains reports whether the existing folder dir is root or inside it.
func Contains(root, dir string) bool {
	return inside(root, dir)
}

// inside walks up from dir looking for root. It compares file identity, not
// text, because macOS paths are usually case-insensitive.
func inside(root, dir string) bool {
	want, err := os.Stat(root)
	if err != nil {
		return false
	}
	for {
		if got, err := os.Stat(dir); err == nil && os.SameFile(want, got) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// SandboxPrefix starts the name of every sandbox crisol owns.
const SandboxPrefix = "crisol-"

// SandboxName is stable for an agent and resolved project path.
func SandboxName(agent, path string) string {
	sum := sha256.Sum256([]byte(path))
	var slug strings.Builder
	for _, r := range strings.ToLower(filepath.Base(path)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			slug.WriteRune(r)
		} else if s := slug.String(); s != "" && !strings.HasSuffix(s, "-") {
			slug.WriteByte('-')
		}
	}
	s := slug.String()
	if len(s) > 20 {
		s = s[:20]
	}
	if s = strings.Trim(s, "-"); s == "" {
		s = "project"
	}
	return SandboxPrefix + agent + "-" + s + "-" + hex.EncodeToString(sum[:4])
}
