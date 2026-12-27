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
// defaults. Only names that are credentials by definition belong here; a name
// ordinary work also uses (certificates, CA bundles) never does (PR-HAR-39).
var secretFileNames = []string{"*.env.*", "*.env", "*.key"}

// secretFileExemptions match secretFileNames but are templates that carry no
// secret, so agents read them like any other file.
var secretFileExemptions = []string{"*.env.example"}

// HomeSecretPaths returns sorted, deduplicated literal home-relative credential
// paths: every credential store plus the home-only secret files.
func HomeSecretPaths() []string {
	out := make([]string, 0, len(credentialStores)+len(homeOnlySecretFiles))
	for _, pattern := range credentialStores {
		out = append(out, strings.TrimSuffix(pattern, GlobDescendants))
	}
	out = append(out, homeOnlySecretFiles...)
	slices.Sort(out)
	return slices.Compact(out)
}

// WorkspaceSensitiveFileGlobs returns credential-bearing file name globs
// protected inside and outside the workspace.
func WorkspaceSensitiveFileGlobs() []string {
	return slices.Clone(secretFileNames)
}

// SensitivePathRule is one sensitive-path permission pattern, relative to
// any directory: Exempt marks a template that stays readable, and Store marks
// a credential store rule.
type SensitivePathRule struct {
	Glob   string
	Exempt bool
	Store  bool
}

// SensitivePathRules returns the sensitive-path patterns ordered for a host
// where the last matching rule wins: credential-bearing file names, then their
// exempt templates, then the credential stores, so a template name never
// reopens a file inside a store.
func SensitivePathRules() []SensitivePathRule {
	return slices.Clone(sensitivePathRules)
}

var sensitivePathRules = func() []SensitivePathRule {
	rules := make([]SensitivePathRule, 0, len(secretFileNames)+len(secretFileExemptions)+len(credentialStores))
	for _, glob := range secretFileNames {
		rules = append(rules, SensitivePathRule{Glob: glob})
	}
	for _, glob := range secretFileExemptions {
		rules = append(rules, SensitivePathRule{Glob: glob, Exempt: true})
	}
	for _, glob := range credentialStores {
		rules = append(rules, SensitivePathRule{Glob: glob, Store: true})
	}
	return rules
}()

// MatchesSensitivePath reports whether slash path p (relative or absolute) is
// sensitive at any depth: SensitivePathRules evaluated with the host
// permission rules' "**/<glob>" semantics, the last match deciding.
func MatchesSensitivePath(p string) bool {
	return MatchesSensitiveEntry(p, false)
}

// MatchesSensitiveEntry classifies slash path p as a directory or file:
// credential-store trees ("/**") classify both the store directory and every
// entry inside it, while filename rules classify files alone so an ordinary
// directory such as "docs/settings.env.d" stays traversable.
func MatchesSensitiveEntry(p string, isDir bool) bool {
	return matchesSensitiveRules(p, isDir, false)
}

// MatchesCredentialStore classifies slash path p against credential-store rules
// only, using the same matching semantics as MatchesSensitiveEntry.
func MatchesCredentialStore(p string, isDir bool) bool {
	return matchesSensitiveRules(p, isDir, true)
}

func matchesSensitiveRules(p string, isDir, storesOnly bool) bool {
	// Stores are literal paths. Match at component boundaries without
	// splitting and rejoining every ancestor for each file in a read grant.
	clean := Slash + strings.Trim(path.Clean(p), Slash)
	base := path.Base(clean)
	for _, rule := range slices.Backward(sensitivePathRules) {
		if storesOnly && !rule.Store {
			continue
		}
		name, tree := strings.CutSuffix(rule.Glob, GlobDescendants)
		if tree {
			if strings.HasSuffix(clean, Slash+name) || strings.Contains(clean, Slash+name+Slash) {
				return !rule.Exempt
			}
			continue
		}
		if isDir {
			continue
		}
		if strings.Contains(rule.Glob, Slash) {
			if strings.HasSuffix(clean, Slash+rule.Glob) {
				return !rule.Exempt
			}
		} else if ok, _ := path.Match(rule.Glob, base); ok {
			return !rule.Exempt
		}
	}
	return false
}
