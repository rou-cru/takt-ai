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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
)

func TestOpenCodeConfigPath(t *testing.T) {
	got := model.OpenCodeConfigPath("/home/user")
	want := filepath.Join("/home/user", ".config/opencode", "opencode.json")
	if got != want {
		t.Errorf("OpenCodeConfigPath = %q, want %q", got, want)
	}
}

func TestOpenCodePluginPath(t *testing.T) {
	got := model.OpenCodePluginPath("/home/user", "example.ts")
	want := filepath.Join("/home/user", ".config/opencode", "plugins", "example.ts")
	if got != want {
		t.Errorf("OpenCodePluginPath = %q, want %q", got, want)
	}
}

func TestCodegraphManagedPrefixAndMemoryPrefixedToolName(t *testing.T) {
	gotPrefix := model.CodegraphManagedPrefix("/home/user")
	wantPrefix := filepath.Join("/home/user", ".takt-ai", "codegraph")
	if gotPrefix != wantPrefix {
		t.Errorf("CodegraphManagedPrefix = %q, want %q", gotPrefix, wantPrefix)
	}
	if gotTool := model.MemoryPrefixedToolName(model.MemoryToolRead); gotTool != "takt_memory_read" {
		t.Errorf("MemoryPrefixedToolName(read) = %q, want takt_memory_read", gotTool)
	}
}

func TestArchifyPaths(t *testing.T) {
	if got, want := model.ArchifySkillDir("/home/user"), filepath.Join("/home/user", ".opencode", "skills", "archify"); got != want {
		t.Errorf("ArchifySkillDir = %q, want %q", got, want)
	}
	if got, want := model.ArchifyBinaryPath("/home/user"), filepath.Join("/home/user", ".opencode", "skills", "archify", "bin", "archify.mjs"); got != want {
		t.Errorf("ArchifyBinaryPath = %q, want %q", got, want)
	}
}

func TestWorkspaceStateRootResolutionAndIsolation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv(model.EnvStateDir, "")

	ws := t.TempDir()
	gotDefault, err := model.WorkspaceStateRoot(ws)
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := filepath.Join(home, ".local", "state", "takt-ai", "workspaces") + string(filepath.Separator)
	if !strings.HasPrefix(gotDefault, wantPrefix) {
		t.Errorf("default WorkspaceStateRoot = %q; want prefix %q", gotDefault, wantPrefix)
	}
	if rel, err := filepath.Rel(ws, gotDefault); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		t.Errorf("WorkspaceStateRoot %q must stay outside workspace %q", gotDefault, ws)
	}

	xdg := t.TempDir()
	t.Setenv("XDG_STATE_HOME", xdg)
	gotXDG, err := model.WorkspaceStateRoot(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotXDG, filepath.Join(xdg, "takt-ai", "workspaces")+string(filepath.Separator)) {
		t.Errorf("XDG WorkspaceStateRoot = %q; want under %q", gotXDG, xdg)
	}

	override := t.TempDir()
	t.Setenv(model.EnvStateDir, override)
	gotOverride, err := model.WorkspaceStateRoot(ws)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(gotDefault) != filepath.Base(gotOverride) {
		t.Errorf("workspace hash changed across bases: %q vs %q", filepath.Base(gotDefault), filepath.Base(gotOverride))
	}
	if !strings.HasPrefix(gotOverride, filepath.Join(override, "workspaces")+string(filepath.Separator)) {
		t.Errorf("TAKT_STATE_DIR WorkspaceStateRoot = %q; want under %q", gotOverride, override)
	}

	// A symlinked path to the same workspace must resolve to the same state root.
	link := filepath.Join(t.TempDir(), "ws-link")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}
	gotLink, err := model.WorkspaceStateRoot(link)
	if err != nil {
		t.Fatal(err)
	}
	if gotLink != gotOverride {
		t.Errorf("symlink WorkspaceStateRoot = %q, want %q", gotLink, gotOverride)
	}
}
