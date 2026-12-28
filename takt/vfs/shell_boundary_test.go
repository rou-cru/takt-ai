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
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
		markShellInvoked(t, plan)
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

	// An outbox call that was never invoked by the supervisor retires cleanly
	// without ErrShellDescendants or publishing anything.
	neverInvoked, err := f.PrepareShell(c, "unlaunched-outbox", "true")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.CompleteShell(c, "unlaunched-outbox"); err != nil {
		t.Fatalf("CompleteShell(unlaunched-outbox) = %v; want clean retirement", err)
	}
	if _, err := os.Stat(filepath.Dir(neverInvoked.SpecPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unlaunched outbox call dir still exists: %v", err)
	}
	if _, err := os.Stat(published); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unlaunched outbox was published: %v", err)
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
	keep := filepath.Join(victim, "opencode", "skills", "keep.txt")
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
	if status, _, serr := runConfined(t, f, c, "plant", `rm -rf "$TMPDIR/.config" && ln -s `+victim+` "$TMPDIR/.config"`); status != 0 {
		t.Fatalf("plant failed: %q", serr)
	}
	status, out, serr := runConfined(t, f, c, "after", "cat ~/.config/opencode/skills/demo/SKILL.md")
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

	// Not ignored at preparation, ignored live before completion: still out of scope, so reverted.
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
	if res, err := f.CompleteShell(c, "ignored-late"); err != nil || !slices.Equal(res.Reverted, []string{"late/"}) {
		t.Fatalf("CompleteShell = %+v, %v; want late/ reverted for output ignored only after preparation", res, err)
	}
}

func TestShellHarvestIgnoresOnlyProjectRules(t *testing.T) {
	for _, source := range []string{"empty", "configured", "default"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", home)
			f, root, state := newStore(t)
			if source != "empty" {
				initGitWorkspace(t, root)
				writeProjected(t, ".git/info/exclude", "local.txt\n")(root)
			}
			if source == "configured" {
				writeProjected(t, ".gitconfig", "[core]\n excludesFile = ~/global\n")(home)
				writeProjected(t, "global", "host.txt\n")(home)
			} else {
				writeProjected(t, "git/ignore", "host.txt\n")(home)
			}
			c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
			plan, err := f.PrepareShell(c, "build", "true")
			if err != nil {
				t.Fatal(err)
			}
			shellRun(t, plan, "0", func(dir string) {
				writeProjected(t, "host.txt", "generated")(dir)
				if source != "empty" {
					writeProjected(t, "local.txt", "generated")(dir)
				}
			})
			if res, err := f.CompleteShell(c, "build"); err != nil || !slices.Equal(res.Reverted, []string{"host.txt"}) {
				t.Fatalf("CompleteShell = %+v, %v; only host.txt should be reverted", res, err)
			}
		})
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
	networkFailure := `echo "fatal: unable to access 'https://example.com/r.git/': Could not resolve host: example.com" >&2; printf x > data.txt`
	if status, _, serr := runConfined(t, f, verifier, "network-failure", networkFailure); status == 0 || strings.Contains(serr, "carries transport credentials") {
		t.Fatalf("a remote failure was reported as withheld credentials (%d): %q", status, serr)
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
	checkToolchainHome(t, t.TempDir())
}

func checkToolchainHome(t *testing.T, fakeHome string) {
	t.Helper()
	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", strings.Join([]string{fakeHome, filepath.Join(fakeHome, "nested"), os.Getenv("PATH")}, string(filepath.ListSeparator)))
	writeProjected(t, "production.key", "home-secret")(fakeHome)
	writeProjected(t, "nested/.env.example", "template")(fakeHome)
	writeProjected(t, "nested/.env.local", "home-secret")(fakeHome)
	writeProjected(t, "nested/token.env.example", "template")(fakeHome)
	writeProjected(t, "nested/.aws/token.env.example", "home-secret")(fakeHome)
	writeProjected(t, "nested/.config/gh/hosts.yml", "home-secret")(fakeHome)
	writeProjected(t, "nested/not.config/gh/hosts.yml", "ordinary")(fakeHome)
	writeProjected(t, "settings.env.d/readme", "ordinary")(fakeHome)
	writeProjected(t, "settings.env.d/production.key", "home-secret")(fakeHome)
	writeProjected(t, "dotfiles/gh-hosts.yml", "home-secret")(fakeHome)
	writeProjected(t, "dotfiles/readme.txt", "ordinary")(fakeHome)
	if err := os.MkdirAll(filepath.Join(fakeHome, ".config", "gh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(fakeHome, "dotfiles", "gh-hosts.yml"), filepath.Join(fakeHome, ".config", "gh", "hosts.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("settings.env.d", filepath.Join(fakeHome, "settings-link")); err != nil {
		t.Fatal(err)
	}
	homeSecret := filepath.Join(fakeHome, ".ssh", "id_rsa")
	if err := os.MkdirAll(filepath.Dir(homeSecret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeSecret, []byte("home-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	toolDir := t.TempDir()
	interpreter := filepath.Join(toolDir, "cpython", "bin", "python3")
	if err := os.MkdirAll(filepath.Dir(interpreter), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(interpreter, []byte("interpreter-ok\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	caBundle := filepath.Join(toolDir, "cpython", "lib", "certifi", "cacert.pem")
	if err := os.MkdirAll(filepath.Dir(caBundle), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caBundle, []byte("ca-bundle-ok\n"), 0o600); err != nil {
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
		t.Fatalf("toolchain interpreter is unreadable (%d): out=%q stderr=%q", status, out, serr)
	}
	if status, out, serr := runConfined(t, f, verifier, "ca", "cat "+caBundle); status != 0 || !strings.Contains(out, "ca-bundle-ok") {
		t.Fatalf("toolchain CA bundle was unexpectedly denied (%d): out=%q stderr=%q", status, out, serr)
	}
	if status, out, _ := runConfined(t, f, verifier, "home-key", "cat "+homeSecret); status == 0 || strings.Contains(out, "home-secret") {
		t.Fatalf("home credential store was readable (%d): %q", status, out)
	}
	for _, rel := range []string{"production.key", "nested/.env.local", "nested/.aws/token.env.example", "nested/.config/gh/hosts.yml", "settings-link/production.key", ".config/gh/hosts.yml", "dotfiles/gh-hosts.yml"} {
		if status, out, _ := runConfined(t, f, verifier, "path-"+strings.ReplaceAll(rel, "/", "-"), "cat "+filepath.Join(fakeHome, rel)); status == 0 || strings.Contains(out, "home-secret") {
			t.Fatalf("PATH grant exposed %s (%d): %q", rel, status, out)
		}
	}
	for _, tc := range []struct{ id, cmd, want string }{
		{"templates", "cat nested/.env.example nested/token.env.example", "templatetemplate"},
		{"literal", "cat nested/not.config/gh/hosts.yml", "ordinary"},
		{"directory", "ls settings.env.d/ >/dev/null && cat settings.env.d/readme", "ordinary"},
		{"alias", "ls settings-link/ >/dev/null && cat settings-link/readme", "ordinary"},
		{"dotfiles-sibling", "cat dotfiles/readme.txt", "ordinary"},
	} {
		if status, out, serr := runConfined(t, f, verifier, tc.id, "cd "+fakeHome+" && "+tc.cmd); status != 0 || out != tc.want {
			t.Fatalf("%s (%d): %q, %q", tc.cmd, status, out, serr)
		}
	}
}

func TestShellCommandOwnsCredentialNamedScratchFiles(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("XDG_CACHE_HOME", "")
	userKey := filepath.Join(fakeHome, ".ssh", "id_rsa")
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

func TestShellReachesOpenCodeToolOutputAndTempDir(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("XDG_CACHE_HOME", "")
	saved := filepath.Join(fakeHome, filepath.FromSlash(model.OpenCodeToolOutputDir), "tool_1")
	if err := os.MkdirAll(filepath.Dir(saved), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(saved, []byte("full-output\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	analyst := vfs.Caller{SessionID: testSession, HostSession: "producer", Agent: "analyst"}
	tmp := t.TempDir()
	ocTmp := filepath.Join(tmp, model.OpenCodeTempDirName)
	if err := os.MkdirAll(ocTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)

	for _, who := range []struct {
		name string
		c    vfs.Caller
	}{{"staged", c}, {"readonly", verifier}, {"outbox", analyst}} {
		note := filepath.Join(ocTmp, who.name)
		status, out, serr := runConfined(t, f, who.c, who.name+"-opencode", "cat "+saved+" && printf note > "+note)
		if status != 0 || !strings.Contains(out, "full-output") {
			t.Fatalf("%s shell cannot read saved tool output or write the OpenCode temp dir (%d): out=%q stderr=%q", who.name, status, out, serr)
		}
		if got, err := os.ReadFile(note); err != nil || string(got) != "note" {
			t.Fatalf("%s shell note in the OpenCode temp dir = %q, %v", who.name, got, err)
		}
	}
}

func TestShellWorkspaceCredentialIncludeStaysOutOfViews(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	include := filepath.Join(root, "ci", "git-creds.inc")
	if err := os.MkdirAll(filepath.Dir(include), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(include, []byte("[http \"https://example.com/\"]\n\textraheader = AUTHORIZATION: basic c2VjcmV0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "config", "include.path", "../ci/git-creds.inc")
	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt", "ci/git-creds.inc")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	analyst := vfs.Caller{SessionID: testSession, HostSession: "producer", Agent: "analyst"}

	for _, who := range []struct {
		name string
		c    vfs.Caller
	}{{"staged", c}, {"readonly", verifier}, {"outbox", analyst}} {
		if status, out, _ := runConfined(t, f, who.c, who.name+"-include", "cat ci/git-creds.inc"); status == 0 || strings.Contains(out, "c2VjcmV0") {
			t.Fatalf("%s view exposed a credential-bearing include (%d): %q", who.name, status, out)
		}
	}
	if status, _, serr := runConfined(t, f, c, "edit", "printf edited > data.txt"); status != 0 {
		t.Fatalf("claimed edit failed: %q", serr)
	}
	delta := f.InspectDelta(author)
	if got := delta.Files["data.txt"]; got == nil || *got != "edited" {
		t.Fatalf("claimed edit was not imported: %v", got)
	}
	if got, staged := delta.Files["ci/git-creds.inc"]; staged {
		t.Fatalf("withheld claimed include was staged as %v", got)
	}
}

func TestShellHarnessGitIgnoresInheritedRepositoryEnvironment(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/build/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "config", "http.https://example.com/.extraheader", "AUTHORIZATION: basic c2VjcmV0")
	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	decoy := t.TempDir()
	t.Setenv("GIT_DIR", decoy)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(decoy, "global"))

	if status, out, _ := runConfined(t, f, verifier, "read-config", "cat .git/config"); status == 0 || strings.Contains(out, "c2VjcmV0") {
		t.Fatalf("inherited GIT_DIR hid repository credentials from the scan (%d): %q", status, out)
	}
	if status, _, serr := runConfined(t, f, c, "build", "mkdir -p build && printf x > build/out"); status != 0 {
		t.Fatalf("ignored build output was not classified under the workspace rules: %q", serr)
	}
	if entries, err := os.ReadDir(decoy); err != nil || len(entries) != 0 {
		t.Fatalf("harness git wrote to the inherited GIT_DIR: %v, %v", entries, err)
	}
}

func TestShellUnreadableRepositoryConfigIsWithheld(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	config, err := os.OpenFile(filepath.Join(root, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := config.WriteString("[http]\n\textraheader = AUTHORIZATION: basic c2VjcmV0\n[broken\n")
	if err := errors.Join(werr, config.Close()); err != nil {
		t.Fatal(err)
	}
	_, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)

	if status, out, _ := runConfined(t, f, verifier, "read-config", "cat .git/config"); status == 0 || strings.Contains(out, "c2VjcmV0") {
		t.Fatalf("a config the scan could not read was exposed (%d): %q", status, out)
	}
}

func TestShellCallStateIsPerSession(t *testing.T) {
	f, root, _ := newStore(t)
	first := vfs.Caller{SessionID: testSession, HostSession: "producer", Agent: "analyst"}
	second := vfs.Caller{SessionID: "other", HostSession: "producer-2", Agent: "analyst"}
	plans := make([]vfs.ShellPlan, 2)
	for i, c := range []vfs.Caller{first, second} {
		plan, err := f.PrepareShell(c, "same-call", "true")
		if err != nil {
			t.Fatal(err)
		}
		plans[i] = plan
	}
	if plans[0].Cwd == plans[1].Cwd {
		t.Fatalf("sessions share a call directory: %s", plans[0].Cwd)
	}
	for i, c := range []vfs.Caller{first, second} {
		name := []string{"first.txt", "second.txt"}[i]
		shellRun(t, plans[i], "0", writeProjected(t, model.OutboxDirName+"/"+name, name))
		if _, err := f.CompleteShell(c, "same-call"); err != nil {
			t.Fatalf("CompleteShell(%s) = %v", c.SessionID, err)
		}
		if got, err := os.ReadFile(filepath.Join(root, model.OutboxDirName, name)); err != nil || string(got) != name {
			t.Fatalf("%s artifact = %q, %v", c.SessionID, got, err)
		}
	}
}

func TestShellHardlinkAliasOfProtectedFileStaysOutOfViews(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	include := filepath.Join(root, "ci", "git-creds.inc")
	if err := os.MkdirAll(filepath.Dir(include), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(include, []byte("[http]\n\textraheader = AUTHORIZATION: basic c2VjcmV0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "config", "include.path", "../ci/git-creds.inc")
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "shared.txt"), []byte("ordinary\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Scan before creating the hardlink so we verify both startup detection on
	// .env and runtime hardlink-alias protection on settings.txt.
	for src, alias := range map[string]string{
		"ci/git-creds.inc": "ci/template.inc",
		".env":             "settings.txt",
		"shared.txt":       "shared-alias.txt",
	} {
		if err := os.Link(filepath.Join(root, src), filepath.Join(root, alias)); err != nil {
			t.Fatal(err)
		}
	}
	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	analyst := vfs.Caller{SessionID: testSession, HostSession: "producer", Agent: "analyst"}

	for _, who := range []struct {
		name string
		c    vfs.Caller
	}{{"staged", c}, {"readonly", verifier}, {"outbox", analyst}} {
		for _, alias := range []string{"ci/template.inc", "settings.txt"} {
			if status, out, _ := runConfined(t, f, who.c, who.name+"-"+alias, "cat "+alias); status == 0 || strings.Contains(out, "c2VjcmV0") || strings.Contains(out, "ghp_") {
				t.Fatalf("%s view exposed %s, an alias of a protected file (%d): %q", who.name, alias, status, out)
			}
		}
		if status, out, serr := runConfined(t, f, who.c, who.name+"-shared", "cat shared-alias.txt"); status != 0 || out != "ordinary\n" {
			t.Fatalf("%s view withheld an ordinary hardlink (%d): %q %q", who.name, status, out, serr)
		}
	}
}

func TestShellCapturedCredentialIncludeStaysWithheld(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	include := filepath.Join(root, "ci", "git-creds.inc")
	if err := os.MkdirAll(filepath.Dir(include), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(include, []byte("[http]\n\textraheader = AUTHORIZATION: basic c2VjcmV0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "config", "include.path", "../ci/git-creds.inc")
	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt", "ci/git-creds.inc")
	if err := os.WriteFile(include, []byte("[core]\n\tautocrlf = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if status, out, _ := runConfined(t, f, c, "captured", "cat ci/git-creds.inc"); strings.Contains(out, "c2VjcmV0") {
		t.Fatalf("staged view exposed credentials captured before the file was sanitized (%d): %q", status, out)
	}
	if got, staged := f.InspectDelta(author).Files["ci/git-creds.inc"]; staged {
		t.Fatalf("withheld captured include was staged as %v", got)
	}
}

// Capture reads claimed paths outside the shell's confinement: a link a command
// plants over a claimed path's directory fails the capture instead of
// importing the link's target.
func TestShellCaptureRefusesLinkedClaimAncestor(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "config"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "config"), []byte("host-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "src/config")

	plan, err := f.PrepareShell(c, "planted", "true")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", func(stage string) {
		if err := os.RemoveAll(filepath.Join(stage, "src")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(stage, "src")); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := f.CompleteShell(c, "planted"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell through a linked ancestor = %v, want ErrInvalidPath", err)
	}
	if got, _, err := f.ReadMergedLocked(key, "src/config"); err != nil || string(got) != "base" {
		t.Fatalf("src/config after refused capture = %q, %v; want the unstaged base", got, err)
	}
}

// On a case-insensitive volume, such as macOS's default, a link named SRC is
// the src directory: capture must not import its target there either.
func TestShellCaptureRefusesCaseAliasedClaimAncestor(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "config"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "config"), []byte("host-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "src/config")

	var caseInsensitive bool
	plan, err := f.PrepareShell(c, "aliased", "true")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", func(stage string) {
		if err := os.RemoveAll(filepath.Join(stage, "src")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(stage, "SRC")); err != nil {
			t.Fatal(err)
		}
		_, aliasErr := os.Lstat(filepath.Join(stage, "src"))
		caseInsensitive = aliasErr == nil
	})
	_, completeErr := f.CompleteShell(c, "aliased")
	// Where src and SRC are distinct names, src is simply deleted.
	if caseInsensitive && !errors.Is(completeErr, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell through a case alias = %v, want ErrInvalidPath", completeErr)
	} else if !caseInsensitive && completeErr != nil {
		t.Fatalf("CompleteShell with src deleted = %v, want nil", completeErr)
	}
	if got, _, err := f.ReadMergedLocked(key, "src/config"); err != nil || string(got) == "host-secret" {
		t.Fatalf("src/config after the aliased capture = %q, %v; the link's target must not be imported", got, err)
	}
}

// The view's read-only links into the workspace may name files: a submodule's
// .git file and an absolute link to a workspace file still let the shell run.
func TestShellStagedViewGrantsLinkedFiles(t *testing.T) {
	f, root, state := newStore(t)
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: ../elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(canonRoot, "data.txt"), filepath.Join(root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "out.txt")

	if status, out, serr := runConfined(t, f, c, "linked-files", "cat alias.txt"); status != 0 || out != "base-data" {
		t.Fatalf("cat through a linked file = %d, %q, stderr %q", status, out, serr)
	}
}

// A workspace that a system or PATH read grant contains is still read only
// through the staged view.
func TestShellStagedViewHidesWorkspaceUnderPathGrant(t *testing.T) {
	f, root, state := newStore(t)
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(canonRoot)+string(filepath.ListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	if status, out, _ := runConfined(t, f, c, "under-path", "cat "+filepath.Join(canonRoot, "data.txt")); status == 0 || strings.Contains(out, "base-data") {
		t.Fatalf("absolute read under a PATH grant = %d, %q; want it refused", status, out)
	}
}

// A staged author's shell knows the workspace only through its view: an
// absolute workspace path is refused with the relative path to use, while
// relative paths and read-only git work.
func TestShellStagedViewIsTheWorkspace(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	plan, err := f.PrepareShell(c, "absolute", "cat "+filepath.Join(canonRoot, "data.txt"))
	if err != nil {
		t.Fatal(err)
	}
	status, _, serr, execErr := execPlan(t, plan)
	if execErr != nil || status == 0 || !strings.Contains(serr, "./x for "+canonRoot+"/x") {
		t.Fatalf("absolute workspace read = %d, %v, stderr %q; want a refusal naming the relative path", status, execErr, serr)
	}
	if _, err := f.CompleteShell(c, "absolute"); err != nil {
		t.Fatal(err)
	}

	if status, out, serr := runConfined(t, f, c, "relative", "cat data.txt && git status --short"); status != 0 || !strings.Contains(out, "base-data") {
		t.Fatalf("relative read and git status = %d, %q, stderr %q", status, out, serr)
	}
}

func TestShellSiblingSessionScratchIsolated(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessA := vfs.Caller{SessionID: testSession, HostSession: "session-a", Agent: "analyst"}
	sessB := vfs.Caller{SessionID: testSession, HostSession: "session-b", Agent: "analyst"}
	author, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	planA, err := f.PrepareShell(sessA, "a-write", `printf session-a-secret > "$TMPDIR/note.txt"`)
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, planA); execErr != nil || status != 0 {
		t.Fatalf("session A write = (%d, %v): %q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(sessA, "a-write"); err != nil {
		t.Fatal(err)
	}

	// Same session still sees its persisted scratch on a later command.
	if status, out, serr := runConfined(t, f, sessA, "a-read", `cat "$TMPDIR/note.txt"`); status != 0 || out != "session-a-secret" {
		t.Fatalf("session A second call lost scratch (%d): out=%q stderr=%q", status, out, serr)
	}

	secretPath := filepath.Join(planA.Scratch, "note.txt")
	// Sibling unbound session cannot read session A's scratch.
	if status, out, _ := runConfined(t, f, sessB, "b-snoop", "cat "+secretPath); status == 0 || strings.Contains(out, "session-a-secret") {
		t.Fatalf("sibling session read session A scratch (%d): out=%q", status, out)
	}
	// Bound author cannot read session A's scratch either.
	if status, out, _ := runConfined(t, f, author, "author-snoop", "cat "+secretPath); status == 0 || strings.Contains(out, "session-a-secret") {
		t.Fatalf("bound author read unbound session A scratch (%d): out=%q", status, out)
	}

	if err := f.DropSessionScratch(sessA.HostSession); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(planA.Scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("session A scratch after DropSessionScratch: %v; want removed", err)
	}
	if err := f.DropSessionScratch(sessB.HostSession); err != nil {
		t.Fatal(err)
	}
}

func TestShellConfinedDeniesLaterSessionScratchUnderPathGrant(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, ".cache")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("PATH", strings.Join([]string{home, cache, os.Getenv("PATH")}, string(filepath.ListSeparator)))

	f, _, _ := newStore(t)
	first := vfs.Caller{SessionID: testSession, HostSession: "later-first", Agent: "analyst"}
	second := vfs.Caller{SessionID: testSession, HostSession: "later-second", Agent: "analyst"}
	plan, err := f.PrepareShell(first, "read", `printf ready; IFS= read -r target && cat "$target"`)
	if err != nil {
		t.Fatal(err)
	}
	in, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close(); _ = send.Close() }()
	recv, out := io.Pipe()
	defer func() { _ = recv.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	type runOut struct {
		status int
		err    error
	}
	done := make(chan runOut, 1)
	go func() {
		st, execErr := vfs.ExecShell(ctx, plan.SpecPath, in, out, &stderr)
		_ = out.Close()
		done <- runOut{status: st, err: execErr}
	}()
	ready := make([]byte, 5)
	if _, err := io.ReadFull(recv, ready); err != nil || string(ready) != "ready" {
		t.Fatalf("shell startup: %q, %v", ready, err)
	}
	later, err := f.PrepareShell(second, "write", "true")
	if err != nil {
		t.Fatal(err)
	}
	writeProjected(t, "note", "private")(later.Scratch)
	if _, err := io.WriteString(send, filepath.Join(later.Scratch, "note")+"\n"); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(recv)
	res := <-done
	denied := strings.Contains(stderr.String(), "Operation not permitted") || strings.Contains(stderr.String(), "Permission denied")
	if res.status == 0 || res.err != nil || err != nil || len(data) != 0 || !denied {
		t.Fatalf("later sibling read under PATH grant: status=%d out=%q readErr=%v execErr=%v stderr=%q", res.status, data, err, res.err, stderr.String())
	}
}

func TestShellConfinedDeniesWorkspaceContainedSiblingScratch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	f, root, state := newStore(t)
	cache := filepath.Join(root, ".cache")
	t.Setenv("XDG_CACHE_HOME", cache)
	if err := os.WriteFile(filepath.Join(root, "readme.txt"), []byte("workspace-public\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sessA := vfs.Caller{SessionID: testSession, HostSession: "ws-cache-a", Agent: "analyst"}
	sessB := vfs.Caller{SessionID: testSession, HostSession: "ws-cache-b", Agent: "analyst"}
	verifier := vfs.Caller{SessionID: testSession, HostSession: "ws-cache-ro", Agent: "verify"}
	author, _ := delegate(t, f, state, testSession, "dev", "unit-ws-cache", "readme.txt")

	if status, _, serr := runConfined(t, f, sessA, "seed-a", `printf secret-from-a > "$TMPDIR/a.txt"`); status != 0 {
		t.Fatalf("seed-a failed (%d): %q", status, serr)
	}
	planA, err := f.PrepareShell(sessA, "loc-a", "true")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.CompleteShell(sessA, "loc-a"); err != nil {
		t.Fatal(err)
	}
	targetA := filepath.Join(planA.Scratch, "a.txt")

	for _, tc := range []struct {
		name   string
		caller vfs.Caller
	}{
		{"readonly-verify", verifier},
		{"outbox-sibling", sessB},
		{"staged-author", author},
	} {
		// Workspace file and own scratch stay usable while sibling scratch inside the workspace is blocked.
		if status, out, serr := runConfined(t, f, tc.caller, tc.name+"-ok", `cat readme.txt && printf ok > "$TMPDIR/own.txt" && cat "$TMPDIR/own.txt"`); status != 0 || !strings.Contains(out, "workspace-public") {
			t.Fatalf("%s own workspace/scratch failed (%d): out=%q stderr=%q", tc.name, status, out, serr)
		}
		if status, out, _ := runConfined(t, f, tc.caller, tc.name+"-snoop", "cat "+targetA); status == 0 || strings.Contains(out, "secret-from-a") {
			t.Fatalf("%s read workspace-contained sibling scratch (%d): out=%q", tc.name, status, out)
		}
	}
}
