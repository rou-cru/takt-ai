package memory

import (
	"context"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// gitTimeout bounds each git query so a hung repository cannot stall a caller.
const gitTimeout = 2 * time.Second

// WorkspaceKey is the single definition of the workspace key of dir: the git
// origin's owner/repository path (so identically named repositories across
// organizations stay distinct), else the repository top level's name, else the
// directory's name, normalized.
func WorkspaceKey(ctx context.Context, dir string) string {
	if out, err := git(ctx, dir, "remote", "get-url", "origin"); err == nil {
		if key := remoteRepoKey(out); key != "" {
			return normalizeKey(key)
		}
	}
	if out, err := git(ctx, dir, "rev-parse", "--show-toplevel"); err == nil && out != "" {
		return normalizeKey(filepath.Base(out))
	}
	base := filepath.Base(dir)
	if base == "" || base == "." || base == string(filepath.Separator) {
		base = "unknown"
	}
	return normalizeKey(base)
}

// Remote URL syntax remoteRepoKey reads: a URL with a scheme, an scp-like
// "host:path", or a plain path, optionally ending in the repository suffix.
const (
	gitRepoSuffix       = ".git"
	remotePathSeparator = "/"
	urlSchemeSeparator  = "://"
	scpHostSeparator    = ':'
)

// remoteRepoKey returns the repository path of an origin URL: the URL path
// with a scheme, the path after the host of an scp-like remote, else the last
// path segment.
func remoteRepoKey(raw string) string {
	trimmed := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(raw), remotePathSeparator), gitRepoSuffix)
	trimmed = strings.TrimRight(trimmed, remotePathSeparator)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, urlSchemeSeparator) {
		if u, err := url.Parse(trimmed); err == nil {
			if p := strings.Trim(u.Path, remotePathSeparator); p != "" {
				return p
			}
		}
	}
	if idx := strings.IndexByte(trimmed, scpHostSeparator); idx > 0 && !strings.Contains(trimmed[:idx], remotePathSeparator) {
		if p := strings.Trim(trimmed[idx+1:], remotePathSeparator); p != "" {
			return p
		}
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool { return string(r) == remotePathSeparator || r == scpHostSeparator })
	if len(parts) > 0 {
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return ""
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, gitPath, append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

func normalizeKey(p string) string {
	n := strings.TrimSpace(strings.ToLower(p))
	if n == "" {
		return "unknown"
	}
	return n
}
