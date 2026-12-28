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

package model_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
)

func TestHomeSecretPaths(t *testing.T) {
	paths := model.HomeSecretPaths()
	wantPresent := []string{
		".ssh",
		".aws",
		".azure",
		".pulumi",
		".kube",
		".credentials",
		"Library/Keychains",
		".docker/config.json",
		".config/gh/hosts.yml",
		".config/gcloud",
		".config/helm/registry",
		".config/helm/repositories.yaml",
		"Library/Preferences/helm/registry",
		"Library/Preferences/helm/repositories.yaml",
		".git-credentials",
		".gitconfig",
		".config/git/config",
		".config/git/credentials",
		".netrc",
		".npmrc",
		".pypirc",
	}
	for _, want := range wantPresent {
		if !slices.Contains(paths, want) {
			t.Errorf("HomeSecretPaths() missing %q: %v", want, paths)
		}
	}

	wantAbsent := []string{".env", ".env.*", "secrets", "credentials.json", "*.pem", "*.key"}
	for _, absent := range wantAbsent {
		if slices.Contains(paths, absent) {
			t.Errorf("HomeSecretPaths() should not include %q", absent)
		}
	}
	for _, p := range paths {
		if strings.ContainsAny(p, "*?[") {
			t.Errorf("HomeSecretPaths() returned wildcard path %q", p)
		}
	}

	if !slices.IsSorted(paths) {
		t.Errorf("HomeSecretPaths() is not sorted: %v", paths)
	}

	paths[0] = "mutated"
	if model.HomeSecretPaths()[0] == "mutated" {
		t.Fatal("HomeSecretPaths() returned shared backing slice")
	}

	rules := model.SensitivePathRules()
	var globs []string
	for _, rule := range rules {
		if !rule.Exempt {
			globs = append(globs, rule.Glob)
		}
	}
	for _, want := range []string{".ssh/**", ".aws/**", ".docker/config.json", "Library/Keychains/**", "*.env", "*.env.*", "*.key"} {
		if !slices.Contains(globs, want) {
			t.Errorf("SensitivePathRules() missing %q: %v", want, globs)
		}
	}
	for _, absent := range []string{"*.pem", "secrets/**", "credentials.json", ".gitconfig", ".npmrc"} {
		if slices.Contains(globs, absent) {
			t.Errorf("SensitivePathRules() should not include %q", absent)
		}
	}
	// A template is exempt after the names it matches and before the stores,
	// so the last match never reopens a file inside a store.
	exempt := slices.IndexFunc(rules, func(r model.SensitivePathRule) bool { return r.Exempt })
	if exempt < 0 || slices.ContainsFunc(rules[:exempt], func(r model.SensitivePathRule) bool { return strings.HasSuffix(r.Glob, "/**") }) ||
		!slices.ContainsFunc(rules[exempt:], func(r model.SensitivePathRule) bool { return r.Glob == ".aws/**" }) {
		t.Errorf("SensitivePathRules() order = %v, want names, then templates, then stores", rules)
	}
}

func TestMatchesSensitivePath(t *testing.T) {
	for p, want := range map[string]bool{
		".env":                        true,
		"app/.env.production":         true,
		"/home/u/production.key":      true,
		"/home/u/.ssh":                true,
		"/home/u/.ssh/id_rsa":         true,
		"repo/.aws/credentials":       true,
		"/home/u/.docker/config.json": true,
		".env.example":                false,
		"config.env.example":          false,
		"repo/.aws/token.env.example": true,
		"/home/u/.ssh/id.env.example": true,
		"certs/cacert.pem":            false,
		"credentials.json":            false,
		"secrets/readme.txt":          false,
		"go.sum":                      false,
		"app/.npmrc":                  false,
		"docker/config.json":          false,
		".sshd/config":                false,
		"":                            false,
	} {
		if got := model.MatchesSensitivePath(p); got != want {
			t.Errorf("MatchesSensitivePath(%q) = %v, want %v", p, got, want)
		}
	}
	for _, tc := range []struct {
		path  string
		isDir bool
		want  bool
	}{
		{"docs/settings.env.d", true, false},
		{"docs/settings.env.d", false, true},
		{"docs/settings.env.d/readme.md", false, false},
		{"docs/settings.env.d/.env.local", false, true},
		{"docs/.ssh", true, true},
		{"docs/.ssh/keys", true, true},
		{"docs/.config/gcloud", true, true},
		{"docs/certs.key", true, false},
	} {
		if got := model.MatchesSensitiveEntry(tc.path, tc.isDir); got != tc.want {
			t.Errorf("MatchesSensitiveEntry(%q, isDir=%v) = %v, want %v", tc.path, tc.isDir, got, tc.want)
		}
	}
}

func TestWorkspaceSensitiveFileGlobs(t *testing.T) {
	got := model.WorkspaceSensitiveFileGlobs()
	want := []string{"*.env.*", "*.env", "*.key"}
	if !slices.Equal(got, want) {
		t.Fatalf("WorkspaceSensitiveFileGlobs() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if model.WorkspaceSensitiveFileGlobs()[0] == "mutated" {
		t.Fatal("WorkspaceSensitiveFileGlobs() returned shared backing slice")
	}
}

func TestMatchesCredentialStore(t *testing.T) {
	for _, tc := range []struct {
		path  string
		isDir bool
		want  bool
	}{
		{".ssh/id_rsa", false, true},
		{".aws/credentials", false, true},
		{".kube/config", false, true},
		{".git-credentials", false, true},
		{".docker/config.json", false, true},
		{".ssh", true, true},
		{".kube", true, true},
		{".env", false, false},
		{".env.local", false, false},
		{"foo.key", false, false},
		{".env.example", false, false},
		{"docs/settings.env.d/readme.md", false, false},
	} {
		if got := model.MatchesCredentialStore(tc.path, tc.isDir); got != tc.want {
			t.Errorf("MatchesCredentialStore(%q, isDir=%v) = %v, want %v", tc.path, tc.isDir, got, tc.want)
		}
	}
}

func TestExecutionMode(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"", false},
		{model.ApprovalsGuided, false},
		{model.ApprovalsAutonomous, true},
		{"unknown", false},
	} {
		t.Run("approvals/"+tc.value, func(t *testing.T) {
			t.Setenv(model.EnvApprovals, tc.value)
			if got := model.IsAutonomousApprovals(); got != tc.want {
				t.Errorf("IsAutonomousApprovals() with %q = %v, want %v", tc.value, got, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"", false},
		{model.BoundaryHost, false},
		{model.BoundarySandbox, true},
		{"unknown", false},
	} {
		t.Run("boundary/"+tc.value, func(t *testing.T) {
			t.Setenv(model.EnvBoundary, tc.value)
			if got := model.IsSandboxBoundary(); got != tc.want {
				t.Errorf("IsSandboxBoundary() with %q = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}
