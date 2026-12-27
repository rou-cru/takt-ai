// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package vfs

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
)

// sensitiveClassifier is the single classifier for secret paths across VFS
// reads, staging, claims, native inspection, path-guard, and shell confinement.
// It evaluates the path itself against the static sensitive-path definition
// (model.MatchesSensitivePath) and the user's home credential stores, so every
// decision reads the current path and no snapshot.
type sensitiveClassifier struct {
	rootDir     string
	homeDir     string
	homeSecrets []string
	sandbox     bool
}

func loadSensitiveClassifier(rootDir string) sensitiveClassifier {
	canonRoot := rootDir
	if canonRoot != model.Empty {
		if resolved, rerr := canonicalPathInRoot(model.Empty, canonRoot); rerr == nil && resolved != model.Empty {
			canonRoot = resolved
		}
	}
	var homeDir string
	var homeSecrets []string
	if realHome, herr := os.UserHomeDir(); herr == nil && realHome != model.Empty {
		canonHome, cerr := canonicalPathInRoot(model.Empty, realHome)
		if cerr != nil || canonHome == model.Empty {
			canonHome = filepath.Clean(realHome)
		}
		homeDir = canonHome
		seen := make(map[string]bool)
		addHome := func(p string) {
			cleaned := filepath.Clean(p)
			key := strings.ToLower(filepath.ToSlash(cleaned))
			if cleaned == model.Empty || seen[key] {
				return
			}
			seen[key] = true
			homeSecrets = append(homeSecrets, cleaned)
		}
		for _, rel := range model.HomeSecretPaths() {
			lexical := filepath.Join(canonHome, filepath.FromSlash(rel))
			addHome(lexical)
			if resolved, rerr := canonicalPathInRoot(model.Empty, lexical); rerr == nil && resolved != model.Empty {
				addHome(resolved)
			}
		}
	}
	return sensitiveClassifier{rootDir: canonRoot, homeDir: homeDir, homeSecrets: homeSecrets, sandbox: model.IsSandboxBoundary()}
}

// sensitiveInspection reports whether workspace-relative rel is secret.
func (c sensitiveClassifier) sensitiveInspection(rel string, isDir bool) bool {
	cleaned := path.Clean(filepath.ToSlash(rel))
	if cleaned == model.Empty || cleaned == model.CurrentDir {
		return false
	}
	if c.matchesWorkspaceEntry(cleaned, isDir) {
		return true
	}
	return c.rootDir != model.Empty && c.isHomeSecretAbs(filepath.Join(c.rootDir, filepath.FromSlash(cleaned)))
}

// sensitiveAbsolute reports whether absolute path abs is secret. Inside the
// workspace only the workspace-relative part is matched, so the directories
// holding the workspace never classify its files.
func (c sensitiveClassifier) sensitiveAbsolute(abs string, isDir bool) bool {
	if abs == model.Empty {
		return false
	}
	if c.isHomeSecretAbs(abs) {
		return true
	}
	if c.rootDir != model.Empty {
		if rel, err := filepath.Rel(c.rootDir, abs); err == nil && filepath.IsLocal(rel) {
			return c.matchesWorkspaceEntry(filepath.ToSlash(rel), isDir)
		}
		if model.MatchesCredentialStore(filepath.ToSlash(abs), isDir) {
			return true
		}
		// Resolve the parent directory so a symlinked workspace root (e.g.
		// /var -> /private/var on macOS) still matches the canonical rootDir
		// while preserving the requested leaf name for symlink checks.
		if parent, err := canonicalPathInRoot(model.Empty, filepath.Dir(abs)); err == nil {
			cand := filepath.Join(parent, filepath.Base(abs))
			if rel, err := filepath.Rel(c.rootDir, cand); err == nil && filepath.IsLocal(rel) {
				return c.matchesWorkspaceEntry(filepath.ToSlash(rel), isDir)
			}
		}
	}
	return model.MatchesSensitiveEntry(filepath.ToSlash(abs), isDir)
}

func (c sensitiveClassifier) matchesWorkspaceEntry(rel string, isDir bool) bool {
	if c.sandbox {
		return model.MatchesCredentialStore(rel, isDir)
	}
	return model.MatchesSensitiveEntry(rel, isDir)
}

// sensitiveResource classifies an arbitrary resource path (workspace-relative,
// absolute, or tilde-prefixed) as requested and as resolved, so a symlink
// neither hides a secret target nor launders a secret name.
func (c sensitiveClassifier) sensitiveResource(raw string) (bool, error) {
	cleanLexical, err := c.lexicalPath(raw)
	if err != nil {
		return false, err
	}
	lexInfo, lexErr := os.Stat(cleanLexical)
	if c.sensitiveAbsolute(cleanLexical, lexErr == nil && lexInfo.IsDir()) {
		return true, nil
	}
	resolved, err := c.resolveResource(raw)
	if err != nil {
		return false, err
	}
	resInfo, resErr := os.Stat(resolved)
	return c.sensitiveAbsolute(resolved, resErr == nil && resInfo.IsDir()), nil
}

func (c sensitiveClassifier) lexicalPath(raw string) (string, error) {
	lexical := expandTilde(raw, c.homeDir)
	if !filepath.IsAbs(lexical) && c.rootDir != model.Empty {
		lexical = c.rootDir + string(filepath.Separator) + lexical
	}
	if !slices.Contains(strings.Split(filepath.ToSlash(lexical), model.Slash), model.ParentDir) {
		return filepath.Clean(lexical), nil
	}
	trimmed := strings.TrimRight(lexical, pathSeparators)
	idx := strings.LastIndexAny(trimmed, pathSeparators)
	if idx < 0 {
		return filepath.Clean(lexical), nil
	}
	base := trimmed[idx+1:]
	if base == model.CurrentDir || base == model.ParentDir {
		return canonicalPathInRoot(model.Empty, trimmed)
	}
	parent := trimmed[:idx]
	if parent == model.Empty {
		parent = string(filepath.Separator)
	}
	canonParent, err := canonicalPathInRoot(model.Empty, parent)
	if err != nil {
		return model.Empty, err
	}
	return filepath.Join(canonParent, base), nil
}

func (c sensitiveClassifier) resolveResource(raw string) (string, error) {
	expanded := expandTilde(raw, c.homeDir)
	return canonicalPathInRoot(c.rootDir, expanded)
}

func (c sensitiveClassifier) isHomeSecretAbs(abs string) bool {
	if abs == model.Empty || len(c.homeSecrets) == 0 {
		return false
	}
	cleaned := filepath.Clean(abs)
	for _, secret := range c.homeSecrets {
		if pathWithinFold(cleaned, secret) {
			return true
		}
	}
	return false
}

func expandTilde(raw, homeDir string) string {
	if homeDir == model.Empty {
		return raw
	}
	if raw == homeAlias {
		return homeDir
	}
	if strings.HasPrefix(raw, homeAliasPrefix) {
		return filepath.Join(homeDir, filepath.FromSlash(strings.TrimPrefix(raw, homeAliasPrefix)))
	}
	return raw
}

func pathWithinFold(target, base string) bool {
	t := strings.ToLower(filepath.ToSlash(filepath.Clean(target)))
	b := strings.ToLower(filepath.ToSlash(filepath.Clean(base)))
	if t == b {
		return true
	}
	if b == model.Slash {
		return strings.HasPrefix(t, model.Slash)
	}
	return strings.HasPrefix(t, b+model.Slash)
}

func (f *FS) sensitiveClassifier() sensitiveClassifier {
	return loadSensitiveClassifier(f.rootDir)
}
