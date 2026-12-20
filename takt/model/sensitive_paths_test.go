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

	globs := model.HomeSecretResourceGlobs()
	if len(globs) != len(paths) {
		t.Fatalf("len(HomeSecretResourceGlobs()) = %d, want %d", len(globs), len(paths))
	}
	if !slices.IsSorted(globs) {
		t.Errorf("HomeSecretResourceGlobs() is not sorted: %v", globs)
	}
	for _, want := range []string{".ssh/**", ".aws/**", ".docker/config.json", ".gitconfig", "Library/Keychains/**"} {
		if !slices.Contains(globs, want) {
			t.Errorf("HomeSecretResourceGlobs() missing %q: %v", want, globs)
		}
	}
	for _, absent := range []string{".env", ".env.*", "*.pem", "*.key", "secrets/**", "credentials.json"} {
		if slices.Contains(globs, absent) {
			t.Errorf("HomeSecretResourceGlobs() should not include workspace glob %q", absent)
		}
	}
	globs[0] = "mutated"
	if model.HomeSecretResourceGlobs()[0] == "mutated" {
		t.Fatal("HomeSecretResourceGlobs() returned shared backing slice")
	}
}
