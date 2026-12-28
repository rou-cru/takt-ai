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
	if gotPath := model.MemoryCodeModeToolPath(model.MemoryToolRead); gotPath != "tools.takt_memory.read" {
		t.Errorf("MemoryCodeModeToolPath(read) = %q, want tools.takt_memory.read", gotPath)
	}
}

func TestArchifyPaths(t *testing.T) {
	if got, want := model.ArchifySkillDir("/home/user"), filepath.Join("/home/user", ".config", "opencode", "skills", "archify"); got != want {
		t.Errorf("ArchifySkillDir = %q, want %q", got, want)
	}
	if got, want := model.ArchifyBinaryPath("/home/user"), filepath.Join("/home/user", ".config", "opencode", "skills", "archify", "bin", "archify.mjs"); got != want {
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

func TestWorkspaceStateRootRejectsInWorkspacePaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")

	ws := t.TempDir()
	// Inside workspace.
	t.Setenv(model.EnvStateDir, filepath.Join(ws, ".state"))
	if got, err := model.WorkspaceStateRoot(ws); err == nil {
		t.Fatalf("WorkspaceStateRoot(inside workspace) = %q, nil; want error", got)
	}

	// Equal to workspace.
	t.Setenv(model.EnvStateDir, ws)
	if got, err := model.WorkspaceStateRoot(ws); err == nil {
		t.Fatalf("WorkspaceStateRoot(equal workspace) = %q, nil; want error", got)
	}

	// External symlink pointing inside workspace.
	sub := filepath.Join(ws, "nested")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	extLink := filepath.Join(t.TempDir(), "state-link")
	if err := os.Symlink(sub, extLink); err != nil {
		t.Fatal(err)
	}
	t.Setenv(model.EnvStateDir, extLink)
	if got, err := model.WorkspaceStateRoot(ws); err == nil {
		t.Fatalf("WorkspaceStateRoot(symlink into workspace) = %q, nil; want error", got)
	}

	// Workspace == $HOME with default state root must reject and name TAKT_STATE_DIR.
	t.Setenv(model.EnvStateDir, "")
	if got, err := model.WorkspaceStateRoot(home); err == nil || !strings.Contains(err.Error(), model.EnvStateDir) {
		t.Fatalf("WorkspaceStateRoot(HOME) = %q, %v; want error naming %s", got, err, model.EnvStateDir)
	}

	// External TAKT_STATE_DIR makes workspace == $HOME valid.
	ext := t.TempDir()
	t.Setenv(model.EnvStateDir, ext)
	if got, err := model.WorkspaceStateRoot(home); err != nil || !strings.HasPrefix(got, ext) {
		t.Fatalf("WorkspaceStateRoot(HOME with external %s) = %q, %v; want under %q", model.EnvStateDir, got, err, ext)
	}

	// Non-existent nested workspace path resolves canonically, and XDG inside workspace is rejected.
	if got, err := model.WorkspaceStateRoot(filepath.Join(ws, "a", "b", "c")); err != nil || !strings.HasPrefix(got, ext) {
		t.Fatalf("WorkspaceStateRoot(deep missing workspace) = %q, %v; want under %q", got, err, ext)
	}
	t.Setenv(model.EnvStateDir, "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(ws, "xdg"))
	if got, err := model.WorkspaceStateRoot(ws); err == nil {
		t.Fatalf("WorkspaceStateRoot(XDG inside workspace) = %q, nil; want error", got)
	}

	// Empty HOME with unset overrides surfaces StateRoot error.
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	if got, err := model.WorkspaceStateRoot(ws); err == nil {
		t.Fatalf("WorkspaceStateRoot(empty HOME) = %q, nil; want error", got)
	}
}
