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

// credentialStores are the credential stores protected wherever they appear:
// under the user's home and at any depth of a path. Directory stores carry a
// trailing "/**" so path checks and host permission globs derive from one
// canonical source.
var credentialStores = []string{
	".aws/**",
	".azure/**",
	".config/gcloud/**",
	".config/gh/hosts.yml",
	".config/git/credentials",
	".config/helm/registry/**",
	".config/helm/repositories.yaml",
	".credentials/**",
	".docker/config.json",
	".git-credentials",
	".kube/**",
	".pulumi/**",
	".ssh/**",
	"Library/Keychains/**",
	"Library/Preferences/helm/registry/**",
	"Library/Preferences/helm/repositories.yaml",
}

// homeOnlySecretFiles carry credentials only as the user's own home files; a
// project's copy is ordinary configuration (a workspace .npmrc or .gitconfig),
// so they are protected under the home directory alone.
var homeOnlySecretFiles = []string{".config/git/config", ".gitconfig", ".netrc", ".npmrc", ".pypirc"}

// secretFileNames are credential-bearing file names protected at any depth,
// inside the workspace and outside it; the dotenv globs are OpenCode's own
// defaults.
var secretFileNames = []string{"*.env", "*.env.*", "*.key"}

// secretFileExemptions match secretFileNames but are templates that carry no
// secret, so agents read them like any other file.
var secretFileExemptions = []string{"*.env.example"}

// HomeSecretPaths returns sorted, deduplicated literal home-relative credential
// paths: every credential store plus the home-only secret files.
func HomeSecretPaths() []string {
	out := make([]string, 0, len(credentialStores)+len(homeOnlySecretFiles))
	for _, pattern := range credentialStores {
		out = append(out, strings.TrimSuffix(pattern, "/**"))
	}
	out = append(out, homeOnlySecretFiles...)
	slices.Sort(out)
	return slices.Compact(out)
}

// SensitiveResourceGlobs returns the sorted permission patterns, relative to
// any directory, that every sensitive path at any depth matches: credential
// stores and credential-bearing file names.
func SensitiveResourceGlobs() []string {
	out := append(slices.Clone(credentialStores), secretFileNames...)
	slices.Sort(out)
	return slices.Compact(out)
}

// SecretFileNames returns the credential-bearing file-name globs, for
// backends that express protection as name patterns.
func SecretFileNames() []string {
	return slices.Clone(secretFileNames)
}

// SecretFileExemptions returns the file-name globs that match SecretFileNames
// yet stay readable.
func SecretFileExemptions() []string {
	return slices.Clone(secretFileExemptions)
}

// MatchesSensitivePath reports whether slash path p (relative or absolute) is
// sensitive at any depth under SensitiveResourceGlobs, with the same
// "**/<glob>" semantics as the host permission rules: a file named by a
// secret glob, or any path inside a credential store.
func MatchesSensitivePath(p string) bool {
	parts := strings.Split(strings.Trim(path.Clean(p), "/"), "/")
	if len(parts) == 0 || parts[0] == "" || parts[0] == "." {
		return false
	}
	for _, glob := range secretFileExemptions {
		if ok, _ := path.Match(glob, parts[len(parts)-1]); ok {
			return false
		}
	}
	for _, glob := range SensitiveResourceGlobs() {
		pattern, store := strings.CutSuffix(glob, "/**")
		n := strings.Count(pattern, "/") + 1
		// A file glob matches the path's last elements; a credential store
		// matches itself or any ancestor run of elements.
		for end := n; end <= len(parts); end++ {
			if !store && end != len(parts) {
				continue
			}
			if ok, _ := path.Match(pattern, strings.Join(parts[end-n:end], "/")); ok {
				return true
			}
		}
	}
	return false
}
