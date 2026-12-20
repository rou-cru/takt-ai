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
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
)

// sensitiveClassifier is the single classifier for secret paths across VFS
// reads, staging, claims, native inspection, path-guard, and shell confinement.
// It consults the persisted startup scan result and home credential stores.
type sensitiveClassifier struct {
	rootDir      string
	homeDir      string
	scannedLower map[string]bool
	homeSecrets  []string
}

func loadSensitiveClassifier(rootDir, stateDir string) (sensitiveClassifier, error) {
	scanned, err := loadScannedSecrets(stateDir)
	if err != nil {
		return sensitiveClassifier{}, err
	}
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
	return sensitiveClassifier{
		rootDir:      canonRoot,
		homeDir:      homeDir,
		scannedLower: scanned,
		homeSecrets:  homeSecrets,
	}, nil
}

// sensitiveInspection reports whether workspace-relative rel is secret under
// the single classifier: recorded by the startup secret scan or located inside
// a home credential store.
func (c sensitiveClassifier) sensitiveInspection(rel string, dir bool) bool {
	cleaned := path.Clean(filepath.ToSlash(rel))
	if cleaned == "" || cleaned == "." {
		return false
	}
	if !dir && c.scannedLower[strings.ToLower(cleaned)] {
		return true
	}
	if c.rootDir != "" {
		abs := filepath.Join(c.rootDir, filepath.FromSlash(cleaned))
		if c.isHomeSecretAbs(abs) {
			return true
		}
	}
	return false
}

// sensitiveAbsolute reports whether a canonicalized absolute path is secret:
// located inside a home credential store or a preexisting scanned workspace file.
func (c sensitiveClassifier) sensitiveAbsolute(canonAbs string, dir bool) bool {
	if canonAbs == "" {
		return false
	}
	if c.isHomeSecretAbs(canonAbs) {
		return true
	}
	if c.rootDir != "" {
		if rel, err := filepath.Rel(c.rootDir, canonAbs); err == nil && rel != "." && filepath.IsLocal(rel) {
			return !dir && c.scannedLower[strings.ToLower(filepath.ToSlash(rel))]
		}
	}
	return false
}

// sensitiveResource resolves an arbitrary resource path (workspace-relative,
// absolute, or tilde-prefixed) and classifies it through the single classifier.
func (c sensitiveClassifier) sensitiveResource(raw string) (bool, error) {
	resolved, err := c.resolveResource(raw)
	if err != nil {
		return false, err
	}
	if c.isHomeSecretAbs(resolved) {
		return true, nil
	}
	if c.rootDir != "" {
		if rel, rerr := filepath.Rel(c.rootDir, resolved); rerr == nil && rel != "." && filepath.IsLocal(rel) {
			return c.scannedLower[strings.ToLower(filepath.ToSlash(rel))], nil
		}
	}
	return false, nil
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

func (f *FS) sensitiveClassifier() (sensitiveClassifier, error) {
	return loadSensitiveClassifier(f.rootDir, f.stateDir)
}

// sensitiveInspection reports whether workspace-relative rel is secret under
// the single classifier (persisted startup scan + home credential stores).
func (f *FS) sensitiveInspection(rel string, dir bool) (bool, error) {
	c, err := f.sensitiveClassifier()
	if err != nil {
		return false, err
	}
	return c.sensitiveInspection(rel, dir), nil
}
