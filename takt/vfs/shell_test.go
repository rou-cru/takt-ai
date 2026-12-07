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
	"strconv"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

// shellRun stands in for the supervised command: it writes into the projection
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

	plan, err := f.PrepareShell(c, "shell-1", "sed 's/line1/changed/' data.txt > out && cat out > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Decision != vfs.ShellAllow || !plan.Capture {
		t.Fatalf("plan = %+v; want an allowed, captured mutation", plan)
	}
	// The command runs in its projection, never in the workspace itself.
	if strings.HasPrefix(plan.Cwd, canonical(t, root)) {
		t.Fatalf("cwd = %s; want the projection outside the workspace", plan.Cwd)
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
	plan, err := g.f.PrepareShell(c, "ordinary-shell", "printf corrected > a.txt")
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
	plan, err := f.PrepareShell(c, "shell-fail", "printf half > notes.txt && exit 1")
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
	plan, err := f.PrepareShell(c, "shell-escape", "printf x > data.txt")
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
	plan, err := f.PrepareShell(c, "shell-replay", "printf x > data.txt")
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
	plan, err := f.PrepareShell(c, "shell-race", "printf x > data.txt")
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
	plan, err := f.PrepareShell(c, "shell-own", "printf x > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", writeProjected(t, "data.txt", "x"))
	other := c
	other.HostSession = "another-host"
	if _, err := f.CompleteShell(other, "shell-own"); !errors.Is(err, vfs.ErrIdentity) && !errors.Is(err, vfs.ErrNoAdmission) {
		t.Fatalf("CompleteShell from another host session = %v; want ErrIdentity", err)
	}
	if _, err := f.PrepareShell(c, "", "ls"); !errors.Is(err, vfs.ErrIdentity) && !errors.Is(err, vfs.ErrNoAdmission) {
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
		{"unbound quoted sh -c write denied", unbound, `sh -c 'printf x > data.txt'`, vfs.ShellDeny},
		{"verifier quoted bash -lc rm denied", verifier, `bash -lc "rm data.txt"`, vfs.ShellDeny},
		{"unbound wrapped shell write denied", unbound, `env -i /bin/sh -c 'echo x >> data.txt'`, vfs.ShellDeny},
		{"unbound eval write denied", unbound, `eval 'touch data.txt'`, vfs.ShellDeny},
		{"unbound double-quoted substitution write denied", unbound, `echo "$(printf x > data.txt)"`, vfs.ShellDeny},
		{"unbound find -exec rm denied", unbound, `find . -exec rm {} +`, vfs.ShellDeny},
		{"unbound quoted sh -c read-only grep allowed", unbound, `sh -c 'grep -n "install" README.md'`, vfs.ShellAllow},
		{"unbound single-quoted literal substitution allowed", unbound, `echo '$(printf x > data.txt)'`, vfs.ShellAllow},
		{"sensitive .env read denied for scoped author", scoped, "cat .env", vfs.ShellDeny},
		{"sensitive nested .env.local denied for verifier", verifier, "cat config/.env.local", vfs.ShellDeny},
		{"sensitive input redirect denied for unbound", unbound, "cat <.env", vfs.ShellDeny},
		{"sensitive home aws credentials denied", verifier, "head ~/.aws/credentials", vfs.ShellDeny},
		{"sensitive home kubeconfig denied", scoped, "kubectl --kubeconfig ~/.kube/config get pods", vfs.ShellDeny},
		{"sensitive home helm repositories denied", scoped, "cat ~/.config/helm/repositories.yaml", vfs.ShellDeny},
		{"sensitive macOS helm repositories denied", verifier, "cat ~/Library/Preferences/helm/repositories.yaml", vfs.ShellDeny},
		{"sensitive macOS helm registry denied", scoped, "cat ~/Library/Preferences/helm/registry/config.json", vfs.ShellDeny},
		{"sensitive home gcloud credentials denied", verifier, "cat ~/.config/gcloud/application_default_credentials.json", vfs.ShellDeny},
		{"cluster apply runs on the crew's brokered identity", scoped, "kubectl apply -f k.yaml", vfs.ShellAllow},
		{"sensitive home ssh key denied", scoped, "cat ~/.ssh/id_rsa", vfs.ShellDeny},
		{"sensitive secrets dir listing denied", unbound, "ls secrets/", vfs.ShellDeny},
		{"sensitive pem file denied", verifier, "cat server.pem", vfs.ShellDeny},
		{"sensitive quoted sh -c read denied", unbound, `sh -c 'cat .env'`, vfs.ShellDeny},
		{"sensitive sudo read denied not asked", scoped, "sudo cat .env", vfs.ShellDeny},
		{"benign go test allowed", verifier, "ls *.go && go test ./...", vfs.ShellAllow},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan, err := f.PrepareShell(c.caller, "call-"+c.name, c.command)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Decision != c.decision {
				t.Fatalf("decision = %q (%s); want %q", plan.Decision, plan.Reason, c.decision)
			}
			if plan.Decision == vfs.ShellDeny {
				if plan.Cwd != "" || plan.Scratch != "" {
					t.Fatalf("denied plan carries a shell layout: %+v", plan)
				}
				return
			}
			if c.caller == verifier && plan.Decision == vfs.ShellAllow && plan.Cwd != workspace {
				t.Fatalf("verifier validation must run in the workspace: %+v", plan)
			}
			if !strings.Contains(plan.Reason, c.command) {
				t.Fatalf("reason %q does not identify the exact command", plan.Reason)
			}
		})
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
		plan, err := f.PrepareShell(c, "name-"+strconv.Itoa(i), command)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Decision != vfs.ShellAllow || plan.Cwd == canonical(t, root) {
			t.Fatalf("%q plan = %+v; want a captured projection", command, plan)
		}
	}
	// Naming a claimed path does not make an outside path a write target.
	read, err := f.PrepareShell(c, "read", "diff /tmp/expected.txt assets/x.png")
	if err != nil {
		t.Fatal(err)
	}
	if read.Decision != vfs.ShellAllow {
		t.Fatalf("reading an outside path beside a claimed one = %+v; want it allowed", read)
	}
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	plan, err := f.PrepareShell(c, "png", "rsvg-convert in.svg -o assets/x.png")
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
	first, err := f.PrepareShell(c, "first", "ls")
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
	second, err := f.PrepareShell(c, "second", "ls")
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
	unbound, err := f.PrepareShell(orchestrator(testSession), "unbound", "ls")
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

func TestShellSensitiveGlobsSymlinksAndGuard(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "link-to-env")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	scoped, _ := delegate(t, f, state, testSession, "dev", "unit", "main.go")
	for _, cmd := range []string{"cat .env*", "cat link-to-env"} {
		plan, err := f.PrepareShell(scoped, "sens-"+cmd, cmd)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Decision != vfs.ShellDeny {
			t.Fatalf("%q decision = %q (%s); want ShellDeny", cmd, plan.Decision, plan.Reason)
		}
		if err := vfs.GuardShellSensitive(root, cmd); !errors.Is(err, vfs.ErrScopeDenied) {
			t.Fatalf("GuardShellSensitive(%q) = %v; want ErrScopeDenied", cmd, err)
		}
	}
	if err := vfs.GuardShellSensitive(root, "cat main.go"); err != nil {
		t.Fatalf("GuardShellSensitive(benign) = %v; want nil", err)
	}
}

func TestShellOutboxIsolation(t *testing.T) {
	f, root, state := newStore(t)
	workspace := canonical(t, root)
	scoped, _ := delegate(t, f, state, testSession, "dev", "unit", "src/app.go")
	unbound := callerOf(testSession, "fix", "elsewhere")
	extSrc := filepath.Join(t.TempDir(), "render.png")
	if err := os.WriteFile(extSrc, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	for i, caller := range []vfs.Caller{unbound, scoped} {
		for j, cmd := range []string{
			"mkdir -p .takt-outbox && cp " + extSrc + " .takt-outbox/render.png",
			"printf data > .takt-outbox/asset.bin",
			"rm .takt-outbox/old.bin",
		} {
			plan, err := f.PrepareShell(caller, "outbox-"+strconv.Itoa(i)+"-"+strconv.Itoa(j), cmd)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Decision != vfs.ShellAllow || plan.Cwd != workspace || plan.Capture {
				t.Fatalf("%q plan = %+v; want allow in workspace %s with Capture=false", cmd, plan, workspace)
			}
			if _, err := f.CompleteShell(caller, "outbox-"+strconv.Itoa(i)+"-"+strconv.Itoa(j)); err != nil {
				t.Fatalf("CompleteShell(%q) = %v", cmd, err)
			}
		}
	}

	for _, bypass := range []string{
		"printf x > .takt-outbox/../data.txt",
		"printf x > .takt-outbox/ok && printf y > data.txt",
		"mv data.txt .takt-outbox/stolen.txt",
		"ln -s ../data.txt .takt-outbox/link",
		`sh -c 'printf x > .takt-outbox/ok && printf y > data.txt'`,
		"printf x > .takt-outbox/.env",
	} {
		plan, err := f.PrepareShell(unbound, "bypass-"+bypass, bypass)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Decision != vfs.ShellDeny {
			t.Fatalf("unbound bypass %q decision = %q (%s); want ShellDeny", bypass, plan.Decision, plan.Reason)
		}
	}
	if plan, err := f.PrepareShell(scoped, "scoped-outbox-env", "printf x > .takt-outbox/.env"); err != nil || plan.Decision != vfs.ShellDeny {
		t.Fatalf("scoped outbox .env = %+v (%v); want ShellDeny", plan, err)
	}
	// Descriptor duplication (`2>&1`) stays in the outbox command segment.
	for i, caller := range []vfs.Caller{unbound, scoped} {
		withoutDup, err := f.PrepareShell(caller, "dup-no-"+strconv.Itoa(i), "cp "+extSrc+" .takt-outbox/render.png")
		if err != nil {
			t.Fatal(err)
		}
		withDup, err := f.PrepareShell(caller, "dup-yes-"+strconv.Itoa(i), "cp "+extSrc+" .takt-outbox/render.png 2>&1")
		if err != nil {
			t.Fatal(err)
		}
		if withDup.Decision != withoutDup.Decision || withDup.Cwd != workspace || withDup.Capture != withoutDup.Capture {
			t.Fatalf("2>&1 changed outbox plan: without=%+v with=%+v", withoutDup, withDup)
		}
	}
}

func TestShellStagedInputToOutboxPersistsAfterCompletion(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "input.bin"), []byte("disk-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	scoped, key := delegate(t, f, state, testSession, "dev", "unit", "input.bin")
	if _, err := f.Apply(vfs.Operation{Key: key, CallID: "stage-in", Action: vfs.OpPatch, Path: "input.bin", Content: []byte("staged-bytes")}); err != nil {
		t.Fatal(err)
	}
	cmd := "mkdir -p .takt-outbox && cp input.bin .takt-outbox/render.bin"
	plan, err := f.PrepareShell(scoped, "gen-outbox", cmd)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Decision != vfs.ShellAllow || !plan.Capture || plan.Cwd == canonical(t, root) {
		t.Fatalf("plan = %+v; want projected capture plan", plan)
	}
	if err := os.MkdirAll(filepath.Join(plan.Cwd, ".takt-outbox"), 0o700); err != nil {
		t.Fatal(err)
	}
	proc := exec.Command("cp", "input.bin", ".takt-outbox/render.bin")
	proc.Dir = plan.Cwd
	if procOut, procErr := proc.CombinedOutput(); procErr != nil {
		t.Fatalf("command failed in projection: %v\n%s", procErr, procOut)
	}
	if err := os.WriteFile(plan.Confirm, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CompleteShell(scoped, "gen-outbox"); err != nil {
		t.Fatalf("CompleteShell = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, ".takt-outbox", "render.bin"))
	if err != nil || string(got) != "staged-bytes" {
		t.Fatalf("outbox artifact = %q (%v); want staged-bytes", got, err)
	}
	if _, statErr := os.Stat(plan.Cwd); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("projection directory %s survived CompleteShell: %v", plan.Cwd, statErr)
	}
}

func TestShellCaptureFailuresAndDeletions(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "a.txt", "b.txt")

	// Unclaimed output alongside a valid change is refused with no partial staging.
	p1, err := f.PrepareShell(c, "unclaimed-out", "cp a.txt summary.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p1, "0", func(proj string) {
		writeProjected(t, "a.txt", "changed-a")(proj)
		writeProjected(t, "summary.txt", "extra")(proj)
	})
	if _, err := f.CompleteShell(c, "unclaimed-out"); !errors.Is(err, vfs.ErrScopeDenied) || !strings.Contains(err.Error(), "summary.txt") {
		t.Fatalf("CompleteShell(unclaimed) = %v; want ErrScopeDenied naming summary.txt", err)
	}
	if got, ok := stagedContent(f, key, "a.txt"); ok {
		t.Fatalf("partial staged change leaked after unclaimed failure: %q", got)
	}

	// Non-regular entry (directory) in place of claimed file must NOT stage a deletion or partial delta.
	p2, err := f.PrepareShell(c, "dir-err", "rm b.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p2, "0", func(proj string) {
		writeProjected(t, "a.txt", "changed-a")(proj)
		_ = os.Remove(filepath.Join(proj, "b.txt"))
		if err := os.Mkdir(filepath.Join(proj, "b.txt"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := f.CompleteShell(c, "dir-err"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(dir in place of file) = %v; want ErrInvalidPath", err)
	}
	if got, ok := stagedContent(f, key, "a.txt"); ok {
		t.Fatalf("partial staged change leaked after read error: %q", got)
	}

	// Symlink inside projection/.takt-outbox/ must be rejected without writing to disk.
	p3, err := f.PrepareShell(c, "outbox-sym", "cp a.txt .takt-outbox/evil")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p3, "0", func(proj string) {
		if err := os.MkdirAll(filepath.Join(proj, ".takt-outbox"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "a.txt"), filepath.Join(proj, ".takt-outbox", "evil")); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := f.CompleteShell(c, "outbox-sym"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(outbox symlink) = %v; want ErrInvalidPath", err)
	}

	// Real deletion (os.ErrNotExist) stages nil deletion.
	p4, err := f.PrepareShell(c, "real-del", "rm b.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p4, "0", func(proj string) {
		if err := os.Remove(filepath.Join(proj, "b.txt")); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := f.CompleteShell(c, "real-del"); err != nil {
		t.Fatalf("CompleteShell(real delete) = %v", err)
	}
	delta := f.InspectDelta(key)
	gotDel, ok := delta.Files["b.txt"]
	if !ok || gotDel != nil || len(delta.Files) != 1 {
		t.Fatalf("delta after deletion = %+v; want explicit b.txt deletion", delta)
	}
}

func TestShellClassificationAndOutboxParsingMatrix(t *testing.T) {
	f, root, state := newStore(t)
	workspace := canonical(t, root)
	if err := os.MkdirAll(filepath.Join(root, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".takt-outbox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "secrets"), filepath.Join(root, ".takt-outbox", "escape")); err != nil {
		t.Fatal(err)
	}
	scoped, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	orch := orchestrator(testSession)
	unbound := callerOf(testSession, "fix", "elsewhere")
	extDir := t.TempDir()
	extSrc := filepath.Join(extDir, "render.png")
	if err := os.WriteFile(extSrc, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Comment #4: read-only git naming a claimed path runs in workspace root, not empty projection.
	gitPlan, err := f.PrepareShell(scoped, "git-ro-claimed", "git ls-files -- data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if gitPlan.Decision != vfs.ShellAllow || gitPlan.Cwd != workspace {
		t.Fatalf("read-only git on claimed path = %+v; want allow in workspace %s", gitPlan, workspace)
	}

	// Comment #6: orchestrator mutating git naming sensitive path is ShellDeny, not ShellAsk.
	gitSens, err := f.PrepareShell(orch, "git-sens", "git push origin main .env")
	if err != nil {
		t.Fatal(err)
	}
	if gitSens.Decision != vfs.ShellDeny {
		t.Fatalf("orchestrator git push .env = %+v; want ShellDeny", gitSens)
	}

	// Comment #8: cp with external source and claimed workspace destination uses projection, not ShellAsk;
	// cp with external destination still requires ShellAsk.
	cpIn, err := f.PrepareShell(scoped, "cp-ext-in", "cp "+extSrc+" data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if cpIn.Decision != vfs.ShellAllow || !cpIn.Capture || cpIn.Cwd == workspace {
		t.Fatalf("cp external -> claimed = %+v; want allow in projection", cpIn)
	}
	for _, outCmd := range []string{"cp data.txt /tmp/out.png", "cp -t /tmp data.txt", `sh -c 'cp data.txt /tmp/out.png'`, `eval 'echo x > /tmp/out.png'`, `echo "$(echo x > /tmp/out.png)"`, "cp data.txt ~/out.txt"} {
		p, err := f.PrepareShell(scoped, "ask-"+outCmd, outCmd)
		if err != nil {
			t.Fatal(err)
		}
		if p.Decision != vfs.ShellAsk {
			t.Fatalf("%q decision = %q (%s); want ShellAsk", outCmd, p.Decision, p.Reason)
		}
	}

	cases := []struct {
		name     string
		caller   vfs.Caller
		command  string
		decision string
	}{
		{"eval sensitive path denied", scoped, `eval 'cat .env'`, vfs.ShellDeny},
		{"double-quoted substitution sensitive path denied", scoped, `echo "$(cat .env)"`, vfs.ShellDeny},
		{"flag equals sensitive path denied", scoped, "docker run --env-file=.env alpine", vfs.ShellDeny},
		{"existing secrets directory without slash denied", unbound, "ls secrets", vfs.ShellDeny},
		{"HOME env var ssh path denied", scoped, "cat $HOME/.aws/credentials", vfs.ShellDeny},
		{"tilde gh config denied", scoped, "cat ~/.config/gh/hosts.yml", vfs.ShellDeny},
		{"bare tilde allowed", unbound, "echo ~", vfs.ShellAllow},
		{"nested eval depth overflow fails closed", unbound, strings.Repeat("eval ", 10) + "ls", vfs.ShellDeny},
		{"backtick mutation denied for unbound", unbound, "echo \"`touch data.txt`\"", vfs.ShellDeny},
		{"escaped dollar inside double quotes allowed", unbound, `echo "\$(printf x > data.txt)"`, vfs.ShellAllow},
		{"sed in-place denied for unbound", unbound, "sed -i 's/a/b/' data.txt", vfs.ShellDeny},
		{"find -execdir rm denied for unbound", unbound, "find . -execdir rm {} +", vfs.ShellDeny},
		{"outbox mkdir with -m allowed", unbound, "mkdir -m 0700 .takt-outbox", vfs.ShellAllow},
		{"outbox cp -t allowed", unbound, "cp -t .takt-outbox " + extSrc, vfs.ShellAllow},
		{"outbox cp --target-directory allowed", unbound, "cp --target-directory=.takt-outbox " + extSrc, vfs.ShellAllow},
		{"outbox mv inside outbox allowed", unbound, "mv .takt-outbox/a .takt-outbox/b", vfs.ShellAllow},
		{"outbox mv -t inside outbox allowed", unbound, "mv -t .takt-outbox .takt-outbox/a", vfs.ShellAllow},
		{"outbox touch allowed", unbound, "touch .takt-outbox/f", vfs.ShellAllow},
		{"outbox tee -a allowed", unbound, "echo ok | tee -a .takt-outbox/f", vfs.ShellAllow},
		{"outbox sed -i allowed", unbound, "sed -i 's/a/b/' .takt-outbox/f", vfs.ShellAllow},
		{"outbox sed -i -e allowed", unbound, "sed -i -e 's/a/b/' .takt-outbox/f", vfs.ShellAllow},
		{"outbox quoted redirect allowed", unbound, `printf x > ".takt-outbox/a b.bin"`, vfs.ShellAllow},
		{"outbox ampersand redirect allowed", unbound, "printf x &>.takt-outbox/a.bin", vfs.ShellAllow},
		{"outbox semicolon chain allowed", unbound, "printf ok; touch .takt-outbox/b.bin", vfs.ShellAllow},
		{"outbox or-list allowed", unbound, "ls || touch .takt-outbox/b.bin", vfs.ShellAllow},
		{"outbox background chain allowed", unbound, "touch .takt-outbox/a.bin & touch .takt-outbox/b.bin", vfs.ShellAllow},
		{"outbox incomplete redirect denied", unbound, "printf x >", vfs.ShellDeny},
		{"outbox unterminated quote redirect denied", unbound, `printf x > ".takt-outbox/a`, vfs.ShellDeny},
		{"outbox cp unknown flag denied", unbound, "cp -Z a .takt-outbox/b", vfs.ShellDeny},
		{"outbox cp missing destination denied", unbound, "cp a", vfs.ShellDeny},
		{"outbox chmod denied", unbound, "chmod 600 .takt-outbox/a", vfs.ShellDeny},
		{"outbox touch unknown flag denied", unbound, "touch -Z .takt-outbox/a", vfs.ShellDeny},
		{"outbox find -exec denied", unbound, "find .takt-outbox -exec rm {} +", vfs.ShellDeny},
		{"outbox substitution denied", unbound, `echo "$(touch .takt-outbox/a)"`, vfs.ShellDeny},
		{"outbox cp -t missing dir denied", unbound, "cp -t", vfs.ShellDeny},
		{"outbox mkdir -m missing mode denied", unbound, "mkdir -m", vfs.ShellDeny},
		{"outbox mv single arg denied", unbound, "mv .takt-outbox/a", vfs.ShellDeny},
		{"discarded /dev/null redirect with read allowed", scoped, "echo ok > /dev/null", vfs.ShellAllow},
		{"outbox uppercase dir denied", unbound, "printf x > .TAKT-OUTBOX/hero.png", vfs.ShellDeny},
		{"outbox symlink dir denied", unbound, "printf x > .takt-outbox/escape/app.go", vfs.ShellDeny},
		{"outbox nested subdir denied", unbound, "printf x > sub/.takt-outbox/hero.png", vfs.ShellDeny},
		{"outbox external path asks", unbound, "printf x > " + filepath.Join(extDir, ".takt-outbox", "hero.png"), vfs.ShellAsk},
		{"outbox dir itself as file redirect denied", unbound, "printf x > .takt-outbox", vfs.ShellDeny},
		{"outbox sensitive file denied", unbound, "printf x > .takt-outbox/.env", vfs.ShellDeny},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := f.PrepareShell(tc.caller, "matrix-"+tc.name, tc.command)
			if err != nil {
				t.Fatal(err)
			}
			if p.Decision != tc.decision {
				t.Fatalf("%q decision = %q (%s); want %q", tc.command, p.Decision, p.Reason, tc.decision)
			}
		})
	}
}

func TestShellAbsentAndEmptyClaimedFiles(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "disk_empty.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "new_empty.txt", "disk_empty.txt")

	// No-op keeps absent file unprojected and unstaged, and keeps existing empty file unstaged.
	p1, err := f.PrepareShell(c, "noop", "touch new_empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Lstat(filepath.Join(p1.Cwd, "new_empty.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("absent claimed file appeared in projection: %v", statErr)
	}
	if _, statErr := os.Lstat(filepath.Join(p1.Cwd, "disk_empty.txt")); statErr != nil {
		t.Fatalf("existing empty claimed file missing from projection: %v", statErr)
	}
	shellRun(t, p1, "0", nil)
	if _, err := f.CompleteShell(c, "noop"); err != nil {
		t.Fatalf("CompleteShell(noop) = %v", err)
	}
	if files := f.InspectDelta(key).Files; len(files) != 0 {
		t.Fatalf("noop delta = %+v; want empty", files)
	}

	// Touching the absent claimed file creates and stages an empty file.
	p2, err := f.PrepareShell(c, "touch-empty", "touch new_empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p2, "0", writeProjected(t, "new_empty.txt", ""))
	if _, err := f.CompleteShell(c, "touch-empty"); err != nil {
		t.Fatalf("CompleteShell(touch-empty) = %v", err)
	}
	delta := f.InspectDelta(key)
	gotNew, ok := delta.Files["new_empty.txt"]
	if !ok || gotNew == nil || *gotNew != "" {
		t.Fatalf("delta after touching absent file = %+v; want non-nil empty bytes", delta)
	}
	if res := readAs(t, f, c, "read-new", "new_empty.txt", ""); len(res.Content) != 0 {
		t.Fatalf("merged read new_empty.txt = %q; want empty", res.Content)
	}

	// Deleting the pre-existing empty file stages an explicit nil deletion.
	p3, err := f.PrepareShell(c, "rm-empty", "rm disk_empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p3, "0", func(proj string) {
		if err := os.Remove(filepath.Join(proj, "disk_empty.txt")); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := f.CompleteShell(c, "rm-empty"); err != nil {
		t.Fatalf("CompleteShell(rm-empty) = %v", err)
	}
	gotDel, ok := f.InspectDelta(key).Files["disk_empty.txt"]
	if !ok || gotDel != nil {
		t.Fatalf("delta after deleting empty file = %+v; want explicit nil deletion", f.InspectDelta(key))
	}
}

func TestShellOutboxBatchAtomicity(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("v0"), 0o600); err != nil {
		t.Fatal(err)
	}
	outboxDir := filepath.Join(root, ".takt-outbox")
	if err := os.MkdirAll(filepath.Join(outboxDir, "b.bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outboxDir, "a.bin"), []byte("old-a"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	// When a later destination is an existing directory, earlier staged temp files and newly created directories are cleaned up.
	pFail, err := f.PrepareShell(c, "batch-fail", "cp data.txt .takt-outbox/a.bin && cp data.txt .takt-outbox/b.bin")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pFail, "0", func(proj string) {
		writeProjected(t, "data.txt", "v1")(proj)
		if err := os.MkdirAll(filepath.Join(proj, ".takt-outbox", "a"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeProjected(t, ".takt-outbox/a.bin", "new-a")(proj)
		writeProjected(t, ".takt-outbox/a/x.bin", "new-ax")(proj)
		writeProjected(t, ".takt-outbox/b.bin", "new-b")(proj)
	})
	if _, err := f.CompleteShell(c, "batch-fail"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(batch with dir collision) = %v; want ErrInvalidPath", err)
	}
	if got, err := os.ReadFile(filepath.Join(outboxDir, "a.bin")); err != nil || string(got) != "old-a" {
		t.Fatalf("outbox a.bin = %q (%v); want untouched old-a", got, err)
	}
	if entries, err := os.ReadDir(outboxDir); err != nil || len(entries) != 2 {
		t.Fatalf("outbox leftover entries = %v (%v); want only a.bin and b.bin", entries, err)
	}
	if _, ok := stagedContent(f, key, "data.txt"); ok {
		t.Fatal("data.txt was staged despite failed outbox batch")
	}

	// Non-directory ancestor under .takt-outbox/ is rejected cleanly.
	pNotDir, err := f.PrepareShell(c, "batch-notdir", "cp data.txt .takt-outbox/a.bin/child.bin")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pNotDir, "0", func(proj string) {
		if err := os.MkdirAll(filepath.Join(proj, ".takt-outbox", "a.bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeProjected(t, ".takt-outbox/a.bin/child.bin", "bad")(proj)
	})
	if _, err := f.CompleteShell(c, "batch-notdir"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(file as outbox dir) = %v; want ErrInvalidPath", err)
	}

	// Case-folded sibling in .takt-outbox/ is rejected cleanly.
	pCase, err := f.PrepareShell(c, "batch-case", "cp data.txt .takt-outbox/A.BIN")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pCase, "0", func(proj string) {
		if err := os.MkdirAll(filepath.Join(proj, ".takt-outbox"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeProjected(t, ".takt-outbox/A.BIN", "alias")(proj)
	})
	if _, err := f.CompleteShell(c, "batch-case"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(case sibling) = %v; want ErrInvalidPath", err)
	}

	// Clean multi-file outbox publication alongside claimed file update succeeds atomically.
	if err := os.RemoveAll(filepath.Join(outboxDir, "b.bin")); err != nil {
		t.Fatal(err)
	}
	pOK, err := f.PrepareShell(c, "batch-ok", "cp data.txt .takt-outbox/a.bin && cp data.txt .takt-outbox/sub/c.bin")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pOK, "0", func(proj string) {
		writeProjected(t, "data.txt", "v2")(proj)
		if err := os.MkdirAll(filepath.Join(proj, ".takt-outbox", "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeProjected(t, ".takt-outbox/a.bin", "new-a")(proj)
		writeProjected(t, ".takt-outbox/sub/c.bin", "new-c")(proj)
	})
	if _, err := f.CompleteShell(c, "batch-ok"); err != nil {
		t.Fatalf("CompleteShell(batch ok) = %v", err)
	}
	if gotA, err := os.ReadFile(filepath.Join(outboxDir, "a.bin")); err != nil || string(gotA) != "new-a" {
		t.Fatalf("outbox a.bin = %q (%v); want new-a", gotA, err)
	}
	if gotC, err := os.ReadFile(filepath.Join(outboxDir, "sub", "c.bin")); err != nil || string(gotC) != "new-c" {
		t.Fatalf("outbox sub/c.bin = %q (%v); want new-c", gotC, err)
	}
	if gotData, ok := stagedContent(f, key, "data.txt"); !ok || gotData != "v2" {
		t.Fatalf("staged data.txt = %q (%v); want v2", gotData, ok)
	}
}

func TestPrepareShellDeniesAbsoluteWorkspaceMutations(t *testing.T) {
	f, root, state := newStore(t)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("orig"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "u", "a.go")

	for i, cmd := range []string{
		"echo leaked > " + filepath.Join(root, "a.go"),
		"cp \"$TMPDIR/src\" " + filepath.Join(root, "a.go"),
		"cd " + root + " && echo leaked > a.go",
		"dd if=a.go of=" + filepath.Join(root, "other.go"),
		"cat " + filepath.Join(root, "context.txt") + " > " + filepath.Join(root, "a.go"),
	} {
		plan, err := f.PrepareShell(c, "abs-mut-"+string(rune('0'+i)), cmd)
		if err != nil {
			t.Fatalf("PrepareShell(%q) error = %v", cmd, err)
		}
		if plan.Decision != vfs.ShellDeny || !strings.Contains(plan.Reason, "absolute workspace path") {
			t.Fatalf("PrepareShell(%q) = %+v; want ShellDeny naming absolute workspace path", cmd, plan)
		}
	}

	// Relative mutation in scope stays allowed and projected.
	relPlan, err := f.PrepareShell(c, "rel-mut", "echo staged > a.go")
	if err != nil || relPlan.Decision != vfs.ShellAllow || relPlan.Cwd == root {
		t.Fatalf("PrepareShell(relative) = %+v, %v; want ShellAllow in projection", relPlan, err)
	}

	// Read operands pointing at absolute workspace paths stay allowed even alongside relative writes.
	for i, cmd := range []string{
		"cat " + filepath.Join(root, "a.go"),
		"cat " + filepath.Join(root, "context.txt") + " > a.go",
		"dd if=" + filepath.Join(root, "context.txt") + " of=a.go",
	} {
		readPlan, err := f.PrepareShell(c, "abs-read-"+string(rune('0'+i)), cmd)
		if err != nil || readPlan.Decision != vfs.ShellAllow {
			t.Fatalf("PrepareShell(%q) = %+v, %v; want ShellAllow", cmd, readPlan, err)
		}
	}

	// dd writing to an absolute path outside the workspace asks for approval.
	ddOut, err := f.PrepareShell(c, "dd-outside", "dd if=a.go of=/tmp/other.go")
	if err != nil || ddOut.Decision != vfs.ShellAsk {
		t.Fatalf("PrepareShell(dd outside) = %+v, %v; want ShellAsk", ddOut, err)
	}

	// helm install runs in the workspace so local chart operands stay accessible,
	// whereas the filesystem install command continues to run in projection.
	helmPlan, err := f.PrepareShell(c, "helm-install", "helm install demo ./chart")
	if err != nil || helmPlan.Decision != vfs.ShellAllow || helmPlan.Cwd != root {
		t.Fatalf("PrepareShell(helm install) = %+v, %v; want ShellAllow in workspace %s", helmPlan, err, root)
	}
	fsInstallPlan, err := f.PrepareShell(c, "fs-install", "install -m 0755 src a.go")
	if err != nil || fsInstallPlan.Decision != vfs.ShellAllow || fsInstallPlan.Cwd == root {
		t.Fatalf("PrepareShell(install) = %+v, %v; want ShellAllow in projection", fsInstallPlan, err)
	}
}

func TestPrepareShellEdgeCases(t *testing.T) {
	f, root, state := newStore(t)
	root = canonical(t, root)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("orig"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "u", "a.go")

	cases := []struct {
		name      string
		cmd       string
		want      string
		projected bool
	}{
		{"env split projected", "env -S 'rm other.go'", vfs.ShellAllow, true},
		{"env long split projected", "env --split-string='rm other.go'", vfs.ShellAllow, true},
		{"env combined split projected", "env -iS 'rm other.go'", vfs.ShellAllow, true},
		{"env split non-mutating", "env -S 'echo hello'", vfs.ShellAllow, false},
		{"env split helm non-mutating", "env -S 'helm install demo ./chart'", vfs.ShellAllow, false},
		{"env split outside", "env -S 'rm /tmp/x'", vfs.ShellAsk, false},
		{"env split abs workspace", "env -S 'rm " + filepath.Join(root, "a.go") + "'", vfs.ShellDeny, false},
		{"kubectl cp local projected", "kubectl cp pod:/tmp/result.txt other.go", vfs.ShellAllow, true},
		{"kubectl cp local abs workspace", "kubectl cp pod:/tmp/result.txt " + filepath.Join(root, "other.go"), vfs.ShellDeny, false},
		{"kubectl cp local outside", "kubectl cp pod:/tmp/result.txt /tmp/out.txt", vfs.ShellAsk, false},
		{"kubectl cp upload non-mutating", "kubectl cp local.txt pod:/tmp/remote.txt", vfs.ShellAllow, false},
		{"find exec outside semicolon", `find . -maxdepth 0 -exec cp a.go /other-project/result.go \;`, vfs.ShellAsk, false},
		{"find exec abs workspace", `find . -maxdepth 0 -exec cp a.go ` + filepath.Join(root, "other.go") + ` \;`, vfs.ShellDeny, false},
		{"find exec relative projected", `find . -maxdepth 0 -exec cp a.go b.go \;`, vfs.ShellAllow, true},
		{"find exec plus terminator", `find . -exec cp -t /other-project {} +`, vfs.ShellAsk, false},
		{"install -d abs workspace operand", "install -d " + filepath.Join(root, "new-dir") + " projected-dir", vfs.ShellDeny, false},
		{"install -d outside operand", "install -d /tmp/new-dir projected-dir", vfs.ShellAsk, false},
		{"install -d abs workspace with outbox", "install -d " + filepath.Join(root, "new-dir") + " .takt-outbox/dir", vfs.ShellDeny, false},
		{"cp -av read abs workspace projected", "cp -av " + filepath.Join(root, "context.txt") + " a.go", vfs.ShellAllow, true},
		{"cp -av write abs workspace denied", "cp -av " + filepath.Join(root, "context.txt") + " " + filepath.Join(root, "a.go"), vfs.ShellDeny, false},
		{"ln outside source", "ln /etc/hosts a.go", vfs.ShellAsk, false},
		{"ln -s outside source", "ln -s /etc/hosts a.go", vfs.ShellAsk, false},
		{"ln abs workspace source", "ln " + filepath.Join(root, "other.go") + " a.go", vfs.ShellDeny, false},
		{"ln relative projected", "ln a.go b.go", vfs.ShellAllow, true},
	}

	for i, tc := range cases {
		plan, err := f.PrepareShell(c, "edge-"+strconv.Itoa(i), tc.cmd)
		if err != nil {
			t.Fatalf("%s (%q) error = %v", tc.name, tc.cmd, err)
		}
		if plan.Decision != tc.want {
			t.Fatalf("%s (%q) decision = %q (%s); want %q", tc.name, tc.cmd, plan.Decision, plan.Reason, tc.want)
		}
		if tc.want == vfs.ShellAllow {
			inProj := plan.Cwd != root
			if inProj != tc.projected {
				t.Fatalf("%s (%q) cwd = %q (root=%q), want projected=%v", tc.name, tc.cmd, plan.Cwd, root, tc.projected)
			}
		}
	}
}
