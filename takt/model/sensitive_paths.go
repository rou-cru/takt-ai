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
	"slices"
	"strings"
)

// homeSecretPatterns lists the home-relative credential stores every target
// must block from agent reads and writes. Directory stores carry a trailing
// "/**" so both path-prefix checks and host permission globs derive from one
// canonical source.
var homeSecretPatterns = []string{
	".aws/**",
	".azure/**",
	".config/gcloud/**",
	".config/gh/hosts.yml",
	".config/git/config",
	".config/git/credentials",
	".config/helm/registry/**",
	".config/helm/repositories.yaml",
	".credentials/**",
	".docker/config.json",
	".git-credentials",
	".gitconfig",
	".kube/**",
	".netrc",
	".npmrc",
	".pulumi/**",
	".pypirc",
	".ssh/**",
	"Library/Keychains/**",
	"Library/Preferences/helm/registry/**",
	"Library/Preferences/helm/repositories.yaml",
}

// HomeSecretPaths returns sorted, deduplicated literal home-relative credential
// paths derived from homeSecretPatterns.
func HomeSecretPaths() []string {
	seen := make(map[string]bool, len(homeSecretPatterns))
	out := make([]string, 0, len(homeSecretPatterns))
	for _, pattern := range homeSecretPatterns {
		rel := strings.TrimSuffix(pattern, "/**")
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, rel)
	}
	slices.Sort(out)
	return out
}

// HomeSecretResourceGlobs returns sorted, deduplicated home-relative permission
// patterns (retaining "/**" on directory stores) for host edit-deny rules.
func HomeSecretResourceGlobs() []string {
	out := slices.Clone(homeSecretPatterns)
	slices.Sort(out)
	return slices.Compact(out)
}
