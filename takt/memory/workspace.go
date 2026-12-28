package memory

import (
	"context"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
)

// gitTimeout bounds each git query so a hung repository cannot stall a caller.
const gitTimeout = 2 * time.Second

// WorkspaceKey is the single definition of the workspace key of dir: the git
// origin's owner/repository path (so identically named repositories across
// organizations stay distinct), else the repository top level's name, else the
// directory's name, normalized.
func WorkspaceKey(ctx context.Context, dir string) string {
	if out, err := git(ctx, dir, gitRemote, gitGetURL, gitOrigin); err == nil {
		if key := remoteRepoKey(out); key != model.Empty {
			return normalizeKey(key)
		}
	}
	if out, err := git(ctx, dir, model.GitRevParse, gitShowToplevel); err == nil && out != model.Empty {
		return normalizeKey(filepath.Base(out))
	}
	base := filepath.Base(dir)
	if base == model.Empty || base == model.CurrentDir || base == string(filepath.Separator) {
		base = unknownWorkspaceKey
	}
	return normalizeKey(base)
}

// Remote URL syntax remoteRepoKey reads; naming the separators here keeps
// trimming and parsing in agreement.
const (
	gitRepoSuffix    = ".git"
	scpHostSeparator = ':'
)

// remoteRepoKey reduces an origin URL to its repository path: the path after
// the host, whether scheme or scp-like, else the last segment.
func remoteRepoKey(raw string) string {
	trimmed := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(raw), model.Slash), gitRepoSuffix)
	trimmed = strings.TrimRight(trimmed, model.Slash)
	if trimmed == model.Empty {
		return model.Empty
	}
	if strings.Contains(trimmed, model.URLSchemeSeparator) {
		if u, err := url.Parse(trimmed); err == nil {
			if p := strings.Trim(u.Path, model.Slash); p != model.Empty {
				return p
			}
		}
	}
	if idx := strings.IndexByte(trimmed, scpHostSeparator); idx > 0 && !strings.Contains(trimmed[:idx], model.Slash) {
		if p := strings.Trim(trimmed[idx+1:], model.Slash); p != model.Empty {
			return p
		}
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool { return string(r) == model.Slash || r == scpHostSeparator })
	if len(parts) > 0 {
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return model.Empty
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	gitPath, err := exec.LookPath(model.GitBinary)
	if err != nil {
		return model.Empty, err
	}
	out, err := exec.CommandContext(ctx, gitPath, append([]string{model.GitFlagDir, dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

func normalizeKey(p string) string {
	n := strings.TrimSpace(strings.ToLower(p))
	if n == model.Empty {
		return unknownWorkspaceKey
	}
	return n
}
