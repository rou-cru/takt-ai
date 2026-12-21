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
}

func loadSensitiveClassifier(rootDir string) sensitiveClassifier {
	canonRoot := rootDir
	if canonRoot != "" {
		if resolved, rerr := canonicalPathInRoot("", canonRoot); rerr == nil && resolved != "" {
			canonRoot = resolved
		}
	}
	var homeDir string
	var homeSecrets []string
	if realHome, herr := os.UserHomeDir(); herr == nil && realHome != "" {
		canonHome, cerr := canonicalPathInRoot("", realHome)
		if cerr != nil || canonHome == "" {
			canonHome = filepath.Clean(realHome)
		}
		homeDir = canonHome
		seen := make(map[string]bool)
		addHome := func(p string) {
			cleaned := filepath.Clean(p)
			key := strings.ToLower(filepath.ToSlash(cleaned))
			if cleaned == "" || seen[key] {
				return
			}
			seen[key] = true
			homeSecrets = append(homeSecrets, cleaned)
		}
		for _, rel := range model.HomeSecretPaths() {
			lexical := filepath.Join(canonHome, filepath.FromSlash(rel))
			addHome(lexical)
			if resolved, rerr := canonicalPathInRoot("", lexical); rerr == nil && resolved != "" {
				addHome(resolved)
			}
		}
	}
	return sensitiveClassifier{rootDir: canonRoot, homeDir: homeDir, homeSecrets: homeSecrets}
}

// sensitiveInspection reports whether workspace-relative rel is secret.
func (c sensitiveClassifier) sensitiveInspection(rel string, isDir bool) bool {
	cleaned := path.Clean(filepath.ToSlash(rel))
	if cleaned == "" || cleaned == "." {
		return false
	}
	if model.MatchesSensitiveEntry(cleaned, isDir) {
		return true
	}
	return c.rootDir != "" && c.isHomeSecretAbs(filepath.Join(c.rootDir, filepath.FromSlash(cleaned)))
}

// sensitiveAbsolute reports whether absolute path abs is secret. Inside the
// workspace only the workspace-relative part is matched, so the directories
// holding the workspace never classify its files.
func (c sensitiveClassifier) sensitiveAbsolute(abs string, isDir bool) bool {
	if abs == "" {
		return false
	}
	if c.isHomeSecretAbs(abs) {
		return true
	}
	if c.rootDir != "" {
		if rel, err := filepath.Rel(c.rootDir, abs); err == nil && filepath.IsLocal(rel) {
			return model.MatchesSensitiveEntry(filepath.ToSlash(rel), isDir)
		}
	}
	return model.MatchesSensitiveEntry(filepath.ToSlash(abs), isDir)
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
	if !filepath.IsAbs(lexical) && c.rootDir != "" {
		lexical = c.rootDir + string(filepath.Separator) + lexical
	}
	if !slices.Contains(strings.Split(filepath.ToSlash(lexical), "/"), "..") {
		return filepath.Clean(lexical), nil
	}
	trimmed := strings.TrimRight(lexical, `/\`)
	idx := strings.LastIndexAny(trimmed, `/\`)
	if idx < 0 {
		return filepath.Clean(lexical), nil
	}
	base := trimmed[idx+1:]
	if base == "." || base == ".." {
		return canonicalPathInRoot("", trimmed)
	}
	parent := trimmed[:idx]
	if parent == "" {
		parent = string(filepath.Separator)
	}
	canonParent, err := canonicalPathInRoot("", parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(canonParent, base), nil
}

func (c sensitiveClassifier) resolveResource(raw string) (string, error) {
	expanded := expandTilde(raw, c.homeDir)
	return canonicalPathInRoot(c.rootDir, expanded)
}

func (c sensitiveClassifier) isHomeSecretAbs(abs string) bool {
	if abs == "" || len(c.homeSecrets) == 0 {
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
	if homeDir == "" {
		return raw
	}
	if raw == "~" {
		return homeDir
	}
	if strings.HasPrefix(raw, "~/") {
		return filepath.Join(homeDir, filepath.FromSlash(strings.TrimPrefix(raw, "~/")))
	}
	return raw
}

func pathWithinFold(target, base string) bool {
	t := strings.ToLower(filepath.ToSlash(filepath.Clean(target)))
	b := strings.ToLower(filepath.ToSlash(filepath.Clean(base)))
	if t == b {
		return true
	}
	if b == "/" {
		return strings.HasPrefix(t, "/")
	}
	return strings.HasPrefix(t, b+"/")
}

func (f *FS) sensitiveClassifier() sensitiveClassifier {
	return loadSensitiveClassifier(f.rootDir)
}
