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

package vfs_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// runConfined prepares and executes command for c, then settles the call.
func runConfined(t *testing.T, f *vfs.FS, c vfs.Caller, callID, command string) (status int, stdout, stderr string) {
	t.Helper()
	plan, err := f.PrepareShell(c, callID, command)
	if err != nil {
		t.Fatal(err)
	}
	status, stdout, stderr, execErr := execPlan(t, plan)
	if execErr != nil {
		t.Fatalf("%s: exec error %v (stderr=%q)", callID, execErr, stderr)
	}
	if _, err := f.CompleteShell(c, callID); err != nil {
		t.Fatalf("CompleteShell(%s) = %v", callID, err)
	}
	return status, stdout, stderr
}

func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestShellOutboxImportWaitsForConfirmedTermination(t *testing.T) {
	f, root, _ := newStore(t)
	c := vfs.Caller{SessionID: testSession, HostSession: "producer", Agent: "analyst"}
	published := filepath.Join(root, model.OutboxDirName, "art.bin")

	for _, tc := range []struct {
		callID string
		write  bool
	}{{"unconfirmed-empty", false}, {"unconfirmed-populated", true}} {
		plan, err := f.PrepareShell(c, tc.callID, "true")
		if err != nil {
			t.Fatal(err)
		}
		if !plan.Outbox {
			t.Fatalf("%s: plan %+v has no outbox", tc.callID, plan)
		}
		if tc.write {
			writeProjected(t, model.OutboxDirName+"/art.bin", "survivor output")(plan.Cwd)
		}
		if _, err := f.CompleteShell(c, tc.callID); !errors.Is(err, vfs.ErrShellDescendants) {
			t.Fatalf("CompleteShell(%s) = %v; want ErrShellDescendants", tc.callID, err)
		}
		if _, err := os.Stat(filepath.Dir(plan.SpecPath)); err != nil {
			t.Fatalf("%s: unconfirmed call was not retained: %v", tc.callID, err)
		}
		if _, err := os.Stat(published); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: unconfirmed outbox was published: %v", tc.callID, err)
		}
	}

	plan, err := f.PrepareShell(c, "confirmed", "true")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", writeProjected(t, model.OutboxDirName+"/art.bin", "artifact"))
	if _, err := f.CompleteShell(c, "confirmed"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(published); err != nil || string(got) != "artifact" {
		t.Fatalf("confirmed outbox artifact = %q, %v", got, err)
	}
	if entry := lastEntry(t, f); entry.Operation != vfs.OpShell || entry.CallID != "confirmed" || !strings.Contains(entry.Outcome, "published 1") {
		t.Fatalf("outbox publication journaled as %+v", entry)
	}
}

func TestShellPreparationIgnoresLinksPlantedInScratch(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("XDG_CACHE_HOME", "")
	skill := filepath.Join(fakeHome, filepath.FromSlash(model.OpenCodeSkillsDir), "demo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("installed-skill\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "victim")
	keep := filepath.Join(victim, "skills", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(keep), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("host data\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	// The shell plants a link where earlier preparation managed the skills link.
	if status, _, serr := runConfined(t, f, c, "plant", `rm -rf "$TMPDIR/.opencode" && ln -s `+victim+` "$TMPDIR/.opencode"`); status != 0 {
		t.Fatalf("plant failed: %q", serr)
	}
	status, out, serr := runConfined(t, f, c, "after", "cat ~/.opencode/skills/demo/SKILL.md")
	if status != 0 || !strings.Contains(out, "installed-skill") {
		t.Fatalf("installed skill unreadable after plant (%d): out=%q stderr=%q", status, out, serr)
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "host data\n" {
		t.Fatalf("preparation changed a directory outside scratch: %q, %v", got, err)
	}
}

func TestShellHarvestUsesPrepareTimeIgnoreRules(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	ignoreFile := filepath.Join(root, ".gitignore")
	if err := os.WriteFile(ignoreFile, []byte("dist/\n*.pyc\n/build/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	// Ignored at preparation, un-ignored live before completion: still ignored.
	plan, err := f.PrepareShell(c, "ignored-then", "mkdir -p build && printf out > build/result.txt && printf edited > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, plan); execErr != nil || status != 0 {
		t.Fatalf("build run failed (%d, %v): %q", status, execErr, serr)
	}
	if err := os.WriteFile(ignoreFile, []byte("dist/\n*.pyc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CompleteShell(c, "ignored-then"); err != nil {
		t.Fatalf("CompleteShell reclassified output under live rules: %v", err)
	}
	if got := f.InspectDelta(key).Files["data.txt"]; got == nil || *got != "edited" {
		t.Fatalf("claimed edit was not imported: %v", got)
	}

	// Not ignored at preparation, ignored live before completion: still out of scope.
	plan, err = f.PrepareShell(c, "ignored-late", "mkdir -p late && printf x > late/x.txt && printf again > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, plan); execErr != nil || status != 0 {
		t.Fatalf("late run failed (%d, %v): %q", status, execErr, serr)
	}
	if err := os.WriteFile(ignoreFile, []byte("dist/\n*.pyc\nlate/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CompleteShell(c, "ignored-late"); !errors.Is(err, vfs.ErrScopeDenied) {
		t.Fatalf("CompleteShell = %v; want ErrScopeDenied for output ignored only after preparation", err)
	}
}

func TestShellRepositoryCredentialsStayOutOfConfinedGit(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)

	if status, _, serr := runConfined(t, f, verifier, "clean-status", "git status --short"); status != 0 {
		t.Fatalf("git status without repository credentials failed: %q", serr)
	}
	gitIn(t, root, "config", "http.https://example.com/.extraheader", "AUTHORIZATION: basic c2VjcmV0")
	gitIn(t, root, "config", "remote.origin.url", "https://token-value@example.com/org/repo.git")

	for _, who := range []struct {
		name string
		c    vfs.Caller
	}{{"staged", c}, {"readonly", verifier}} {
		status, out, serr := runConfined(t, f, who.c, who.name+"-git", "git status --short")
		if status == 0 || !strings.Contains(serr, "carries transport credentials") {
			t.Fatalf("%s git ran with credential-bearing config (%d): out=%q stderr=%q", who.name, status, out, serr)
		}
		for i, cmd := range []string{
			"cat .git/config",
			"git config --get-urlmatch http.extraheader https://example.com/",
			"git remote get-url origin",
		} {
			status, out, _ := runConfined(t, f, who.c, who.name+"-read-"+string(rune('a'+i)), cmd)
			if status == 0 || strings.Contains(out, "c2VjcmV0") || strings.Contains(out, "token-value") {
				t.Fatalf("%s %q exposed repository credentials (%d): %q", who.name, cmd, status, out)
			}
		}
	}
}

func TestShellReadOnlyToolchainKeepsSiblingsOfDeniedFiles(t *testing.T) {
	toolDir := t.TempDir()
	interpreter := filepath.Join(toolDir, "cpython", "bin", "python3")
	if err := os.MkdirAll(filepath.Dir(interpreter), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(interpreter, []byte("interpreter-ok\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	protected := filepath.Join(toolDir, "cpython", "release.key")
	if err := os.WriteFile(protected, []byte("tool-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UV_PYTHON_INSTALL_DIR", toolDir)

	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)

	if status, out, serr := runConfined(t, f, verifier, "interp", "cat "+interpreter); status != 0 || !strings.Contains(out, "interpreter-ok") {
		t.Fatalf("toolchain sibling of a denied file is unreadable (%d): out=%q stderr=%q", status, out, serr)
	}
	if status, out, _ := runConfined(t, f, verifier, "key", "cat "+protected); status == 0 || strings.Contains(out, "tool-secret") {
		t.Fatalf("denied toolchain file was readable (%d): %q", status, out)
	}
}

func TestShellCommandOwnsCredentialNamedScratchFiles(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("XDG_CACHE_HOME", "")
	userKey := filepath.Join(fakeHome, "work", "server.key")
	if err := os.MkdirAll(filepath.Dir(userKey), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userKey, []byte("user-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	// Scratch and the per-call HOME both live under the user's home here, as
	// the default macOS cache does; test fixtures generated there stay usable.
	fixture := `printf fixture > "$TMPDIR/server.key" && cat "$TMPDIR/server.key" && printf cert > "$HOME/cert.pem" && cat "$HOME/cert.pem"`
	if status, out, serr := runConfined(t, f, c, "fixture", fixture); status != 0 || out != "fixturecert" {
		t.Fatalf("command could not use its own credential-named files (%d): out=%q stderr=%q", status, out, serr)
	}
	if status, out, _ := runConfined(t, f, c, "user-key", "cat "+userKey); status == 0 || strings.Contains(out, "user-secret") {
		t.Fatalf("user's credential file was readable (%d): %q", status, out)
	}
}
