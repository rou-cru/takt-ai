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
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

// everythingWritable is the write grant of an approved out-of-workspace command.
const everythingWritable = "/"

// shellRun stands in for the sandboxed command: it writes into the projection
// the coordinator prepared and records the status the supervisor confirms.
func shellRun(t *testing.T, plan vfs.ShellPlan, status string, mutate func(projection string)) {
	t.Helper()
	if mutate != nil {
		mutate(plan.Cwd)
	}
	if err := os.WriteFile(plan.Confirm, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeProjected writes content at rel in the projection.
func writeProjected(t *testing.T, rel, content string) func(string) {
	return func(projection string) {
		if err := os.WriteFile(filepath.Join(projection, rel), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// canonical resolves path's symlinks, so macOS's /var and /private/var
// spellings of one temporary directory compare equal.
func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %q: %v", path, err)
	}
	return resolved
}

// lastEntry is the latest journal entry.
func lastEntry(t *testing.T, f *vfs.FS) vfs.JournalEntry {
	t.Helper()
	var last vfs.JournalEntry
	for after := -1; ; {
		page := f.JournalPage("", "", after, vfs.MaxJournalPageSize)
		if len(page) == 0 {
			return last
		}
		last = page[len(page)-1]
		after = last.Seq
	}
}

func TestShellMutationIsStagedAndDiskUntouched(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("line1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	plan, err := f.PrepareShell(c, "shell-1", "sed 's/line1/changed/' data.txt > out && cat out > data.txt", state)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Decision != vfs.ShellAllow || !plan.Capture {
		t.Fatalf("plan = %+v; want an allowed, captured mutation", plan)
	}
	if plan.Writable[0] != filepath.Join(plan.Cwd, "data.txt") {
		t.Fatalf("writable = %v; want the projection copy", plan.Writable)
	}
	// The real workspace is invisible to the command; only the projection is.
	if plan.Private[0] != state || plan.Private[len(plan.Private)-1] != canonical(t, root) {
		t.Fatalf("private = %v; want the state directory and the workspace", plan.Private)
	}
	shellRun(t, plan, "0", writeProjected(t, "data.txt", "changed\n"))

	result, err := f.CompleteShell(c, "shell-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.InspectDelta(key).Files) != 1 || result.Revision == 0 || result.DeltaHash == "" {
		t.Fatalf("result = %+v; want the shell mutation staged", result)
	}
	content, err := os.ReadFile(filepath.Join(root, "data.txt"))
	if err != nil || string(content) != "line1\n" {
		t.Fatalf("workspace = %q (%v); want the untouched base before consolidation", content, err)
	}
	if got := readAs(t, f, c, "read", "data.txt", ""); string(got.Content) != "changed\n" {
		t.Fatalf("merged view = %q; want the staged shell delta", got.Content)
	}
	// One transaction per command: identity, input revision, both delta hashes
	// and the command's own status.
	var shell vfs.JournalEntry
	for _, e := range f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		if e.Operation == vfs.OpShell {
			shell = e
		}
	}
	if shell.CallID != "shell-1" || shell.AfterHash != result.DeltaHash || shell.BeforeHash == shell.AfterHash ||
		shell.Agent != "dev" || !strings.Contains(shell.Outcome, "status 0 from revision 0") {
		t.Fatalf("journal entry = %+v; want one shell transaction with its hashes and outcome", shell)
	}
}

func TestShellReeditRetainsCompletedCycleAttribution(t *testing.T) {
	g := newGCRig(t)
	consolidatedCycle(g, "collector")
	if err := g.f.CompleteCycle("cycle-1"); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, g.f, g.state, "s", "dev", "ordinary", "a.txt")
	plan, err := g.f.PrepareShell(c, "ordinary-shell", "printf corrected > a.txt", g.state)
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", writeProjected(t, "a.txt", "corrected"))
	if _, err := g.f.CompleteShell(c, "ordinary-shell"); err != nil {
		t.Fatal(err)
	}
	if content, ok := g.disk("a.txt"); !ok || content != "new-a" {
		t.Fatalf("shell reedit changed physical work: %q %v", content, ok)
	}
	var mutations, transactions int
	for _, e := range g.f.JournalPage("s", "ordinary", -1, vfs.MaxJournalPageSize) {
		if e.Operation == vfs.OpPatch {
			mutations++
			if e.Path != "a.txt" || e.ReeditOfCycleID != "cycle-1" || e.ReeditOfMandateClass != "dead-code" || e.CallID != "ordinary-shell" {
				t.Fatalf("unattributed shell mutation: %+v", e)
			}
		}
		if e.Operation == vfs.OpShell {
			transactions++
			if e.Path != "" || e.CallID != "ordinary-shell" {
				t.Fatalf("shell transaction lost identity or invented a path: %+v", e)
			}
		}
	}
	if mutations != 1 || transactions != 1 {
		t.Fatalf("got %d attributed mutations and %d transactions", mutations, transactions)
	}
}

func TestShellFailedCommandKeepsUnverifiedDelta(t *testing.T) {
	f, _, state := newStore(t)
	c, key := delegate(t, f, state, testSession, "dev", "unit", "notes.txt")
	plan, err := f.PrepareShell(c, "shell-fail", "printf half > notes.txt && exit 1", state)
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "1", writeProjected(t, "notes.txt", "half"))
	if _, err := f.CompleteShell(c, "shell-fail"); err != nil {
		t.Fatal(err)
	}
	claim, _ := claimOf(f, key)
	if len(f.InspectDelta(key).Files) != 1 || len(claim.Verdicts) != 0 {
		t.Fatalf("delta = %+v, claim = %+v; want the failed command's delta retained and unverified", f.InspectDelta(key), claim)
	}
	if entry := lastEntry(t, f); !strings.Contains(entry.Outcome, "status 1") {
		t.Fatalf("journal outcome = %q; want the failing status recorded", entry.Outcome)
	}
}

func TestShellImportRefusesUnconfirmedDescendants(t *testing.T) {
	f, _, state := newStore(t)
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	plan, err := f.PrepareShell(c, "shell-escape", "printf x > data.txt", state)
	if err != nil {
		t.Fatal(err)
	}
	// No confirmation record: a descendant may still be writing.
	writeProjected(t, "data.txt", "x")(plan.Cwd)
	if _, err := f.CompleteShell(c, "shell-escape"); !errors.Is(err, vfs.ErrShellDescendants) {
		t.Fatalf("CompleteShell = %v; want ErrShellDescendants", err)
	}
	if len(f.InspectDelta(key).Files) != 0 {
		t.Fatal("imported while descendants were unconfirmed")
	}
}

func TestShellImportIsSingleUse(t *testing.T) {
	f, _, state := newStore(t)
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	plan, err := f.PrepareShell(c, "shell-replay", "printf x > data.txt", state)
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", writeProjected(t, "data.txt", "x"))
	if _, err := f.CompleteShell(c, "shell-replay"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CompleteShell(c, "shell-replay"); err == nil {
		t.Fatal("CompleteShell replay = nil; want the consumed call rejected")
	}
}

// A write staged while the command ran is never overwritten by its import.
func TestShellImportRefusesStagedWorkThatMoved(t *testing.T) {
	f, _, state := newStore(t)
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt", "other.txt")
	plan, err := f.PrepareShell(c, "shell-race", "printf x > data.txt", state)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f, c, "concurrent", "other.txt", "kept")
	shellRun(t, plan, "0", writeProjected(t, "data.txt", "x"))
	if _, err := f.CompleteShell(c, "shell-race"); !errors.Is(err, vfs.ErrStaleRevision) {
		t.Fatalf("CompleteShell after a concurrent write = %v; want ErrStaleRevision", err)
	}
	if got, ok := stagedContent(f, key, "other.txt"); !ok || got != "kept" {
		t.Fatalf("concurrent write = %q, %v; want it kept", got, ok)
	}
	if _, ok := stagedContent(f, key, "data.txt"); ok {
		t.Fatal("the refused import staged its projection")
	}
}

func TestShellImportBelongsToThePreparingDelegation(t *testing.T) {
	f, _, state := newStore(t)
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	if _, err := f.CompleteShell(c, "never-prepared"); !errors.Is(err, vfs.ErrIdentity) && !errors.Is(err, vfs.ErrNoAdmission) {
		t.Fatalf("CompleteShell without preparation = %v; want ErrIdentity", err)
	}
	plan, err := f.PrepareShell(c, "shell-own", "printf x > data.txt", state)
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", writeProjected(t, "data.txt", "x"))
	other := c
	other.HostSession = "another-host"
	if _, err := f.CompleteShell(other, "shell-own"); !errors.Is(err, vfs.ErrIdentity) && !errors.Is(err, vfs.ErrNoAdmission) {
		t.Fatalf("CompleteShell from another host session = %v; want ErrIdentity", err)
	}
	if _, err := f.PrepareShell(c, "", "ls", state); !errors.Is(err, vfs.ErrIdentity) && !errors.Is(err, vfs.ErrNoAdmission) {
		t.Fatalf("PrepareShell(no call id) = %v; want ErrIdentity", err)
	}
}

// TestShellDecisions checks the allow, deny and approval-gated decision for shell
// commands of a scoped author, a verifier, and a caller holding no binding.
func TestShellDecisions(t *testing.T) {
	f, root, state := newStore(t)
	scoped, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	unbound := callerOf(testSession, "fix", "elsewhere")
	workspace := canonical(t, root)
	cases := []struct {
		name     string
		caller   vfs.Caller
		command  string
		decision string
	}{
		{"read-only inspection needs no approval", scoped, "grep -rn todo . 2>/dev/null", vfs.ShellAllow},
		{"inspection without a binding", unbound, "ls -la", vfs.ShellAllow},
		{"captured workspace mutation", scoped, "printf x > data.txt", vfs.ShellAllow},
		{"verifier reads project context", verifier, "cat AGENTS.md && grep -rn invariants src", vfs.ShellAllow},
		{"verifier runs validation", verifier, "go test ./...", vfs.ShellAllow},
		{"verifier uses network for validation", verifier, "curl -I https://example.com", vfs.ShellAllow},
		{"mutation without a declared scope", verifier, "printf x > data.txt", vfs.ShellDeny},
		{"mutation with no binding at all", unbound, "printf x > data.txt", vfs.ShellDeny},
		{"quoted arrow is not a redirect", verifier, `node -e "const f = x => x"`, vfs.ShellAllow},
		{"quoted mutating word is a pattern", verifier, `grep -n "install" README.md`, vfs.ShellAllow},
		{"unquoted redirect after a quoted span", verifier, `echo "a" > data.txt`, vfs.ShellDeny},
		{"mutating git denied for execution", scoped, "git commit -m wip", vfs.ShellDeny},
		{"read-only git allowed", scoped, "git log --oneline", vfs.ShellAllow},
		{"listing tracked files is read-only git", scoped, "git ls-files -- data.txt", vfs.ShellAllow},
		{"privilege escalation is approval-gated", scoped, "sudo tee /etc/hosts", vfs.ShellAsk},
		{"host-wide install is approval-gated", scoped, "brew install jq", vfs.ShellAsk},
		{"global toolchain operation is approval-gated", scoped, "npm install -g takt", vfs.ShellAsk},
		{"mutation outside the workspace is approval-gated", scoped, "cp data.txt /etc/takt.conf", vfs.ShellAsk},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan, err := f.PrepareShell(c.caller, "call-"+c.name, c.command, state)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Decision != c.decision {
				t.Fatalf("decision = %q (%s); want %q", plan.Decision, plan.Reason, c.decision)
			}
			if plan.Decision == vfs.ShellDeny {
				if plan.Cwd != "" || plan.Writable != nil {
					t.Fatalf("denied plan carries a sandbox layout: %+v", plan)
				}
				return
			}
			if c.caller == verifier && plan.Decision == vfs.ShellAllow {
				if plan.Cwd != workspace || len(plan.Writable) != 1 || plan.Writable[0] != plan.Scratch ||
					len(plan.Protected) == 0 || plan.Protected[0] != workspace {
					t.Fatalf("verifier validation must read project context and write only scratch: %+v", plan)
				}
			}
			if !strings.Contains(plan.Reason, c.command) {
				t.Fatalf("reason %q does not identify the exact command", plan.Reason)
			}
			// Only an approved command may write outside the workspace, and never
			// the workspace itself.
			if plan.Decision == vfs.ShellAsk && (plan.Writable[0] != everythingWritable || plan.Protected[0] != workspace) {
				t.Fatalf("approved plan = %+v; want the approval's grant with the workspace still denied", plan)
			}
		})
	}
}

// TestShellPlanCarriesTheUsersNetworkAllowlistOnlyWhenConfigured checks that
// the network stays unrestricted unless the user configured an allowlist.
func TestShellPlanCarriesTheUsersNetworkAllowlistOnlyWhenConfigured(t *testing.T) {
	f, _, state := newStore(t)
	c := callerOf(testSession, "fix", "u")
	t.Setenv(model.EnvSandboxAllowedDomains, "")
	open, err := f.PrepareShell(c, "net-open", "ls", state)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(open)
	if open.AllowedDomains != nil || strings.Contains(string(raw), "allowedDomains") {
		t.Fatalf("plan without a configured allowlist = %s; want the network unrestricted", raw)
	}
	t.Setenv(model.EnvSandboxAllowedDomains, " github.com, *.npmjs.org ,,")
	limited, err := f.PrepareShell(c, "net-limited", "ls", state)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"github.com", "*.npmjs.org"}; !slices.Equal(limited.AllowedDomains, want) {
		t.Fatalf("allowed domains = %v; want %v", limited.AllowedDomains, want)
	}
}

func TestShellInspectionDeniesReadingSecrets(t *testing.T) {
	f, root, state := newStore(t)
	for _, rel := range []string{".env", "cmd/app/.env.local", "deploy/tls.key", "secrets/token", "src/main.go", "node_modules/pkg/.env"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := f.PrepareShell(callerOf(testSession, "fix", "u"), "inspect", "cat .env", state)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Decision != vfs.ShellAllow {
		t.Fatalf("inspection decision = %s (%s)", plan.Decision, plan.Reason)
	}
	// The external event store's directory is denied whole, covering journal
	// files SQLite creates after preparation, without creating .takt-ai inside root.
	storePath, err := obs.StorePath(root)
	if err != nil {
		t.Fatal(err)
	}
	if !containsCanonicalPath(t, plan.Private, filepath.Dir(storePath)) {
		t.Errorf("inspection may read event store dir %s; private = %v", filepath.Dir(storePath), plan.Private)
	}
	if _, statErr := os.Stat(filepath.Join(root, obs.StateDirName)); !os.IsNotExist(statErr) {
		t.Errorf("PrepareShell created %s inside workspace: %v", obs.StateDirName, statErr)
	}
	for _, rel := range []string{".env", "cmd/app/.env.local", "deploy/tls.key", "secrets"} {
		if !containsCanonicalPath(t, plan.Private, filepath.Join(root, filepath.FromSlash(rel))) {
			t.Errorf("inspection may read %s; private = %v", rel, plan.Private)
		}
	}
	for _, rel := range []string{"src/main.go", "secrets/token"} {
		if containsCanonicalPath(t, plan.Private, filepath.Join(root, filepath.FromSlash(rel))) {
			t.Errorf("%s listed individually; private = %v", rel, plan.Private)
		}
	}
}

func TestShellPlanSandboxModeValidation(t *testing.T) {
	f, _, state := newStore(t)
	c := callerOf(testSession, "fix", "u")

	defaultPlan, err := f.PrepareShell(c, "mode-default", "ls", state)
	if err != nil {
		t.Fatal(err)
	}
	if defaultPlan.SandboxMode != model.SandboxModeBubblewrap {
		t.Fatalf("default SandboxMode = %q; want %q", defaultPlan.SandboxMode, model.SandboxModeBubblewrap)
	}

	t.Setenv(model.EnvSandboxMode, model.SandboxModeHostIsolated)
	hostPlan, err := f.PrepareShell(c, "mode-host", "ls", state)
	if err != nil {
		t.Fatal(err)
	}
	if hostPlan.SandboxMode != model.SandboxModeHostIsolated {
		t.Fatalf("host-isolated SandboxMode = %q; want %q", hostPlan.SandboxMode, model.SandboxModeHostIsolated)
	}

	t.Setenv(model.EnvSandboxMode, "unrestricted")
	if _, err := f.PrepareShell(c, "mode-invalid", "ls", state); err == nil {
		t.Fatal("PrepareShell accepted unknown TAKT_SANDBOX_MODE")
	}
}

// containsCanonicalPath compares filesystem identities.
func containsCanonicalPath(t *testing.T, paths []string, want string) bool {
	t.Helper()
	want = canonical(t, want)
	for _, path := range paths {
		if canonical(t, path) == want {
			return true
		}
	}
	return false
}

// TestShellPlansDenyHomeSecretsAndForeignProjections checks that a captured
// mutation cannot read the user's home credentials, and that an inspection
// cannot read another call's projection of its author's staged files.
func TestShellPlansDenyHomeSecretsAndForeignProjections(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("line1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	// The inspection is prepared first: a projection created after it must
	// stay unreadable to it.
	inspection, err := f.PrepareShell(callerOf(testSession, "fix", "u"), "inspect", "cat data.txt", state)
	if err != nil {
		t.Fatal(err)
	}
	mutation, err := f.PrepareShell(c, "shell-1", "printf x > data.txt", state)
	if err != nil {
		t.Fatal(err)
	}
	if !containsCanonicalPath(t, mutation.Private, filepath.Join(home, ".ssh")) {
		t.Errorf("mutation may read home credentials; private = %v", mutation.Private)
	}
	if !coveredBy(t, inspection.Unreadable, mutation.Cwd) || coveredBy(t, inspection.Readable, mutation.Cwd) {
		t.Errorf("inspection may read the later projection %s; unreadable = %v, readable = %v", mutation.Cwd, inspection.Unreadable, inspection.Readable)
	}
	if !containsCanonicalPath(t, inspection.Private, filepath.Join(home, ".ssh")) {
		t.Errorf("inspection may read home credentials; private = %v", inspection.Private)
	}
}

// coveredBy reports whether path is one of dirs or lies below one of them.
func coveredBy(t *testing.T, dirs []string, path string) bool {
	t.Helper()
	path = canonical(t, path)
	for _, dir := range dirs {
		dir = canonical(t, dir)
		if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// TestShellPlanKeepsItsOwnRootOutsideEveryDenial checks that a command can use
// its own root: no read-and-write or write denial covers the projection, the
// scratch or the confirmation, and every allowed plan names its write-denied
// paths, which the plugin requires.
func TestShellPlanKeepsItsOwnRootOutsideEveryDenial(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, root, state := newStore(t)
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	for _, command := range []string{"printf x > data.txt", "ls"} {
		plan, err := f.PrepareShell(c, "call-"+command, command, state)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(plan)
		if len(plan.Protected) == 0 || !strings.Contains(string(raw), `"protected"`) {
			t.Fatalf("%q plan = %s; want its write-denied paths named", command, raw)
		}
		own := []string{plan.Scratch, filepath.Dir(plan.Confirm)}
		if plan.Cwd != canonical(t, root) {
			own = append(own, plan.Cwd)
			// The sandbox re-allows the scratch; each projected file is re-allowed
			// by name, never through a directory bound back read-only over it.
			for _, path := range plan.Writable {
				if !slices.Contains(plan.Readable, path) {
					t.Errorf("%q: projected %s unreadable to its own command; readable = %v", command, path, plan.Readable)
				}
			}
		}
		for _, path := range own {
			if coveredBy(t, slices.Concat(plan.Private, plan.Protected), path) {
				t.Errorf("%q: %s lies under a write denial; private = %v, protected = %v", command, path, plan.Private, plan.Protected)
			}
			for _, readable := range plan.Readable {
				if strings.HasPrefix(path, readable+string(filepath.Separator)) {
					t.Errorf("%q: readable %s would bind %s back read-only", command, readable, path)
				}
			}
		}
	}
}

// TestShellCapturesACommandNamingAClaimedPath checks that the claim, not the
// command's verbs, decides capture, and that binary output is staged byte for byte.
func TestShellCapturesACommandNamingAClaimedPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, root, state := newStore(t)
	c, key := delegate(t, f, state, testSession, "dev", "unit", "assets/x.png")
	for i, command := range []string{
		"rsvg-convert in.svg -o assets/x.png",
		"magick in.svg --output=./assets/x.png",
		"rsvg-convert in.svg -o " + filepath.Join(canonical(t, root), "assets", "x.png"),
	} {
		plan, err := f.PrepareShell(c, "name-"+strconv.Itoa(i), command, state)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Decision != vfs.ShellAllow || plan.Cwd == canonical(t, root) {
			t.Fatalf("%q plan = %+v; want a captured projection", command, plan)
		}
	}
	// Naming a claimed path does not make an outside path a write target.
	read, err := f.PrepareShell(c, "read", "diff /tmp/expected.txt assets/x.png", state)
	if err != nil {
		t.Fatal(err)
	}
	if read.Decision != vfs.ShellAllow || slices.Contains(read.Writable, "/") {
		t.Fatalf("reading an outside path beside a claimed one = %+v; want it allowed with no outside write", read)
	}
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	plan, err := f.PrepareShell(c, "png", "rsvg-convert in.svg -o assets/x.png", state)
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", writeProjected(t, "assets/x.png", png))
	if _, err := f.CompleteShell(c, "png"); err != nil {
		t.Fatal(err)
	}
	if got, ok := stagedContent(f, key, "assets/x.png"); !ok || got != png {
		t.Fatalf("staged = %q, %v; want the PNG bytes unchanged", got, ok)
	}
}

// TestShellScratchLastsUntilTheWorkEnds checks that an author's commands share
// one scratch, kept between commands and removed once its work is discarded.
func TestShellScratchLastsUntilTheWorkEnds(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, _, state := newStore(t)
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	first, err := f.PrepareShell(c, "first", "ls", state)
	if err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(first.Scratch, "gen.js")
	if err := os.WriteFile(kept, []byte("work"), 0o600); err != nil {
		t.Fatal(err)
	}
	shellRun(t, first, "0", nil)
	if _, err := f.CompleteShell(c, "first"); err != nil {
		t.Fatal(err)
	}
	second, err := f.PrepareShell(c, "second", "ls", state)
	if err != nil {
		t.Fatal(err)
	}
	if second.Scratch != first.Scratch {
		t.Fatalf("scratch = %s then %s; want one per author", first.Scratch, second.Scratch)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("work kept in the scratch is gone after a command: %v", err)
	}
	if err := f.DiscardAs(orchestrator(testSession), key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch after discard: %v; want it removed", err)
	}
	// An unbound command has no work to outlast: its scratch ends with the call.
	unbound, err := f.PrepareShell(orchestrator(testSession), "unbound", "ls", state)
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, unbound, "0", nil)
	if _, err := f.CompleteShell(orchestrator(testSession), "unbound"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unbound.Scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unbound scratch after its call: %v; want it removed", err)
	}
}

// TestShellPlansDenyEveryTaktStateDirectory checks that a specialist reads no
// Takt state on the host, its other workspaces' included, while the managed
// CodeGraph install stays readable.
func TestShellPlansDenyEveryTaktStateDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	managed := filepath.Join(home, ".takt-ai", "codegraph")
	if err := os.MkdirAll(managed, 0o700); err != nil {
		t.Fatal(err)
	}
	_, _, otherState := newStore(t)
	f, _, state := newStore(t)
	plan, err := f.PrepareShell(callerOf(testSession, "fix", "u"), "inspect", "cat x", state)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.Join(home, ".takt-ai"), otherState} {
		if !containsCanonicalPath(t, plan.Private, dir) {
			t.Errorf("inspection may read %s; private = %v", dir, plan.Private)
		}
	}
	if !containsCanonicalPath(t, plan.Readable, managed) {
		t.Errorf("managed CodeGraph unreadable; readable = %v", plan.Readable)
	}
}

// TestShellInspectionDeniesSecretBelowGlobName checks that a secret whose path
// the sandbox cannot spell literally is denied through its enclosing directory.
func TestShellInspectionDeniesSecretBelowGlobName(t *testing.T) {
	f, root, state := newStore(t)
	p := filepath.Join(root, "conf", "a[1]", ".env")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := f.PrepareShell(callerOf(testSession, "fix", "u"), "inspect", "cat conf/a?1?/.env", state)
	if err != nil {
		t.Fatal(err)
	}
	if !containsCanonicalPath(t, plan.Private, filepath.Join(root, "conf")) {
		t.Errorf("inspection may read %s; private = %v", p, plan.Private)
	}
}
