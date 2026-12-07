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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/vfs"
)

// shellRun stands in for a finished confined command when tests inspect
// capture/journal contracts directly.
func shellRun(t *testing.T, plan vfs.ShellPlan, status string, mutate func(stageDir string)) {
	t.Helper()
	if mutate != nil {
		mutate(plan.Cwd)
	}
	if err := os.WriteFile(plan.Confirm, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
}

func execPlan(t *testing.T, plan vfs.ShellPlan) (status int, stdout, stderr string, err error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	status, err = vfs.ExecShell(context.Background(), plan.SpecPath, nil, &outBuf, &errBuf)
	return status, outBuf.String(), errBuf.String(), err
}

func writeProjected(t *testing.T, rel, content string) func(string) {
	return func(stageDir string) {
		target := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %q: %v", path, err)
	}
	return resolved
}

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

	plan, err := f.PrepareShell(c, "shell-1", "printf 'changed\\n' > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Decision != vfs.ShellAllow || !plan.Capture || plan.Mode != vfs.SandboxModeStaged || plan.SpecPath == "" {
		t.Fatalf("plan = %+v; want an allowed staged plan with spec_path", plan)
	}
	if strings.HasPrefix(plan.Cwd, canonical(t, root)) {
		t.Fatalf("cwd = %s; want staged view outside the physical workspace", plan.Cwd)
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
		t.Fatalf("workspace = %q (%v); want untouched base before consolidation", content, err)
	}
	if got := readAs(t, f, c, "read", "data.txt", ""); string(got.Content) != "changed\n" {
		t.Fatalf("merged view = %q; want staged shell delta", got.Content)
	}
	var shell vfs.JournalEntry
	for _, e := range f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		if e.Operation == vfs.OpShell {
			shell = e
		}
	}
	if shell.CallID != "shell-1" || shell.AfterHash != result.DeltaHash || shell.BeforeHash == shell.AfterHash ||
		shell.Agent != "dev" || !strings.Contains(shell.Outcome, "status 0 from revision 0") {
		t.Fatalf("journal entry = %+v; want one shell transaction with hashes and outcome", shell)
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
		t.Fatalf("delta = %+v, claim = %+v; want failed command delta retained and unverified", f.InspectDelta(key), claim)
	}
	if entry := lastEntry(t, f); !strings.Contains(entry.Outcome, "status 1") {
		t.Fatalf("journal outcome = %q; want failing status recorded", entry.Outcome)
	}
}

func TestShellImportRefusesUnconfirmedDescendants(t *testing.T) {
	f, _, state := newStore(t)
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	plan, err := f.PrepareShell(c, "shell-escape", "printf x > data.txt")
	if err != nil {
		t.Fatal(err)
	}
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
		t.Fatal("CompleteShell replay = nil; want consumed call rejected")
	}
}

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
		t.Fatalf("CompleteShell after concurrent write = %v; want ErrStaleRevision", err)
	}
	if got, ok := stagedContent(f, key, "other.txt"); !ok || got != "kept" {
		t.Fatalf("concurrent write = %q, %v; want it kept", got, ok)
	}
	if _, ok := stagedContent(f, key, "data.txt"); ok {
		t.Fatal("refused import staged its delta")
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

func TestShellScratchAndViewLastUntilWorkEnds(t *testing.T) {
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
	if second.Scratch != first.Scratch || second.Cwd != first.Cwd {
		t.Fatalf("author layout changed: (%s, %s) -> (%s, %s)", first.Scratch, first.Cwd, second.Scratch, second.Cwd)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("work kept in scratch is gone after a command: %v", err)
	}
	if err := f.DiscardAs(orchestrator(testSession), key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.Scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch after discard: %v; want removed", err)
	}
	if _, err := os.Stat(first.Cwd); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged view after discard: %v; want removed", err)
	}

	unbound, err := f.PrepareShell(orchestrator(testSession), "unbound", "ls")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, unbound, "0", nil)
	if _, err := f.CompleteShell(orchestrator(testSession), "unbound"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unbound.Scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unbound scratch after call: %v; want removed", err)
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
	plan, err := f.PrepareShell(scoped, "gen-outbox", "mkdir -p .takt-outbox && cp input.bin .takt-outbox/render.bin")
	if err != nil {
		t.Fatal(err)
	}
	if status, out, serr, execErr := execPlan(t, plan); execErr != nil || status != 0 {
		t.Fatalf("execPlan = %d, %v (stdout=%q stderr=%q)", status, execErr, out, serr)
	}
	if _, err := f.CompleteShell(scoped, "gen-outbox"); err != nil {
		t.Fatalf("CompleteShell = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, ".takt-outbox", "render.bin"))
	if err != nil || string(got) != "staged-bytes" {
		t.Fatalf("outbox artifact = %q (%v); want staged-bytes", got, err)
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
	shellRun(t, p1, "0", func(stage string) {
		writeProjected(t, "a.txt", "changed-a")(stage)
		writeProjected(t, "summary.txt", "extra")(stage)
	})
	_, err = f.CompleteShell(c, "unclaimed-out")
	if !errors.Is(err, vfs.ErrScopeDenied) || !strings.Contains(err.Error(), "summary.txt") || !strings.Contains(err.Error(), "deliver_result") {
		t.Fatalf("CompleteShell(unclaimed) = %v; want ErrScopeDenied naming summary.txt and autonomous continuation", err)
	}
	if strings.Contains(err.Error(), "claim_assign") || strings.Contains(strings.ToLower(err.Error()), "orchestrator") {
		t.Fatalf("CompleteShell refusal directed specialist to non-autonomous action: %v", err)
	}
	if got, ok := stagedContent(f, key, "a.txt"); ok {
		t.Fatalf("partial staged change leaked after unclaimed failure: %q", got)
	}
	if _, statErr := os.Lstat(filepath.Join(p1.Cwd, "summary.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("out-of-scope file survived in stageDir: %v", statErr)
	}

	// Non-regular entry (directory) in place of claimed file must NOT stage a deletion or partial delta.
	p2, err := f.PrepareShell(c, "dir-err", "rm b.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p2, "0", func(stage string) {
		writeProjected(t, "a.txt", "changed-a")(stage)
		_ = os.Remove(filepath.Join(stage, "b.txt"))
		if err := os.Mkdir(filepath.Join(stage, "b.txt"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := f.CompleteShell(c, "dir-err"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(dir in place of file) = %v; want ErrInvalidPath", err)
	}
	if got, ok := stagedContent(f, key, "a.txt"); ok {
		t.Fatalf("partial staged change leaked after read error: %q", got)
	}

	// Symlink inside .takt-outbox/ must be rejected without writing to disk.
	p3, err := f.PrepareShell(c, "outbox-sym", "cp a.txt .takt-outbox/evil")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p3, "0", func(stage string) {
		if err := os.MkdirAll(filepath.Join(stage, ".takt-outbox"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "a.txt"), filepath.Join(stage, ".takt-outbox", "evil")); err != nil {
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
	shellRun(t, p4, "0", func(stage string) {
		if err := os.Remove(filepath.Join(stage, "b.txt")); err != nil {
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

func TestShellAbsentAndEmptyClaimedFiles(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "disk_empty.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "new_empty.txt", "disk_empty.txt")

	p1, err := f.PrepareShell(c, "noop", "ls")
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Lstat(filepath.Join(p1.Cwd, "new_empty.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("absent claimed file appeared in stage view: %v", statErr)
	}
	if _, statErr := os.Lstat(filepath.Join(p1.Cwd, "disk_empty.txt")); statErr != nil {
		t.Fatalf("existing empty claimed file missing from stage view: %v", statErr)
	}
	shellRun(t, p1, "0", nil)
	if _, err := f.CompleteShell(c, "noop"); err != nil {
		t.Fatalf("CompleteShell(noop) = %v", err)
	}
	if files := f.InspectDelta(key).Files; len(files) != 0 {
		t.Fatalf("noop delta = %+v; want empty", files)
	}

	p2, err := f.PrepareShell(c, "touch-empty", "touch new_empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p2, "0", writeProjected(t, "new_empty.txt", ""))
	if _, err := f.CompleteShell(c, "touch-empty"); err != nil {
		t.Fatalf("CompleteShell(touch-empty) = %v", err)
	}
	gotNew, ok := f.InspectDelta(key).Files["new_empty.txt"]
	if !ok || gotNew == nil || *gotNew != "" {
		t.Fatalf("delta after touching absent file = %+v; want non-nil empty bytes", f.InspectDelta(key))
	}
	if res := readAs(t, f, c, "read-new", "new_empty.txt", ""); len(res.Content) != 0 {
		t.Fatalf("merged read new_empty.txt = %q; want empty", res.Content)
	}

	p3, err := f.PrepareShell(c, "rm-empty", "rm disk_empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p3, "0", func(stage string) {
		if err := os.Remove(filepath.Join(stage, "disk_empty.txt")); err != nil {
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

	pFail, err := f.PrepareShell(c, "batch-fail", "cp data.txt .takt-outbox/a.bin && cp data.txt .takt-outbox/b.bin")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pFail, "0", func(stage string) {
		writeProjected(t, "data.txt", "v1")(stage)
		if err := os.MkdirAll(filepath.Join(stage, ".takt-outbox", "a"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeProjected(t, ".takt-outbox/a.bin", "new-a")(stage)
		writeProjected(t, ".takt-outbox/a/x.bin", "new-ax")(stage)
		writeProjected(t, ".takt-outbox/b.bin", "new-b")(stage)
	})
	if _, err := f.CompleteShell(c, "batch-fail"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(batch with dir collision) = %v; want ErrInvalidPath", err)
	}
	if got, err := os.ReadFile(filepath.Join(outboxDir, "a.bin")); err != nil || string(got) != "old-a" {
		t.Fatalf("outbox a.bin = %q (%v); want untouched old-a", got, err)
	}
	if _, ok := stagedContent(f, key, "data.txt"); ok {
		t.Fatal("data.txt was staged despite failed outbox batch")
	}

	pOK, err := f.PrepareShell(c, "batch-ok", "cp data.txt .takt-outbox/a.bin && cp data.txt .takt-outbox/sub/c.bin")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pOK, "0", func(stage string) {
		writeProjected(t, "data.txt", "v2")(stage)
		writeProjected(t, ".takt-outbox/a.bin", "new-a")(stage)
		writeProjected(t, ".takt-outbox/sub/c.bin", "new-c")(stage)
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

func initGitWorkspace(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"data.txt":      "base-data\n",
		"other.go":      "package main\n",
		".gitignore":    "dist/\n*.pyc\n",
		".env":          "SECRET_TOKEN=topsecret\n",
		"secrets/token": "api-secret-xyz\n",
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "link-to-env")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@takt.local"},
		{"config", "user.name", "Takt Test"},
		{"add", "data.txt", "other.go", ".gitignore"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestShellKernelConfinementStagedView(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	canonRoot := canonical(t, root)
	scoped, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	// 1. Arbitrary command forms (cp -v, env -S, redirections) capture cleanly into VFS.
	for i, cmd := range []string{
		`printf 'via-cp\n' > "$TMPDIR/src.txt" && cp -v "$TMPDIR/src.txt" data.txt`,
		`printf via-envS | env -S 'tee data.txt'`,
	} {
		callID := fmt.Sprintf("cap-%d", i)
		plan, err := f.PrepareShell(scoped, callID, cmd)
		if err != nil {
			t.Fatal(err)
		}
		status, out, serr, execErr := execPlan(t, plan)
		if execErr != nil || status != 0 {
			t.Fatalf("%s failed (%d, %v): stdout=%q stderr=%q", callID, status, execErr, out, serr)
		}
		if _, err := f.CompleteShell(scoped, callID); err != nil {
			t.Fatalf("CompleteShell(%s) = %v", callID, err)
		}
	}
	if got, ok := stagedContent(f, key, "data.txt"); !ok || got != "via-envS" {
		t.Fatalf("staged data.txt = %q (%v); want via-envS", got, ok)
	}
	if disk, _ := os.ReadFile(filepath.Join(root, "data.txt")); string(disk) != "base-data\n" {
		t.Fatalf("physical workspace mutated: %q", disk)
	}

	// 2. Direct physical workspace mutations, .git mutations, and outside writes are blocked in kernel.
	outsideTarget := filepath.Join(t.TempDir(), "escaped.txt")
	for i, cmd := range []string{
		"echo leak > " + filepath.Join(canonRoot, "data.txt"),
		"cp -v data.txt " + filepath.Join(canonRoot, "other.go"),
		"git commit --allow-empty -m forbidden",
		"printf corrupt > .git/HEAD",
		"echo leak > " + outsideTarget,
	} {
		callID := fmt.Sprintf("deny-kernel-%d", i)
		plan, err := f.PrepareShell(scoped, callID, cmd)
		if err != nil {
			t.Fatal(err)
		}
		status, _, serr, execErr := execPlan(t, plan)
		if execErr != nil {
			t.Fatalf("%s unexpected exec error: %v", callID, execErr)
		}
		if status == 0 {
			t.Fatalf("%s (%q) succeeded unexpectedly; stderr=%q", callID, cmd, serr)
		}
		if !strings.Contains(serr, "Takt:") || !strings.Contains(serr, "deliver_result") {
			t.Fatalf("%s stderr = %q; want autonomous staged guidance", callID, serr)
		}
		if strings.Contains(serr, "claim_assign") || strings.Contains(strings.ToLower(serr), "orchestrator") {
			t.Fatalf("%s stderr leaked non-autonomous hint: %q", callID, serr)
		}
		if _, err := f.CompleteShell(scoped, callID); err != nil {
			t.Fatalf("CompleteShell(%s) = %v", callID, err)
		}
	}
	if _, err := os.Stat(outsideTarget); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside write escaped confinement: %v", err)
	}
	if disk, _ := os.ReadFile(filepath.Join(root, "other.go")); string(disk) != "package main\n" {
		t.Fatalf("physical other.go mutated: %q", disk)
	}

	// 3. Read-only Git works over RO .git without lock warnings.
	roGit, err := f.PrepareShell(scoped, "git-ro", "git status && git diff --stat")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, roGit); execErr != nil || status != 0 {
		t.Fatalf("git status/diff failed (%d, %v): stderr=%q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(scoped, "git-ro"); err != nil {
		t.Fatal(err)
	}

	// 4. Sensitive paths (.env, symlink to .env, secrets/token) cannot be read.
	for i, cmd := range []string{"cat .env", "cat link-to-env", "cat secrets/token", "cat " + filepath.Join(canonRoot, ".env")} {
		callID := fmt.Sprintf("secret-%d", i)
		plan, err := f.PrepareShell(scoped, callID, cmd)
		if err != nil {
			t.Fatal(err)
		}
		status, out, _, execErr := execPlan(t, plan)
		if execErr != nil || status == 0 {
			t.Fatalf("sensitive read %q succeeded (%d, %v): out=%q", cmd, status, execErr, out)
		}
		if strings.Contains(out, "topsecret") || strings.Contains(out, "api-secret-xyz") {
			t.Fatalf("sensitive bytes leaked in stdout for %q: %q", cmd, out)
		}
		if _, err := f.CompleteShell(scoped, callID); err != nil {
			t.Fatal(err)
		}
	}

	// 5. Ignored build/compiler outputs succeed without polluting VFS delta.
	buildPlan, err := f.PrepareShell(scoped, "build-tmp", "mkdir -p __pycache__ dist && printf x > __pycache__/mod.pyc && printf y > dist/out.js && printf build-ok > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, buildPlan); execErr != nil || status != 0 {
		t.Fatalf("build-tmp failed (%d, %v): stderr=%q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(scoped, "build-tmp"); err != nil {
		t.Fatalf("CompleteShell(build-tmp) = %v", err)
	}
	if files := f.InspectDelta(key).Files; len(files) != 1 || *files["data.txt"] != "build-ok" {
		t.Fatalf("delta after build = %+v; want only data.txt", files)
	}

	// 6. Tracked out-of-scope file edits are reverted in stageDir and reported with guidance.
	oosPlan, err := f.PrepareShell(scoped, "oos-edit", "printf dirty > other.go && printf tainted > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, oosPlan); execErr != nil || status != 0 {
		t.Fatalf("oos-edit exec failed (%d, %v): stderr=%q", status, execErr, serr)
	}
	_, err = f.CompleteShell(scoped, "oos-edit")
	if !errors.Is(err, vfs.ErrScopeDenied) || !strings.Contains(err.Error(), "other.go") || !strings.Contains(err.Error(), "deliver_result") {
		t.Fatalf("CompleteShell(oos) = %v; want ErrScopeDenied naming other.go and autonomous guidance", err)
	}
	if got, _ := os.ReadFile(filepath.Join(oosPlan.Cwd, "other.go")); string(got) != "package main\n" {
		t.Fatalf("stageDir/other.go = %q; want restored baseline", got)
	}
	if got := stagedContentPtr(f, key, "data.txt"); got != "build-ok" {
		t.Fatalf("tainted data.txt overwritten partial change: %q", got)
	}
}

func stagedContentPtr(f *vfs.FS, key vfs.AgentID, rel string) string {
	b, ok := stagedContent(f, key, rel)
	if !ok {
		return ""
	}
	return b
}

func TestShellKernelConfinementReadOnlyRole(t *testing.T) {
	t.Setenv("OPENCODE_PASSWORD", "pw-secret-value")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-secret-value")
	t.Setenv("KUBECONFIG", "/tmp/secret-kubeconfig")

	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	_, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)

	// Reads, git status, and $TMPDIR writes succeed; host secrets are scrubbed.
	roOK, err := f.PrepareShell(verifier, "ro-ok", `cat data.txt && git status --short && printf tmp > "$TMPDIR/check.txt" && env`)
	if err != nil {
		t.Fatal(err)
	}
	if roOK.Mode != vfs.SandboxModeReadOnly || roOK.Capture {
		t.Fatalf("plan = %+v; want readonly ModeReadOnly without capture", roOK)
	}
	status, out, serr, execErr := execPlan(t, roOK)
	if execErr != nil || status != 0 {
		t.Fatalf("readonly inspect failed (%d, %v): stderr=%q", status, execErr, serr)
	}
	if !strings.Contains(out, "base-data") || !strings.Contains(out, "GIT_OPTIONAL_LOCKS=0") {
		t.Fatalf("unexpected readonly stdout: %q", out)
	}
	for _, secret := range []string{"pw-secret-value", "sk-ant-secret-value", "/tmp/secret-kubeconfig"} {
		if strings.Contains(out, secret) {
			t.Fatalf("credential leaked into confined env: %s", secret)
		}
	}
	if _, err := f.CompleteShell(verifier, "ro-ok"); err != nil {
		t.Fatal(err)
	}

	// Workspace writes and sensitive reads fail in kernel with readonly guidance.
	for i, cmd := range []string{
		"printf evil > data.txt",
		"sh -c 'echo x > .git/HEAD'",
		"cat .env",
		"cat link-to-env",
	} {
		callID := fmt.Sprintf("ro-deny-%d", i)
		plan, err := f.PrepareShell(verifier, callID, cmd)
		if err != nil {
			t.Fatal(err)
		}
		status, out, serr, execErr := execPlan(t, plan)
		if execErr != nil || status == 0 {
			t.Fatalf("readonly blocked command %q succeeded (%d, %v): out=%q", cmd, status, execErr, out)
		}
		if strings.Contains(out, "topsecret") {
			t.Fatalf("secret leaked on readonly read: %q", out)
		}
		if !strings.Contains(serr, "Takt:") || !strings.Contains(serr, "$TMPDIR") {
			t.Fatalf("stderr = %q; want readonly autonomous guidance", serr)
		}
		if _, err := f.CompleteShell(verifier, callID); err != nil {
			t.Fatal(err)
		}
	}
	if disk, _ := os.ReadFile(filepath.Join(root, "data.txt")); string(disk) != "base-data\n" {
		t.Fatalf("readonly mutated workspace: %q", disk)
	}
}

func TestShellProcessGroupSupervision(t *testing.T) {
	f, _, state := newStore(t)
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	plan, err := f.PrepareShell(c, "pg-reap", `(trap '' TERM; sleep 1; printf escaped > "$TMPDIR/escaped") &`)
	if err != nil {
		t.Fatal(err)
	}
	status, _, serr, execErr := execPlan(t, plan)
	if execErr != nil || status != 0 {
		t.Fatalf("exec failed (%d, %v): stderr=%q", status, execErr, serr)
	}
	if _, err := os.ReadFile(plan.Confirm); err != nil {
		t.Fatalf("missing confirm status: %v", err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(plan.Scratch, "escaped")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("escaping descendant was not reaped before confirmation")
	}
	if _, err := f.CompleteShell(c, "pg-reap"); err != nil {
		t.Fatalf("CompleteShell = %v", err)
	}
}

func TestCheckSandbox(t *testing.T) {
	_, root, _ := newStore(t)
	health := vfs.CheckSandbox(root)
	if !health.OK || health.Backend == "" {
		t.Fatalf("CheckSandbox = %+v; want OK with active backend", health)
	}
}

func TestShellRegressions(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	if err := os.Symlink(filepath.Join(root, "does-not-exist"), filepath.Join(root, "dangling-link")); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(root, "run.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt", "run.sh")
	write(t, f, c, "write-script", "run.sh", "#!/bin/sh\necho ok\n")

	// Mentioning "codegraph" in a command argument must not drop staged shell writes,
	// dangling symlinks must not break Landlock, and executable bit must persist.
	plan, err := f.PrepareShell(c, "arg-codegraph", `printf 'update codegraph docs\n' > data.txt && ./run.sh`)
	if err != nil {
		t.Fatal(err)
	}
	status, out, serr, execErr := execPlan(t, plan)
	if execErr != nil || status != 0 || strings.TrimSpace(out) != "ok" {
		t.Fatalf("exec failed (%d, %v): stdout=%q stderr=%q", status, execErr, out, serr)
	}
	if _, err := f.CompleteShell(c, "arg-codegraph"); err != nil {
		t.Fatalf("CompleteShell = %v", err)
	}
	if got, ok := stagedContent(f, key, "data.txt"); !ok || got != "update codegraph docs\n" {
		t.Fatalf("staged data.txt = %q (%v); want captured write", got, ok)
	}
}
