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

package model

import (
	"path"
	"slices"
	"strings"
)

// SensitivePathGlobs lists secret-bearing paths every target must block from agent reads and writes.
var SensitivePathGlobs = []string{
	".env",
	".env.*",
	".ssh/**",
	".credentials/**",
	"Library/Keychains/**",
	".aws/**",
	".kube/**",
	".config/gcloud/**",
	".azure/**",
	".pulumi/**",
	".docker/config.json",
	".config/helm/registry/**",
	".config/helm/repositories.yaml",
	"Library/Preferences/helm/registry/**",
	"Library/Preferences/helm/repositories.yaml",
	".config/gh/hosts.yml",
	".git-credentials",
	".config/git/credentials",
	"*.pem",
	"*.key",
	"secrets/**",
	"credentials.json",
}

var workspaceOnlySensitiveNames = map[string]bool{
	".env":             true,
	"secrets":          true,
	"credentials.json": true,
}

var homeOnlySecretPaths = []string{
	".config/git/config",
	".gitconfig",
	".netrc",
	".npmrc",
	".pypirc",
}

// HomeSecretPaths returns sorted, deduplicated literal home-relative credential
// paths derived from SensitivePathGlobs plus home-only secret files.
func HomeSecretPaths() []string {
	seen := make(map[string]bool, len(SensitivePathGlobs)+len(homeOnlySecretPaths))
	out := make([]string, 0, len(SensitivePathGlobs)+len(homeOnlySecretPaths))
	add := func(rel string) {
		if rel == "" || seen[rel] {
			return
		}
		seen[rel] = true
		out = append(out, rel)
	}
	for _, glob := range SensitivePathGlobs {
		candidate := strings.TrimSuffix(glob, "/**")
		if strings.ContainsAny(candidate, "*?[") || workspaceOnlySensitiveNames[candidate] {
			continue
		}
		add(candidate)
	}
	for _, rel := range homeOnlySecretPaths {
		add(rel)
	}
	slices.Sort(out)
	return out
}

// HomeSecretGlobs returns sorted, deduplicated wildcard patterns from
// SensitivePathGlobs that protect credential files under a user's home directory.
func HomeSecretGlobs() []string {
	seen := make(map[string]bool, len(SensitivePathGlobs))
	var out []string
	for _, glob := range SensitivePathGlobs {
		candidate := strings.TrimSuffix(glob, "/**")
		if !strings.ContainsAny(candidate, "*?[") || workspaceOnlySensitiveNames[candidate] {
			continue
		}
		if !seen[candidate] {
			seen[candidate] = true
			out = append(out, candidate)
		}
	}
	slices.Sort(out)
	return out
}

// MatchesHomeSecretGlob reports whether basename matches any pattern in HomeSecretGlobs.
func MatchesHomeSecretGlob(basename string) bool {
	if basename == "" || strings.ContainsRune(basename, '/') {
		return false
	}
	for _, glob := range HomeSecretGlobs() {
		if ok, _ := path.Match(glob, basename); ok {
			return true
		}
	}
	return false
}
