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
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
	"github.com/rou-cru/takt-ai/takt/vfs"
	"golang.org/x/sys/unix"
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

// markShellInvoked stands in for ExecShell's pre-spec invocation marker when a
// test simulates a launched command that exited without confirming descendants.
func markShellInvoked(t *testing.T, plan vfs.ShellPlan) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(filepath.Dir(plan.SpecPath), "invoked"), nil, 0o600); err != nil {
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
	if !plan.Capture || plan.Mode != vfs.SandboxModeStaged || plan.SpecPath == "" {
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
	markShellInvoked(t, plan)
	writeProjected(t, "data.txt", "x")(plan.Cwd)
	if _, err := f.CompleteShell(c, "shell-escape"); !errors.Is(err, vfs.ErrShellDescendants) {
		t.Fatalf("CompleteShell = %v; want ErrShellDescendants", err)
	}
	if len(f.InspectDelta(key).Files) != 0 {
		t.Fatal("imported while descendants were unconfirmed")
	}

	// A call whose supervisor was never invoked (neither invoked nor confirm
	// exists) retires cleanly without ErrShellDescendants or delta import.
	unlaunched, err := f.PrepareShell(c, "shell-never-invoked", "printf y > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	callDir := filepath.Dir(unlaunched.SpecPath)
	if _, err := f.CompleteShell(c, "shell-never-invoked"); err != nil {
		t.Fatalf("CompleteShell(never invoked) = %v; want clean retirement", err)
	}
	if _, statErr := os.Stat(callDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("unlaunched call dir %s still exists: %v", callDir, statErr)
	}
	if len(f.InspectDelta(key).Files) != 0 {
		t.Fatal("unlaunched call imported delta")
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
	if second.Scratch != first.Scratch || second.Cwd == first.Cwd {
		t.Fatalf("author layout = (%s, %s) -> (%s, %s); want shared scratch and private per-call view", first.Scratch, first.Cwd, second.Scratch, second.Cwd)
	}
	if _, err := os.Stat(first.Cwd); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed call view still exists: %v", err)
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
	if _, err := os.Stat(second.Cwd); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged view after discard: %v; want removed", err)
	}

	unbound1, err := f.PrepareShell(orchestrator(testSession), "unbound-1", "ls")
	if err != nil {
		t.Fatal(err)
	}
	sessionKept := filepath.Join(unbound1.Scratch, "session.tmp")
	if err := os.WriteFile(sessionKept, []byte("persisted"), 0o600); err != nil {
		t.Fatal(err)
	}
	unboundCallDir := filepath.Dir(unbound1.SpecPath)
	shellRun(t, unbound1, "0", nil)
	if _, err := f.CompleteShell(orchestrator(testSession), "unbound-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unboundCallDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unbound call dir after CompleteShell: %v; want removed", err)
	}
	if _, err := os.Stat(sessionKept); err != nil {
		t.Fatalf("unbound session scratch gone after CompleteShell: %v", err)
	}
	unbound2, err := f.PrepareShell(orchestrator(testSession), "unbound-2", "ls")
	if err != nil {
		t.Fatal(err)
	}
	if unbound2.Scratch != unbound1.Scratch {
		t.Fatalf("same-session unbound scratch = %s -> %s; want shared session scratch", unbound1.Scratch, unbound2.Scratch)
	}
	otherSession := vfs.Caller{SessionID: "other-root", HostSession: "other-host", Agent: vfs.OrchestratorInstance}
	otherUnbound, err := f.PrepareShell(otherSession, "unbound-other", "ls")
	if err != nil {
		t.Fatal(err)
	}
	if otherUnbound.Scratch == unbound1.Scratch {
		t.Fatalf("distinct host sessions shared unbound scratch %s", otherUnbound.Scratch)
	}
	if err := f.DropSessionScratch(""); err != nil {
		t.Fatal(err)
	}
	if err := f.DropSessionScratch(testSession); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unbound1.Scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unbound scratch after DropSessionScratch: %v; want removed", err)
	}
	if _, err := os.Stat(otherUnbound.Scratch); err != nil {
		t.Fatalf("sibling session scratch removed by DropSessionScratch(%s): %v", testSession, err)
	}
	if err := f.DropSessionScratch(otherSession.HostSession); err != nil {
		t.Fatal(err)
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

	// Unclaimed output alongside a valid change is reverted; the valid change is staged.
	p1, err := f.PrepareShell(c, "unclaimed-out", "cp a.txt summary.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p1, "0", func(stage string) {
		writeProjected(t, "a.txt", "changed-a")(stage)
		writeProjected(t, "summary.txt", "extra")(stage)
	})
	res, err := f.CompleteShell(c, "unclaimed-out")
	if err != nil || !slices.Equal(res.Reverted, []string{"summary.txt"}) {
		t.Fatalf("CompleteShell(unclaimed) = %+v, %v; want summary.txt reverted", res, err)
	}
	if got, ok := stagedContent(f, key, "a.txt"); !ok || got != "changed-a" {
		t.Fatalf("claimed change beside reverted output = %q (%v); want changed-a", got, ok)
	}
	if _, statErr := os.Lstat(filepath.Join(root, "summary.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("out-of-scope file reached the workspace: %v", statErr)
	}

	// Non-regular entry (directory) in place of claimed file must NOT stage a deletion or partial delta.
	p2, err := f.PrepareShell(c, "dir-err", "rm b.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p2, "0", func(stage string) {
		writeProjected(t, "a.txt", "changed-again")(stage)
		_ = os.Remove(filepath.Join(stage, "b.txt"))
		if err := os.Mkdir(filepath.Join(stage, "b.txt"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := f.CompleteShell(c, "dir-err"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(dir in place of file) = %v; want ErrInvalidPath", err)
	}
	if got, _ := stagedContent(f, key, "a.txt"); got != "changed-a" {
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
	if !ok || gotDel != nil || len(delta.Files) != 2 {
		t.Fatalf("delta after deletion = %+v; want a.txt and explicit b.txt deletion", delta)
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
		"data.txt":           "base-data\n",
		"other.go":           "package main\n",
		".gitignore":         "dist/\n*.pyc\n",
		".env":               syntheticGitHubToken(),
		"secrets/deploy.key": syntheticPrivateKey(),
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
		// PR-HAR-7: an absolute workspace path continues at its relative path in the view.
		if strings.Contains(cmd, canonRoot) {
			if !strings.Contains(serr, "Takt:") || !strings.Contains(serr, "./x for "+canonRoot+"/x") {
				t.Fatalf("%s stderr = %q; want the relative path in the view", callID, serr)
			}
		} else if !strings.Contains(serr, "Takt:") || !strings.Contains(serr, "isolated staged workspace view") || !strings.Contains(serr, ".takt-outbox/") || !strings.Contains(serr, "$TMPDIR") || !strings.Contains(serr, "deliver_result with blocker true") {
			t.Fatalf("%s stderr = %q; want autonomous staged boundary guidance and the blocker continuation", callID, serr)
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

	// 4. Sensitive paths (.env, symlink to .env, secrets/deploy.key) cannot be read.
	for i, cmd := range []string{"cat .env", "cat link-to-env", "cat secrets/deploy.key", "cat " + filepath.Join(canonRoot, ".env")} {
		callID := fmt.Sprintf("secret-%d", i)
		plan, err := f.PrepareShell(scoped, callID, cmd)
		if err != nil {
			t.Fatal(err)
		}
		status, out, _, execErr := execPlan(t, plan)
		if execErr != nil || status == 0 {
			t.Fatalf("sensitive read %q succeeded (%d, %v): out=%q", cmd, status, execErr, out)
		}
		if strings.Contains(out, "ghp_") || strings.Contains(out, "PRIVATE KEY") {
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

	// 6. Tracked out-of-scope file edits are reverted and reported; the claimed edit is kept.
	oosPlan, err := f.PrepareShell(scoped, "oos-edit", "printf dirty > other.go && printf edited > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, oosPlan); execErr != nil || status != 0 {
		t.Fatalf("oos-edit exec failed (%d, %v): stderr=%q", status, execErr, serr)
	}
	oos, err := f.CompleteShell(scoped, "oos-edit")
	if err != nil || !slices.Equal(oos.Reverted, []string{"other.go"}) {
		t.Fatalf("CompleteShell(oos) = %+v, %v; want other.go reverted", oos, err)
	}
	if _, statErr := os.Lstat(oosPlan.Cwd); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("per-call view survived CompleteShell: %v", statErr)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "other.go")); string(got) != "package main\n" {
		t.Fatalf("physical other.go = %q; want untouched baseline", got)
	}
	if got := stagedContentPtr(f, key, "data.txt"); got != "edited" {
		t.Fatalf("claimed edit beside a reverted one = %q; want edited", got)
	}

	// 7. A non-ephemeral tree created outside the scope is reverted as one entry.
	treePlan, err := f.PrepareShell(scoped, "oos-tree", "mkdir -p tools/scratch/bin tools/scratch/lib && printf x > tools/scratch/bin/run && printf y > tools/scratch/lib/helper.py")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, treePlan); execErr != nil || status != 0 {
		t.Fatalf("oos-tree exec failed (%d, %v): stderr=%q", status, execErr, serr)
	}
	if tree, err := f.CompleteShell(scoped, "oos-tree"); err != nil || !slices.Equal(tree.Reverted, []string{"tools/"}) {
		t.Fatalf("CompleteShell(oos-tree) = %+v, %v; want tools/ reverted as one entry", tree, err)
	}
}

func stagedContentPtr(f *vfs.FS, key vfs.BindingKey, rel string) string {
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
		if strings.Contains(out, "ghp_") {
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

func TestCheckSandboxReportsUnreadableWorkspace(t *testing.T) {
	ws := t.TempDir()
	if err := os.Chmod(ws, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ws, 0o700) })
	health := vfs.CheckSandbox(ws)
	if health.OK || !strings.Contains(health.Detail, ws) || health.Remedy == "" {
		t.Fatalf("CheckSandbox = %+v; want failure naming the unreadable workspace", health)
	}
}

func TestShellRegressions(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	if err := os.Symlink(filepath.Join(root, "does-not-exist"), filepath.Join(root, "dangling-link")); err != nil {
		t.Fatal(err)
	}
	testutil.WriteFakeTool(t, root, "run.sh", "#!/bin/sh\necho old\n")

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

func TestShellParallelCallsKeepIsolatedViews(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("b0"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "a.txt", "b.txt")

	p1, err := f.PrepareShell(c, "call-1", "printf a1 > a.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeProjected(t, "a.txt", "a1")(p1.Cwd)
	writeProjected(t, ".takt-outbox/first.bin", "out-1")(p1.Cwd)

	// Preparing a second parallel call for the same author must not clobber call-1's view or outbox.
	p2, err := f.PrepareShell(c, "call-2", "printf b2 > b.txt")
	if err != nil {
		t.Fatal(err)
	}
	if p1.Cwd == p2.Cwd {
		t.Fatalf("parallel calls share view dir: %s", p1.Cwd)
	}
	if got, err := os.ReadFile(filepath.Join(p1.Cwd, "a.txt")); err != nil || string(got) != "a1" {
		t.Fatalf("call-1 a.txt overwritten by parallel prepare: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(p1.Cwd, ".takt-outbox", "first.bin")); err != nil || string(got) != "out-1" {
		t.Fatalf("call-1 outbox clobbered by parallel prepare: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(p2.Cwd, "a.txt")); err != nil || string(got) != "a0" {
		t.Fatalf("call-2 saw uncommitted call-1 write: %q (%v)", got, err)
	}

	shellRun(t, p1, "0", nil)
	if _, err := f.CompleteShell(c, "call-1"); err != nil {
		t.Fatalf("CompleteShell(call-1) = %v", err)
	}
	if got, ok := stagedContent(f, key, "a.txt"); !ok || got != "a1" {
		t.Fatalf("staged a.txt = %q (%v); want a1", got, ok)
	}
	if err := f.ReleaseShell(c, "call-2"); err != nil {
		t.Fatalf("ReleaseShell(call-2) = %v", err)
	}
}

func TestShellSeededFromMergedBaseAndMidShellHostEdit(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("captured-base"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unclaimed.txt"), []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt", "absent.txt")

	// Orchestrator mutates physical disk before PrepareShell; the view must still reflect VFS captured bases.
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("host-drift"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "absent.txt"), []byte("host-created"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := f.PrepareShell(c, "seeded", "cat data.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(p.Cwd, "data.txt")); err != nil || string(got) != "captured-base" {
		t.Fatalf("projected data.txt = %q (%v); want captured-base", got, err)
	}
	if _, err := os.Lstat(filepath.Join(p.Cwd, "absent.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("projected absent.txt exists: %v; want absent per VFS base", err)
	}

	// Orchestrator edits and creates unclaimed host files while shell is in flight: harvest uses prepare baseline.
	if err := os.WriteFile(filepath.Join(root, "unclaimed.txt"), []byte("v2-by-host"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "host-added.txt"), []byte("new-host"), 0o600); err != nil {
		t.Fatal(err)
	}

	shellRun(t, p, "0", writeProjected(t, "data.txt", "specialist-write"))
	if _, err := f.CompleteShell(c, "seeded"); err != nil {
		t.Fatalf("CompleteShell failed due to mid-shell host edit: %v", err)
	}
	if got, ok := stagedContent(f, key, "data.txt"); !ok || got != "specialist-write" {
		t.Fatalf("staged data.txt = %q (%v); want specialist-write", got, ok)
	}
}

func TestShellTamperedTimestampDeletedSymlinkAndNonRegular(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	otherPath := filepath.Join(root, "other.txt")
	if err := os.WriteFile(otherPath, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.txt", filepath.Join(root, "sym.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fifo-victim"), []byte("orig"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")

	// 1. Same-length overwrite with preserved mtime/atime.
	p1, err := f.PrepareShell(c, "ts-tamper", "echo tamper")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p1, "0", func(stage string) {
		target := filepath.Join(stage, "other.txt")
		info, serr := os.Lstat(target)
		if serr != nil {
			t.Fatal(serr)
		}
		if werr := os.WriteFile(target, []byte("world"), 0o600); werr != nil {
			t.Fatal(werr)
		}
		if cerr := os.Chtimes(target, info.ModTime(), info.ModTime()); cerr != nil {
			t.Fatal(cerr)
		}
	})
	if res, err := f.CompleteShell(c, "ts-tamper"); err != nil || !slices.Equal(res.Reverted, []string{"other.txt"}) {
		t.Fatalf("CompleteShell(same-len timestamp tamper) = %+v, %v; want other.txt reverted", res, err)
	}

	// 2. Deleted out-of-scope projected symlink.
	p2, err := f.PrepareShell(c, "sym-del", "rm sym.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p2, "0", func(stage string) {
		if rerr := os.Remove(filepath.Join(stage, "sym.txt")); rerr != nil {
			t.Fatal(rerr)
		}
	})
	if res, err := f.CompleteShell(c, "sym-del"); err != nil || !slices.Equal(res.Reverted, []string{"sym.txt"}) {
		t.Fatalf("CompleteShell(deleted symlink) = %+v, %v; want sym.txt reverted", res, err)
	}

	// 3. Non-regular entry (named pipe) in place of unclaimed regular file is reverted without blocking.
	p3, err := f.PrepareShell(c, "fifo", "mkfifo fifo-victim")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p3, "0", func(stage string) {
		fifo := filepath.Join(stage, "fifo-victim")
		_ = os.Remove(fifo)
		if merr := unix.Mkfifo(fifo, 0o600); merr != nil {
			t.Fatal(merr)
		}
	})
	done := make(chan []string, 1)
	go func() {
		res, cerr := f.CompleteShell(c, "fifo")
		if cerr != nil {
			res.Reverted = []string{cerr.Error()}
		}
		done <- res.Reverted
	}()
	select {
	case reverted := <-done:
		if !slices.Equal(reverted, []string{"fifo-victim"}) {
			t.Fatalf("CompleteShell(fifo) reverted %v; want fifo-victim", reverted)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CompleteShell(fifo) blocked opening named pipe")
	}

	// 4. Preexisting secret in outbox is rejected with ErrScopeDenied; outbox/scope FIFOs and scope symlinks with ErrInvalidPath.
	if err := os.MkdirAll(filepath.Join(root, ".takt-outbox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".takt-outbox", ".env"), []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	p4, err := f.PrepareShell(c, "outbox-env", "touch .takt-outbox/.env")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p4, "0", writeProjected(t, ".takt-outbox/.env", "LEAK=1"))
	if _, err := f.CompleteShell(c, "outbox-env"); !errors.Is(err, vfs.ErrScopeDenied) {
		t.Fatalf("CompleteShell(.takt-outbox/.env) = %v; want ErrScopeDenied", err)
	}

	p5, err := f.PrepareShell(c, "outbox-fifo", "mkfifo .takt-outbox/pipe")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p5, "0", func(stage string) {
		if merr := unix.Mkfifo(filepath.Join(stage, ".takt-outbox", "pipe"), 0o600); merr != nil {
			t.Fatal(merr)
		}
	})
	if _, err := f.CompleteShell(c, "outbox-fifo"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(.takt-outbox/pipe) = %v; want ErrInvalidPath", err)
	}

	p6, err := f.PrepareShell(c, "scope-sym", "ln -s other.txt data.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p6, "0", func(stage string) {
		_ = os.Remove(filepath.Join(stage, "data.txt"))
		if serr := os.Symlink("other.txt", filepath.Join(stage, "data.txt")); serr != nil {
			t.Fatal(serr)
		}
	})
	if _, err := f.CompleteShell(c, "scope-sym"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("CompleteShell(scope symlink) = %v; want ErrInvalidPath", err)
	}

	// 5. Metadata-only touch on identical bytes does not fail scope checks on either clone (APFS/reflink) or copy baselines.
	p7, err := f.PrepareShell(c, "touch-noop", "touch other.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, p7, "0", func(stage string) {
		now := time.Now().Add(time.Minute)
		if cerr := os.Chtimes(filepath.Join(stage, "other.txt"), now, now); cerr != nil {
			t.Fatal(cerr)
		}
	})
	if _, err := f.CompleteShell(c, "touch-noop"); err != nil {
		t.Fatalf("CompleteShell(metadata touch identical bytes) = %v; want nil", err)
	}
}

func TestShellHarvestGitIgnoredNewDir(t *testing.T) {
	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("dist/\nnode_modules/\n.env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "pkg", "index.js"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	plan, err := f.PrepareShell(c, "npm-ci", "rm node_modules && mkdir -p node_modules/newpkg && printf fresh > node_modules/newpkg/a.js && printf captured > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	status, out, serr, execErr := execPlan(t, plan)
	if execErr != nil || status != 0 {
		t.Fatalf("execPlan = %d, %v (out=%q err=%q)", status, execErr, out, serr)
	}
	if _, err := f.CompleteShell(c, "npm-ci"); err != nil {
		t.Fatalf("CompleteShell(recreated gitignored dir) = %v", err)
	}
	if got, ok := stagedContent(f, key, "data.txt"); !ok || got != "captured" {
		t.Fatalf("staged data.txt = %q (%v); want captured", got, ok)
	}
	if disk, err := os.ReadFile(filepath.Join(root, "node_modules", "pkg", "index.js")); err != nil || string(disk) != "keep" {
		t.Fatalf("physical node_modules altered: %q (%v)", disk, err)
	}

	// Secret paths stay reverted even when .gitignore lists them.
	pEnv, err := f.PrepareShell(c, "gitignored-env", "touch .env")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pEnv, "0", writeProjected(t, ".env", "SECRET=1"))
	if res, err := f.CompleteShell(c, "gitignored-env"); err != nil || !slices.Equal(res.Reverted, []string{".env"}) {
		t.Fatalf("CompleteShell(gitignored .env) = %+v, %v; want .env reverted", res, err)
	}
}

func TestShellHarvestNestedGitIgnoreWithoutRootGit(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "subrepo"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "subrepo", ".gitignore"), []byte("dist/\n*.log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "subrepo", "app.ts"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	c, key := delegate(t, f, state, testSession, "dev", "unit", "subrepo/app.ts")
	plan, err := f.PrepareShell(c, "nested-build", "mkdir -p subrepo/dist && printf bundle > subrepo/dist/index.js && printf log > subrepo/build.log && printf new > subrepo/app.ts")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", func(stage string) {
		writeProjected(t, "subrepo/dist/index.js", "bundle")(stage)
		writeProjected(t, "subrepo/build.log", "log")(stage)
		writeProjected(t, "subrepo/app.ts", "new")(stage)
	})
	res, err := f.CompleteShell(c, "nested-build")
	if err != nil {
		t.Fatalf("CompleteShell(nested-build) = %v", err)
	}
	if len(res.Reverted) != 0 {
		t.Fatalf("CompleteShell(nested-build) reverted %v; want nested .gitignore outputs ignored", res.Reverted)
	}
	if got, ok := stagedContent(f, key, "subrepo/app.ts"); !ok || got != "new" {
		t.Fatalf("staged subrepo/app.ts = %q (%v); want new", got, ok)
	}

	// Non-ignored out-of-scope files in the nested directory are still reverted.
	pExtra, err := f.PrepareShell(c, "nested-oos", "printf extra > subrepo/extra.ts")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pExtra, "0", writeProjected(t, "subrepo/extra.ts", "extra"))
	if res, err := f.CompleteShell(c, "nested-oos"); err != nil || !slices.Equal(res.Reverted, []string{"subrepo/extra.ts"}) {
		t.Fatalf("CompleteShell(nested-oos) = %+v, %v; want subrepo/extra.ts reverted", res, err)
	}
}

func TestShellHarvestHeavyIgnoredDirsEphemeral(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	c, key := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	plan, err := f.PrepareShell(c, "heavy-ephemeral", "mkdir -p node_modules/pkg sub/.venv/bin target/debug && printf a > node_modules/pkg/index.js && printf b > sub/.venv/bin/python && printf c > target/debug/app && printf updated > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, plan, "0", func(stage string) {
		writeProjected(t, "node_modules/pkg/index.js", "a")(stage)
		writeProjected(t, "sub/.venv/bin/python", "b")(stage)
		writeProjected(t, "target/debug/app", "c")(stage)
		writeProjected(t, "data.txt", "updated")(stage)
	})
	res, err := f.CompleteShell(c, "heavy-ephemeral")
	if err != nil {
		t.Fatalf("CompleteShell(heavy-ephemeral) = %v", err)
	}
	if len(res.Reverted) != 0 {
		t.Fatalf("CompleteShell(heavy-ephemeral) reverted %v; want heavyIgnoredDirs treated as ephemeral", res.Reverted)
	}
	if got, ok := stagedContent(f, key, "data.txt"); !ok || got != "updated" {
		t.Fatalf("staged data.txt = %q (%v); want updated", got, ok)
	}

	// Ephemeral output goes with the view whatever its name, as its pruned
	// directories do, even inside a tree the workspace already held.
	if err := os.MkdirAll(filepath.Join(root, "__pycache__"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "__pycache__", "mod.pyc"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	pSecret, err := f.PrepareShell(c, "heavy-secret", "printf s > __pycache__/.env")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pSecret, "0", writeProjected(t, "__pycache__/.env", "SECRET=1"))
	if res, err := f.CompleteShell(c, "heavy-secret"); err != nil || len(res.Reverted) != 0 {
		t.Fatalf("CompleteShell(heavy-secret) = %+v, %v; want ephemeral output dropped silently", res, err)
	}

	// A regular file sharing a heavyIgnoredDirs name is not treated as a directory.
	pFile, err := f.PrepareShell(c, "heavy-file", "printf x > target")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pFile, "0", writeProjected(t, "target", "x"))
	if res, err := f.CompleteShell(c, "heavy-file"); err != nil || !slices.Equal(res.Reverted, []string{"target"}) {
		t.Fatalf("CompleteShell(heavy-file) = %+v, %v; want regular file target reverted", res, err)
	}
}

func TestShellClaimedFileInsideHeavyDir(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "vendor"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "vendor", "owned.go"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "vendor", "lib.go"), []byte("lib"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, key := delegate(t, f, state, testSession, "dev", "unit", "vendor/owned.go")
	plan, err := f.PrepareShell(c, "vendor-edit", "printf new > vendor/owned.go")
	if err != nil {
		t.Fatal(err)
	}
	if info, lerr := os.Lstat(filepath.Join(plan.Cwd, "vendor")); lerr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("vendor in view = (%v, %v); want materialized dir because it intersects scope", info, lerr)
	}
	status, _, serr, execErr := execPlan(t, plan)
	if execErr != nil || status != 0 {
		t.Fatalf("execPlan = (%d, %v): stderr=%q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(c, "vendor-edit"); err != nil {
		t.Fatalf("CompleteShell = %v", err)
	}
	if got, ok := stagedContent(f, key, "vendor/owned.go"); !ok || got != "new" {
		t.Fatalf("staged vendor/owned.go = %q (%v); want new", got, ok)
	}
	if disk, err := os.ReadFile(filepath.Join(root, "vendor", "owned.go")); err != nil || string(disk) != "old" {
		t.Fatalf("physical vendor/owned.go = %q (%v); want old", disk, err)
	}
}

func TestShellDetachedSetsidDescendant(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	pidFileName := "detached.pid"
	markFileName := "escaped.txt"
	var cmd string
	if runtime.GOOS == "linux" {
		nodeBin, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node not installed; skipping linux detached setsid test")
		}
		cmd = fmt.Sprintf(
			`%q -e 'const {spawn}=require("child_process"),fs=require("fs"),path=require("path");`+
				`const c=spawn(process.execPath,["-e","setTimeout(()=>fs.writeFileSync(path.join(process.env.TMPDIR,process.argv[1]),\"escaped\"),4500)",%q],{detached:true,stdio:"ignore"});`+
				`fs.writeFileSync(path.join(process.env.TMPDIR,%q),String(c.pid));c.unref();'`,
			nodeBin, markFileName, pidFileName,
		)
	} else {
		// The parent exits only after the child reports a completed setsid(),
		// so ordinary process-group cleanup cannot be what ends the child.
		cmd = `/usr/bin/perl -MPOSIX=setsid -e 'pipe(my $r, my $w) or die; defined(my $p=fork) or die; if($p){close $w; local $SIG{ALRM}=sub{die "child never detached\n"}; alarm 5; my $ok=<$r>; alarm 0; die "child never detached\n" unless defined $ok && $ok eq "detached"; open my $f,">","$ENV{TMPDIR}/detached.pid";print $f $p;exit 0;} close $r; setsid() > 0 or die; print $w "detached"; close $w; for my $fd (3..64){POSIX::close($fd);} open STDIN,"<","/dev/null"; open STDOUT,">","/dev/null"; open STDERR,">","/dev/null"; %ENV=(); exec "/bin/sleep","10"'`
	}
	plan, err := f.PrepareShell(c, "setsid-escape", cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if raw, rerr := os.ReadFile(filepath.Join(plan.Scratch, pidFileName)); rerr == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	status, _, serr, execErr := execPlan(t, plan)
	if execErr != nil || status != 0 {
		t.Fatalf("execPlan = (%d, %v); want (0, nil) after reaping setsid descendant (stderr=%q)", status, execErr, serr)
	}
	raw, rerr := os.ReadFile(filepath.Join(plan.Scratch, pidFileName))
	if rerr != nil {
		t.Fatalf("read %s: %v", pidFileName, rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if perr != nil || pid <= 0 {
		t.Fatalf("invalid detached pid %q: %v", string(raw), perr)
	}
	if !detachedChildTerminated(pid) {
		t.Fatalf("detached setsid child pid %d survived cleanup", pid)
	}
	if _, err := f.CompleteShell(c, "setsid-escape"); err != nil {
		t.Fatalf("CompleteShell(setsid-escape) = %v; want nil", err)
	}
}

// detachedChildTerminated reports whether the killed detached child is gone.
// On Linux the confining subreaper has already reaped it. On Darwin launchd
// collects it asynchronously, and kill(pid, 0) still succeeds on a zombie, so
// an exited child is one that disappears or shows the zombie state.
func detachedChildTerminated(pid int) bool {
	if runtime.GOOS == "linux" {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}
		state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if err == nil && strings.HasPrefix(strings.TrimSpace(string(state)), "Z") {
			return true
		}
	}
	return false
}

func TestShellTruncateSkillsVendorSecretsAndCaches(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	skillsScript := filepath.Join(fakeHome, filepath.FromSlash(model.OpenCodeSkillsDir), "takt-archify", "scripts", "archify.mjs")
	if err := os.MkdirAll(filepath.Dir(skillsScript), 0o700); err != nil {
		t.Fatal(err)
	}
	// The launcher mirrors installed skills: it resolves a sibling resource
	// relative to itself, so Node must read the whole skill tree, not one file.
	launcher := "// skill launcher ok\n" +
		"import { readFileSync } from \"node:fs\";\n" +
		"const guide = readFileSync(new URL(\"../references/guide.md\", import.meta.url), \"utf8\").trim();\n" +
		"console.log(`launcher:${process.argv[2]}:${guide}`);\n"
	if err := os.WriteFile(skillsScript, []byte(launcher), 0o600); err != nil {
		t.Fatal(err)
	}
	skillGuide := filepath.Join(filepath.Dir(filepath.Dir(skillsScript)), "references", "guide.md")
	if err := os.MkdirAll(filepath.Dir(skillGuide), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillGuide, []byte("guide-ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, secretRel := range []string{".azure/accessTokens.json", ".aws/credentials", ".kube/config", ".git-credentials", ".gitconfig", ".ssh/id_rsa", ".netrc"} {
		sp := filepath.Join(fakeHome, filepath.FromSlash(secretRel))
		if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sp, []byte("home-secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	toolTmp := t.TempDir()
	cargoHome := filepath.Join(toolTmp, "cargo")
	rustupHome := filepath.Join(toolTmp, "rustup")
	uvToolBin := filepath.Join(toolTmp, "uv-bin")
	goCache := filepath.Join(fakeHome, ".cache", "go", "build")
	goModCache := filepath.Join(fakeHome, ".cache", "go", "pkg", "mod")
	for _, d := range []string{filepath.Join(cargoHome, "bin"), filepath.Join(cargoHome, "registry"), rustupHome, uvToolBin, goCache, goModCache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testutil.WriteFakeTool(t, filepath.Join(cargoHome, "bin"), "cargo-stub", "#!/bin/sh\necho ok\n")
	t.Setenv("CARGO_HOME", cargoHome)
	t.Setenv("RUSTUP_HOME", rustupHome)
	t.Setenv("UV_TOOL_BIN_DIR", uvToolBin)
	t.Setenv("GOCACHE", goCache)
	t.Setenv("GOMODCACHE", goModCache)

	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	if err := os.MkdirAll(filepath.Join(root, "vendor"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "vendor", "lib.go"), []byte("package lib\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outboxSecret := filepath.Join(root, ".takt-outbox", ".env")
	if err := os.MkdirAll(filepath.Dir(outboxSecret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outboxSecret, []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}

	c, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)

	// Read-only role: ~/.config/opencode/skills/... is readable; truncate, home credential stores, scanned workspace secrets, and host caches are blocked.
	roPlan, err := f.PrepareShell(verifier, "ro-skill", "cat ~/.config/opencode/skills/takt-archify/scripts/archify.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if len(roPlan.Confirm) == 0 || roPlan.Mode != vfs.SandboxModeReadOnly {
		t.Fatalf("unexpected plan %+v", roPlan)
	}
	status, out, serr, execErr := execPlan(t, roPlan)
	if execErr != nil || status != 0 || !strings.Contains(out, "skill launcher ok") {
		t.Fatalf("ro-skill failed (%d, %v): out=%q err=%q", status, execErr, out, serr)
	}
	if _, err := f.CompleteShell(verifier, "ro-skill"); err != nil {
		t.Fatal(err)
	}

	blockedRO := []string{
		"truncate -s 0 data.txt",
		"cat " + outboxSecret,
		"cat " + filepath.Join(fakeHome, ".azure", "accessTokens.json"),
		"cat " + filepath.Join(fakeHome, ".aws", "credentials"),
		"cat " + filepath.Join(fakeHome, ".kube", "config"),
		"cat " + filepath.Join(fakeHome, ".git-credentials"),
		"cat " + filepath.Join(fakeHome, ".gitconfig"),
		"cat " + filepath.Join(fakeHome, ".netrc"),
		"cat " + filepath.Join(fakeHome, ".ssh", "id_rsa"),
		"printf evil > " + filepath.Join(skillsScript),
		"printf evil > " + filepath.Join(cargoHome, "bin", "evil"),
	}
	for i, cmd := range blockedRO {
		callID := fmt.Sprintf("ro-blk-%d", i)
		plan, err := f.PrepareShell(verifier, callID, cmd)
		if err != nil {
			t.Fatal(err)
		}
		status, out, _, execErr := execPlan(t, plan)
		if execErr != nil || status == 0 {
			t.Fatalf("readonly %q succeeded unexpectedly (%d, %v): out=%q", cmd, status, execErr, out)
		}
		if strings.Contains(out, "home-secret") || strings.Contains(out, "ghp_") {
			t.Fatalf("secret leaked on %q: %q", cmd, out)
		}
		if _, err := f.CompleteShell(verifier, callID); err != nil {
			t.Fatal(err)
		}
	}
	if disk, _ := os.ReadFile(filepath.Join(root, "data.txt")); string(disk) != "base-data\n" {
		t.Fatalf("truncate modified data.txt: %q", disk)
	}

	// Staged mode: ~/.config/opencode/skills/... resolves read-only through the per-call
	// HOME link, scratch-local GOCACHE/GOMODCACHE/CARGO_HOME are writable even
	// with Helm-style home caches, while host caches, skills writes, and
	// home/workspace secrets stay blocked.
	stOK, err := f.PrepareShell(c, "st-skill-and-cache", `cat ~/.config/opencode/skills/takt-archify/scripts/archify.mjs && mkdir -p "$GOCACHE" "$GOMODCACHE" "$CARGO_HOME/registry" && printf ok > "$GOCACHE/ok" && printf ok > "$GOMODCACHE/ok" && printf ok > "$CARGO_HOME/registry/ok"`)
	if err != nil {
		t.Fatal(err)
	}
	status, out, serr, execErr = execPlan(t, stOK)
	if execErr != nil || status != 0 || !strings.Contains(out, "skill launcher ok") {
		t.Fatalf("staged skill+scratch-cache failed (%d, %v): out=%q stderr=%q", status, execErr, out, serr)
	}
	if _, err := f.CompleteShell(c, "st-skill-and-cache"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(stOK.Scratch, "go-mod-cache", "ok")); err != nil {
		t.Fatalf("GOMODCACHE marker is not in the shell scratch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(goModCache, "ok")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("GOMODCACHE marker reached the host module cache: %v", err)
	}
	// The documented launcher command runs under the staged policy.
	if _, nodeErr := exec.LookPath("node"); nodeErr == nil {
		stNode, err := f.PrepareShell(c, "st-skill-node", "node ~/.config/opencode/skills/takt-archify/scripts/archify.mjs guide")
		if err != nil {
			t.Fatal(err)
		}
		status, out, serr, execErr = execPlan(t, stNode)
		if execErr != nil || status != 0 || !strings.Contains(out, "launcher:guide:guide-ok") {
			t.Fatalf("staged node launcher failed (%d, %v): out=%q stderr=%q", status, execErr, out, serr)
		}
		if _, err := f.CompleteShell(c, "st-skill-node"); err != nil {
			t.Fatal(err)
		}
	}
	for i, cmd := range []string{
		"printf evil > ~/.config/opencode/skills/takt-archify/scripts/archify.mjs",
		"printf evil > ~/.config/opencode/skills/takt-archify/references/guide.md",
		"cat " + filepath.Join(fakeHome, ".aws", "credentials"),
		"cat " + filepath.Join(fakeHome, ".ssh", "id_rsa"),
		"printf evil > " + filepath.Join(cargoHome, "registry", "poison"),
		"printf evil > " + filepath.Join(cargoHome, "bin", "evil"),
		"printf evil > " + filepath.Join(rustupHome, "evil"),
		"printf evil > " + filepath.Join(uvToolBin, "evil"),
		"printf evil > " + filepath.Join(goCache, "poison"),
		"cat " + filepath.Join(fakeHome, ".gitconfig"),
		"cat " + outboxSecret,
		"cat .env",
	} {
		callID := fmt.Sprintf("st-blk-%d", i)
		plan, err := f.PrepareShell(c, callID, cmd)
		if err != nil {
			t.Fatal(err)
		}
		status, out, _, execErr := execPlan(t, plan)
		if execErr != nil || status == 0 || strings.Contains(out, "ghp_") || strings.Contains(out, "home-secret") {
			t.Fatalf("staged %q unexpectedly succeeded/leaked (%d, %v): out=%q", cmd, status, execErr, out)
		}
		if _, err := f.CompleteShell(c, callID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildSafeEnvAndExecErrors(t *testing.T) {
	credUser := "u" + ":" + "p"
	credTok := "t" + ":" + "s"
	baseEnv := []string{
		"PATH=/usr/bin:/bin",
		"SSH_AUTH_SOCK=/tmp/ssh.sock",
		"GOCACHE=/host/gocache",
		"GOMODCACHE=/host/gomod",
		"HTTP_PROXY=",
		"HTTP_PROXY=http://" + credUser + "@proxy.local:8080",
		"HTTPS_PROXY=https://" + credTok + "@proxy.local:8443",
		"http_proxy=" + credUser + "@proxy.local:8080",
		"https_proxy=://bad",
		"https_proxy=http://127.0.0.1:3128",
		"NO_PROXY=localhost,127.0.0.1",
		"PLAYWRIGHT_BROWSERS_PATH=/opt/playwright",
		"NODE_PATH=/usr/lib/node_modules",
		"PLAYWRIGHT_MODULE=/usr/lib/node_modules/playwright/index.mjs",
		"MALFORMED",
	}
	env := vfs.BuildSafeEnv(baseEnv, "/tmp/home", "/tmp/scratch")
	joined := strings.Join(env, "\n")
	for _, want := range []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GOCACHE=" + filepath.Join("/tmp/scratch", "go-cache"),
		"GOMODCACHE=" + filepath.Join("/tmp/scratch", "go-mod-cache"),
		"UV_NO_SYNC=1",
		"https_proxy=http://127.0.0.1:3128",
		"NO_PROXY=localhost,127.0.0.1",
		"PLAYWRIGHT_BROWSERS_PATH=/opt/playwright",
		"NODE_PATH=/usr/lib/node_modules",
		"PLAYWRIGHT_MODULE=/usr/lib/node_modules/playwright/index.mjs",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("BuildSafeEnv missing %q in:\n%s", want, joined)
		}
	}
	for _, forbid := range []string{credUser, credTok, "SSH_AUTH_SOCK", "/host/gocache", "/host/gomod"} {
		if strings.Contains(joined, forbid) {
			t.Errorf("BuildSafeEnv leaked %q in:\n%s", forbid, joined)
		}
	}

	if status, err := vfs.ExecShell(context.Background(), "", nil, nil, nil); status != vfs.ShellNotAdmitted || !errors.Is(err, vfs.ErrIdentity) {
		t.Errorf("ExecShell(\"\") = (%d, %v); want ShellNotAdmitted + ErrIdentity", status, err)
	}
	if status, err := vfs.ExecShell(context.Background(), filepath.Join(t.TempDir(), "missing.json"), nil, nil, nil); status != vfs.ShellNotAdmitted || err == nil {
		t.Errorf("ExecShell(missing) = (%d, %v); want ShellNotAdmitted + error", status, err)
	}
	badJSON := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badJSON, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := vfs.ExecShell(context.Background(), badJSON, nil, nil, nil); status != vfs.ShellNotAdmitted || err == nil {
		t.Errorf("ExecShell(bad json) = (%d, %v); want ShellNotAdmitted + error", status, err)
	}
	incomplete := filepath.Join(t.TempDir(), "incomplete.json")
	if err := os.WriteFile(incomplete, []byte(`{"mode":"staged"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := vfs.ExecShell(context.Background(), incomplete, nil, nil, nil); status != vfs.ShellNotAdmitted || !errors.Is(err, vfs.ErrIdentity) {
		t.Errorf("ExecShell(incomplete) = (%d, %v); want ShellNotAdmitted + ErrIdentity", status, err)
	}
	badMode := filepath.Join(t.TempDir(), "badmode.json")
	if err := os.WriteFile(badMode, []byte(`{"mode":"unknown"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := vfs.ExecShell(context.Background(), badMode, nil, nil, nil); status != vfs.ShellNotAdmitted || !errors.Is(err, vfs.ErrIdentity) {
		t.Errorf("ExecShell(badmode) = (%d, %v); want ShellNotAdmitted + ErrIdentity", status, err)
	}

	// Over-4KB stderr triggers stderrSniffer cap without error.
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)
	bigErr, err := f.PrepareShell(verifier, "big-stderr", "head -c 5000 /dev/zero | tr '\\0' 'x' >&2; echo x > data.txt")
	if err != nil {
		t.Fatal(err)
	}
	status, _, serr, execErr := execPlan(t, bigErr)
	if execErr != nil || status == 0 || len(serr) < 5000 {
		t.Fatalf("big stderr = (%d, %v, len=%d); want non-zero with 5000B stderr", status, execErr, len(serr))
	}
}

func TestShellContextCancellation(t *testing.T) {
	f, root, state := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, author := delegate(t, f, state, testSession, "dev", "unit", "data.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", author)

	plan, err := f.PrepareShell(verifier, "cancel-sleep", "sleep 10")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	var out, errBuf bytes.Buffer
	status, execErr := vfs.ExecShell(ctx, plan.SpecPath, nil, &out, &errBuf)
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("ExecShell cancellation took %v; want prompt return", elapsed)
	}
	if execErr != nil && !errors.Is(execErr, context.DeadlineExceeded) {
		t.Fatalf("ExecShell(cancel) unexpected err = %v", execErr)
	}
	if status == 0 {
		t.Fatalf("ExecShell(cancel) status = 0; want non-zero on cancellation")
	}
}

func TestShellUnboundOutboxSetupFailAndViewIntegrity(t *testing.T) {
	// Smoke check with literal '$' in TMPDIR must not shell-expand paths.
	dollarBase := filepath.Join(t.TempDir(), "tmp$literal")
	if err := os.MkdirAll(dollarBase, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Run("smoke-dollar-tmpdir", func(t *testing.T) {
		t.Setenv("TMPDIR", dollarBase)
		if health := vfs.CheckSandbox(dollarBase); !health.OK {
			t.Fatalf("CheckSandbox with '$' in TMPDIR failed: %+v", health)
		}
	})

	f, root, state := newStore(t)
	initGitWorkspace(t, root)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".takt-outbox/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "claimed.txt"), []byte("initial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "cfg"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cfg", ".env"), []byte(syntheticGitHubToken()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cfg", "app.yaml"), []byte("port: 8080\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	c, key := delegate(t, f, state, testSession, "dev", "unit", "sub/claimed.txt")
	verifier, _ := judge(t, f, state, testSession, "verify", "unit/verify", key)

	// 1. Staged author nested outbox directory (.takt-outbox/dist/render.bin) is NOT pruned even when .gitignore ignores .takt-outbox/.
	pNested, err := f.PrepareShell(c, "staged-nested-outbox", "mkdir -p .takt-outbox/dist && printf bin-staged > .takt-outbox/dist/render.bin")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, serr, execErr := execPlan(t, pNested); execErr != nil || status != 0 {
		t.Fatalf("staged nested outbox exec = (%d, %v): %q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(c, "staged-nested-outbox"); err != nil {
		t.Fatalf("CompleteShell(staged-nested-outbox) = %v", err)
	}
	if got, rerr := os.ReadFile(filepath.Join(root, ".takt-outbox", "dist", "render.bin")); rerr != nil || string(got) != "bin-staged" {
		t.Fatalf("published nested outbox = %q (%v); want bin-staged", got, rerr)
	}

	// 2. Unbound eligible producer (analyst / fix) publishes .takt-outbox/sub/asset.bin with Capture=false while blocking general workspace writes and cfg/.env reads.
	unboundProducer := vfs.Caller{SessionID: testSession, HostSession: "unbound-prod", Agent: "analyst"}
	pUnbound, err := f.PrepareShell(unboundProducer, "unbound-outbox", "cat cfg/app.yaml >/dev/null && mkdir -p .takt-outbox/sub && printf unbound-bin > .takt-outbox/sub/asset.bin")
	if err != nil {
		t.Fatal(err)
	}
	if pUnbound.Capture || !pUnbound.Outbox {
		t.Fatalf("unbound producer plan = %+v; want Capture=false, Outbox=true", pUnbound)
	}
	if status, _, serr, execErr := execPlan(t, pUnbound); execErr != nil || status != 0 {
		t.Fatalf("unbound outbox exec = (%d, %v): %q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(unboundProducer, "unbound-outbox"); err != nil {
		t.Fatalf("CompleteShell(unbound-outbox) = %v", err)
	}
	if got, rerr := os.ReadFile(filepath.Join(root, ".takt-outbox", "sub", "asset.bin")); rerr != nil || string(got) != "unbound-bin" {
		t.Fatalf("unbound published asset = %q (%v); want unbound-bin", got, rerr)
	}

	// Unbound producer general workspace write and cfg/.env read are blocked in kernel.
	for i, badCmd := range []string{"printf evil > keep.txt", "cat cfg/.env"} {
		callID := fmt.Sprintf("unbound-blk-%d", i)
		pBlk, perr := f.PrepareShell(unboundProducer, callID, badCmd)
		if perr != nil {
			t.Fatal(perr)
		}
		status, out, _, execErr := execPlan(t, pBlk)
		if execErr != nil || status == 0 || strings.Contains(out, "CFG_SECRET") {
			t.Fatalf("unbound %q unexpectedly succeeded (%d, %v): %q", badCmd, status, execErr, out)
		}
		if _, cerr := f.CompleteShell(unboundProducer, callID); cerr != nil {
			t.Fatal(cerr)
		}
	}
	// Verifier is NOT an outbox producer: writing .takt-outbox/ fails.
	pVer, err := f.PrepareShell(verifier, "ver-no-outbox", "mkdir -p .takt-outbox && printf no > .takt-outbox/ver.bin")
	if err != nil {
		t.Fatal(err)
	}
	if pVer.Outbox {
		t.Fatalf("verifier plan unexpectedly enabled Outbox: %+v", pVer)
	}
	if status, _, _, execErr := execPlan(t, pVer); execErr != nil || status == 0 {
		t.Fatalf("verifier outbox write unexpectedly succeeded (%d, %v)", status, execErr)
	}
	if _, err := f.CompleteShell(verifier, "ver-no-outbox"); err != nil {
		t.Fatal(err)
	}

	// 3. Missing staged view root returns an explicit error instead of importing deletions.
	pMissingView, err := f.PrepareShell(c, "missing-view", "echo ok")
	if err != nil {
		t.Fatal(err)
	}
	shellRun(t, pMissingView, "0", func(stage string) {
		if rerr := os.RemoveAll(stage); rerr != nil {
			t.Fatal(rerr)
		}
	})
	if _, err := f.CompleteShell(c, "missing-view"); err == nil {
		t.Fatal("CompleteShell with missing staged view succeeded; want error rather than silent deletion")
	}
	if len(f.InspectDelta(key).Files) != 0 {
		t.Fatalf("missing staged view imported deletions: %+v", f.InspectDelta(key).Files)
	}

	// 4. Staged call that fails confinement setup retires cleanly and deletes its call directory without importing.
	pSetupFail, err := f.PrepareShell(c, "setup-fail", "printf should-not-run > sub/claimed.txt")
	if err != nil {
		t.Fatal(err)
	}
	callDir := filepath.Dir(pSetupFail.SpecPath)
	if err := os.WriteFile(pSetupFail.SpecPath, []byte(`{"mode":"unknown"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, eerr := vfs.ExecShell(context.Background(), pSetupFail.SpecPath, nil, nil, nil); st != vfs.ShellNotAdmitted || eerr == nil {
		t.Fatalf("ExecShell(corrupt spec) = (%d, %v); want ShellNotAdmitted + error", st, eerr)
	}
	if _, statErr := os.Stat(filepath.Join(callDir, "invoked")); statErr != nil {
		t.Fatalf("invoked marker missing after ExecShell ran: %v", statErr)
	}
	if _, err := f.CompleteShell(c, "setup-fail"); err != nil {
		t.Fatalf("CompleteShell(setup-fail) = %v; want clean retirement without ErrShellDescendants", err)
	}
	if _, statErr := os.Stat(callDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("call directory %s leaked after setup-failed retirement: %v", callDir, statErr)
	}
	if len(f.InspectDelta(key).Files) != 0 {
		t.Fatalf("setup-failed call imported delta: %+v", f.InspectDelta(key).Files)
	}

	// 5. Claimed path whose parent directory was replaced on host disk by a symlink after claim is refused during PrepareShell without writing through the symlink and cleans up callDir.
	write(t, f, c, "stage-claimed", "sub/claimed.txt", "staged-secret-overlay")
	outsideVictimDir := t.TempDir()
	outsideVictimFile := filepath.Join(outsideVictimDir, "claimed.txt")
	if err := os.WriteFile(outsideVictimFile, []byte("live-host-victim"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideVictimDir, filepath.Join(root, "sub")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PrepareShell(c, "symlink-parent", "cat sub/claimed.txt"); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("PrepareShell(symlink ancestor of claimed path) = %v; want ErrInvalidPath", err)
	}
	if got, rerr := os.ReadFile(outsideVictimFile); rerr != nil || string(got) != "live-host-victim" {
		t.Fatalf("PrepareShell overwrote external symlink target: %q (%v)", got, rerr)
	}
	authorShellDir := filepath.Dir(filepath.Dir(callDir))
	// A missing calls directory or an empty listing proves no leak; any other
	// listing failure leaves the question open, so it fails the test.
	entries, rerr := os.ReadDir(filepath.Join(authorShellDir, "calls"))
	if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		t.Fatalf("list call directories: %v", rerr)
	}
	if len(entries) != 0 {
		t.Fatalf("failed PrepareShell leaked call directories: %v", entries)
	}
}

func TestShellPrepareWorkdir(t *testing.T) {
	f, root, state := newStore(t)
	canonRoot := canonical(t, root)
	subrepo := filepath.Join(root, "subrepo")
	if err := os.MkdirAll(subrepo, 0o700); err != nil {
		t.Fatal(err)
	}
	initGitWorkspace(t, subrepo)
	if err := os.WriteFile(filepath.Join(root, "plain.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs", ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Read-only role: absolute and relative workdir inside nested git repo run git status --short.
	ro := vfs.Caller{SessionID: testSession, HostSession: testSession, Agent: vfs.OrchestratorInstance}
	for i, wd := range []string{filepath.Join(canonRoot, "subrepo"), "subrepo"} {
		callID := fmt.Sprintf("ro-wd-%d", i)
		plan, err := f.PrepareShellWithWorkdir(ro, callID, "git status --short", wd)
		if err != nil {
			t.Fatalf("PrepareShellWithWorkdir(ro, %q) = %v", wd, err)
		}
		if plan.Cwd != filepath.Join(canonRoot, "subrepo") {
			t.Fatalf("ro plan.Cwd = %q; want %q", plan.Cwd, filepath.Join(canonRoot, "subrepo"))
		}
		if status, _, serr, execErr := execPlan(t, plan); execErr != nil || status != 0 {
			t.Fatalf("ro git status --short (%q) = (%d, %v): stderr=%q", wd, status, execErr, serr)
		}
		if _, err := f.CompleteShell(ro, callID); err != nil {
			t.Fatal(err)
		}
	}

	// Outbox-eligible unbound caller: workdir lands in outbox view's subrepo.
	analyst := vfs.Caller{SessionID: testSession, HostSession: "analyst-host", Agent: "analyst"}
	outboxPlan, err := f.PrepareShellWithWorkdir(analyst, "outbox-wd", "git status --short", "subrepo")
	if err != nil {
		t.Fatalf("PrepareShellWithWorkdir(outbox) = %v", err)
	}
	if !outboxPlan.Outbox || filepath.Base(outboxPlan.Cwd) != "subrepo" || strings.HasPrefix(outboxPlan.Cwd, canonRoot) {
		t.Fatalf("outbox plan = %+v; want outbox view subdir outside workspace", outboxPlan)
	}
	if status, _, serr, execErr := execPlan(t, outboxPlan); execErr != nil || status != 0 {
		t.Fatalf("outbox git status --short = (%d, %v): stderr=%q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(analyst, "outbox-wd"); err != nil {
		t.Fatal(err)
	}

	// Staged author: workdir lands in staged view's subrepo and captures changes relative to root.
	author, key := delegate(t, f, state, testSession, "dev", "unit-wd", "subrepo/data.txt")
	stagedPlan, err := f.PrepareShellWithWorkdir(author, "staged-wd", "printf updated > data.txt", "subrepo")
	if err != nil {
		t.Fatalf("PrepareShellWithWorkdir(staged) = %v", err)
	}
	if !stagedPlan.Capture || filepath.Base(stagedPlan.Cwd) != "subrepo" || strings.HasPrefix(stagedPlan.Cwd, canonRoot) {
		t.Fatalf("staged plan = %+v; want staged view subdir outside workspace", stagedPlan)
	}
	if status, _, serr, execErr := execPlan(t, stagedPlan); execErr != nil || status != 0 {
		t.Fatalf("staged write = (%d, %v): stderr=%q", status, execErr, serr)
	}
	if _, err := f.CompleteShell(author, "staged-wd"); err != nil {
		t.Fatal(err)
	}
	if got, ok := stagedContent(f, key, "subrepo/data.txt"); !ok || got != "updated" {
		t.Fatalf("staged subrepo/data.txt = %q (%v); want updated", got, ok)
	}

	// Escapes, sensitive directories, non-existent paths, and non-directories are refused.
	for i, tc := range []struct {
		wd   string
		want error
	}{
		{"../escape", vfs.ErrScopeDenied},
		{"escape-link", vfs.ErrScopeDenied},
		{"docs/.ssh", vfs.ErrScopeDenied},
		{".takt-ai", vfs.ErrScopeDenied},
		{"missing-dir", vfs.ErrInvalidPath},
		{"plain.txt", vfs.ErrInvalidPath},
	} {
		callID := fmt.Sprintf("deny-wd-%d", i)
		if _, err := f.PrepareShellWithWorkdir(ro, callID, "pwd", tc.wd); !errors.Is(err, tc.want) {
			t.Errorf("PrepareShellWithWorkdir(%q) = %v; want %v", tc.wd, err, tc.want)
		}
	}
}
