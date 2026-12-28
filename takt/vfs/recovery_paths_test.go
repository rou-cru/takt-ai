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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/rou-cru/takt-ai/takt/vfs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// externalContent stands in for an edit made outside the coordinator.
	externalContent = "edited elsewhere"
	// newFileMode is the mode a flush gives a file it creates.
	newFileMode os.FileMode = 0o644
	// executableMode is a base mode a flush must preserve.
	executableMode os.FileMode = 0o751
	// directoryMode is the mode a flush gives the parent directories it creates.
	directoryMode os.FileMode = 0o755
	// stateFileMode and stateDirectoryMode are the modes of the private store.
	stateFileMode      os.FileMode = 0o600
	stateDirectoryMode os.FileMode = 0o700
)

var errInjected = errors.New("injected failure")

// recoveryPending reports whether an incomplete consolidation's manifest is
// retained: RecoveryRepair answers nil with no error exactly when none is.
func recoveryPending(f *vfs.FS) bool {
	repair, err := f.RecoveryRepair()
	return repair != nil || err != nil
}

// sha256Hex is the content hash the journal records for a present file.
func sha256Hex(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// stagedAndGated stages content for rel under a fresh binding and passes its gate.
func stagedAndGated(t *testing.T, f *vfs.FS, rel, content string, action vfs.OperationType) (vfs.BindingKey, vfs.OperationResult) {
	t.Helper()
	key := bind(t, f, "author", "unit", "dev", rel)
	r := apply(t, f, applyCase{key, "stage", 0, action, rel, content})
	gate(t, f, key, r)
	return key, r
}

// failAt makes the flush fail at the named boundary, once.
func failAt(f *vfs.FS, point string) {
	f.SetFailpoint(func(p string) error {
		if p == point {
			return errInjected
		}
		return nil
	})
}

func TestConsolidateCreatesMissingDirectoriesAndDeletesFiles(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "old.txt"), []byte("old"), executableMode); err != nil {
		t.Fatal(err)
	}
	key := bind(t, f, "author", "unit", "dev", "deep/er/new.txt", "old.txt")
	r := apply(t, f, applyCase{key, "create", 0, vfs.OpCreate, "deep/er/new.txt", "fresh"})
	r = apply(t, f, applyCase{key, "delete", r.Revision, vfs.OpDelete, "old.txt", ""})
	gate(t, f, key, r)
	if err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "deep/er/new.txt"))
	if err != nil || info.Mode().Perm() != newFileMode {
		t.Fatalf("created file: %v, %v; want mode %v", info, err, newFileMode)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "deep/er/new.txt")); string(data) != "fresh" {
		t.Fatalf("created content = %q", data)
	}
	if _, err := os.Stat(filepath.Join(root, "old.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted file still on disk: %v", err)
	}
	flushed := map[string]string{}
	for _, e := range f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		if e.Operation == vfs.OpFlush {
			flushed[e.Path] = e.AfterHash
		}
	}
	if len(flushed) != 2 || flushed["old.txt"] != "" || flushed["deep/er/new.txt"] != sha256Hex("fresh") {
		t.Fatalf("flush journal = %v; want a hash for the new file and none for the deletion", flushed)
	}
}

func TestConsolidateRefusesWhenBaseChangedAfterStaging(t *testing.T) {
	f, root, _ := newStore(t)
	key, r := stagedAndGated(t, f, "a.txt", "staged", vfs.OpCreate)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(externalContent), newFileMode); err != nil {
		t.Fatal(err)
	}
	if err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false); !errors.Is(err, vfs.ErrBaseChanged) || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("ConsolidateCheckpoint() = %v; want ErrBaseChanged naming a.txt", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != externalContent {
		t.Fatalf("the refused flush overwrote the external edit: %q", data)
	}
	if recoveryPending(f) {
		t.Fatal("a flush refused before any write demanded recovery")
	}
	if stagedCount(f, key) != 1 {
		t.Fatal("the refused flush discarded staged work")
	}
}

func TestFlushDetectsForeignContentWrittenDuringFlush(t *testing.T) {
	f, root, _ := newStore(t)
	key, r := stagedAndGated(t, f, "a.txt", "staged", vfs.OpCreate)
	f.SetFailpoint(func(p string) error {
		if p == "after/a.txt" {
			return os.WriteFile(filepath.Join(root, "a.txt"), []byte(externalContent), newFileMode)
		}
		return nil
	})
	if err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false); !errors.Is(err, vfs.ErrBaseChanged) || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("ConsolidateCheckpoint() = %v; want ErrBaseChanged naming a.txt", err)
	}
	if _, err := f.ReadUnderGate(key, "a.txt"); !errors.Is(err, vfs.ErrRecoveryRequired) {
		t.Fatalf("work continued after a half-verified flush: %v", err)
	}
	f.SetFailpoint(nil)
	if err := f.Recover(); !errors.Is(err, vfs.ErrBaseChanged) {
		t.Fatalf("Recover() = %v; want ErrBaseChanged, never an overwrite of foreign content", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != externalContent {
		t.Fatalf("recovery overwrote foreign content: %q", data)
	}
}

func TestCheckpointPersistenceFailureFaultsTheStore(t *testing.T) {
	f, root, state := newStore(t)
	key, r := stagedAndGated(t, f, "a.txt", "staged", vfs.OpCreate)
	execState(t, state, `CREATE TRIGGER fail_state BEFORE UPDATE ON state BEGIN SELECT RAISE(ABORT,'disk full'); END;`)
	err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false)
	if !errors.Is(err, vfs.ErrStoreFailed) || !errors.Is(err, vfs.ErrFlushPartial) {
		t.Fatalf("ConsolidateCheckpoint() = %v; want ErrStoreFailed and ErrFlushPartial", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "a.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a flush that could not record its intent wrote to disk: %v", statErr)
	}
	if _, err := f.Apply(vfs.Operation{Key: key, CallID: "after", Action: vfs.OpRead, Path: "a.txt"}); !errors.Is(err, vfs.ErrStoreFailed) {
		t.Fatalf("Apply() after a store fault = %v; want ErrStoreFailed", err)
	}
}

func TestRecoverJournalsTheRestoration(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("base"), executableMode); err != nil {
		t.Fatal(err)
	}
	key, r := stagedAndGated(t, f, "a.txt", "staged", vfs.OpPatch)
	failAt(f, "verified")
	if err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false); !errors.Is(err, errInjected) {
		t.Fatalf("ConsolidateCheckpoint() = %v; want the injected failure", err)
	}
	f.SetFailpoint(nil)
	if err := f.Recover(); err != nil {
		t.Fatal(err)
	}
	if recoveryPending(f) {
		t.Fatal("recovery manifest survived a completed restoration")
	}
	data, _ := os.ReadFile(filepath.Join(root, "a.txt"))
	info, _ := os.Stat(filepath.Join(root, "a.txt"))
	if string(data) != "base" || info.Mode().Perm() != executableMode {
		t.Fatalf("restored %q with mode %v; want the original", data, info.Mode().Perm())
	}
	var restored bool
	for _, e := range f.JournalPage("", "", -1, vfs.MaxJournalPageSize) {
		restored = restored || (e.Operation == "recovery" && e.Outcome == "restored")
	}
	if !restored {
		t.Fatal("journal does not record the restoration")
	}
	if err := f.ConsolidateCheckpoint(key, "retry", r.Revision, false); err != nil {
		t.Fatalf("staged work could not be flushed again after recovery: %v", err)
	}
}

func TestRecoverRefusesATouchedPathTurnedSymlink(t *testing.T) {
	f, root, _ := newStore(t)
	key, r := stagedAndGated(t, f, "a.txt", "staged", vfs.OpCreate)
	failAt(f, "after/a.txt")
	if err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false); !errors.Is(err, errInjected) {
		t.Fatalf("ConsolidateCheckpoint() = %v", err)
	}
	f.SetFailpoint(nil)
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("safe"), newFileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := f.Recover(); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("Recover() = %v; want ErrInvalidPath", err)
	}
	if !recoveryPending(f) {
		t.Fatal("refused recovery dropped the manifest")
	}
	if data, _ := os.ReadFile(target); string(data) != "safe" {
		t.Fatalf("recovery wrote through the symlink: %q", data)
	}
}

func TestRecoverRetriesAfterACheckpointFailure(t *testing.T) {
	f, root, _ := newStore(t)
	key, r := stagedAndGated(t, f, "a.txt", "staged", vfs.OpCreate)
	failAt(f, "after/a.txt")
	if err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false); !errors.Is(err, errInjected) {
		t.Fatalf("ConsolidateCheckpoint() = %v", err)
	}
	failAt(f, "restored/a.txt")
	if err := f.Recover(); !errors.Is(err, errInjected) {
		t.Fatalf("Recover() = %v; want the injected failure", err)
	}
	if !recoveryPending(f) {
		t.Fatal("a failed restoration dropped the manifest")
	}
	f.SetFailpoint(nil)
	if err := f.Recover(); err != nil {
		t.Fatalf("second Recover() = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created file survived recovery: %v", err)
	}
}

// validatePath is the verdict of the store's canonical workspace-path check
// on path: Bind admits a claim's scope path only through it.
func validatePath(f *vfs.FS, path string) error {
	_, err := f.Bind(vfs.Identity{SessionID: "s", WorkUnitID: path, AttemptID: "1", AgentID: "validator", Specialist: "dev", InvariantsHash: "h"}, []string{path})
	return err
}

func TestValidatePathAcceptsMissingAndPlainPaths(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.MkdirAll(filepath.Join(root, "dir"), directoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "file.txt"), nil, newFileMode); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"dir/file.txt", "dir/absent.txt", "no/such/deep/file.txt", "plain.txt"} {
		if err := validatePath(f, p); err != nil {
			t.Errorf("validatePath(%q) = %v; want accepted", p, err)
		}
	}
}

func TestValidatePathRejectsUnsafeExistingEntries(t *testing.T) {
	f, root, _ := newStore(t)
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, directoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), nil, newFileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{
		"file used as a directory":  "file.txt/child",
		"directory as the file":     "real",
		"symlinked directory":       "link/child",
		"decomposed unicode name":   "é.txt",
		"case alias of a directory": "REAL/x",
	} {
		if err := validatePath(f, p); !errors.Is(err, vfs.ErrInvalidPath) {
			t.Errorf("%s: validatePath(%q) = %v; want ErrInvalidPath", name, p, err)
		}
	}
}

func TestPhysicalReadsBaseFiles(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "exec.sh"), []byte("#!/bin/sh"), executableMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "exec.sh"), executableMode); err != nil {
		t.Fatal(err)
	}
	got, err := f.Physical("exec.sh")
	if err != nil || !got.Present || string(got.Content) != "#!/bin/sh" || got.Mode != executableMode {
		t.Fatalf("physical(existing) = %+v, %v", got, err)
	}
	if got, err := f.Physical("absent.sh"); err != nil || got.Present || got.Content != nil {
		t.Fatalf("physical(absent) = %+v, %v; want an absent base", got, err)
	}
	if _, err := f.Physical(escapingPath); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("physical(escaping) = %v; want ErrInvalidPath", err)
	}
}

func TestCaptureBaseKeepsTheFirstSnapshot(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("first"), newFileMode); err != nil {
		t.Fatal(err)
	}
	const agent = vfs.BindingKey("capturer")
	if err := f.CaptureBaseLocked(agent, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("second"), newFileMode); err != nil {
		t.Fatal(err)
	}
	if err := f.CaptureBaseLocked(agent, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if base, _ := f.StagedBase(agent, "a.txt"); string(base.Content) != "first" || !base.Present {
		t.Fatalf("base = %+v; want the first snapshot kept", base)
	}
	if err := f.CaptureBaseLocked(agent, escapingPath); !errors.Is(err, vfs.ErrInvalidPath) {
		t.Fatalf("captureBaseLocked(escaping) = %v; want ErrInvalidPath", err)
	}
	if _, kept := f.StagedBase(agent, escapingPath); kept {
		t.Fatal("a refused path was recorded as a base")
	}
}

func TestParentHelpersRefuseUnsafeParents(t *testing.T) {
	f, root, _ := newStore(t)
	if err := os.Mkdir(filepath.Join(root, "real"), directoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), nil, newFileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := f.SyncParent("real/x"); err != nil {
		t.Errorf("syncParent(existing parent) = %v", err)
	}
	if err := f.SyncParent("missing/x"); err == nil {
		t.Error("syncParent(missing parent) succeeded")
	}
	for _, rel := range []string{"file.txt/x", "link/x", "missing/x"} {
		if dir, err := f.OpenParent(rel); err == nil {
			_ = dir.Close()
			t.Errorf("openParent(%q) succeeded; want a refusal to traverse it", rel)
		}
	}
	for _, rel := range []string{"top.txt", "real/x"} {
		dir, err := f.OpenParent(rel)
		if err != nil {
			t.Errorf("openParent(%q) = %v", rel, err)
			continue
		}
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestReassignScopeRefreshesPhysicalBaseAfterDrift(t *testing.T) {
	t.Run("in-place reassignment preserves external edit until re-staged", func(t *testing.T) {
		f, root, state := newStore(t)
		key, r := stagedAndGated(t, f, "a.txt", "staged", vfs.OpCreate)
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(externalContent), newFileMode); err != nil {
			t.Fatal(err)
		}
		if err := f.ConsolidateCheckpoint(key, "cp", r.Revision, false); !errors.Is(err, vfs.ErrBaseChanged) {
			t.Fatalf("ConsolidateCheckpoint() before reassign = %v; want ErrBaseChanged", err)
		}
		rebound, err := f.ReassignScope(vfs.Identity{
			SessionID: "s", WorkUnitID: "reconcile", AgentID: "dev", Specialist: "dev",
		}, key, []string{"a.txt", "unstaged.txt"})
		if err != nil || rebound != key {
			t.Fatalf("ReassignScope() = %q, %v; want %q, nil", rebound, err, key)
		}
		// Without re-staging a.txt, consolidation still rejects the drifted base
		// and never overwrites the external edit on disk.
		if err := f.ConsolidateCheckpoint(key, "cp-unreconciled", r.Revision, false); !errors.Is(err, vfs.ErrBaseChanged) {
			t.Fatalf("ConsolidateCheckpoint() without re-stage = %v; want ErrBaseChanged", err)
		}
		if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != externalContent {
			t.Fatalf("a.txt = %q; want preserved external content %q", data, externalContent)
		}

		// Re-open the store to verify pendingBases durability, then re-stage
		// reconciled work; consolidation now succeeds against the observed base.
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		f, err = vfs.Open(root, state)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })

		reconciled := apply(t, f, applyCase{key, "reconcile-write", r.Revision, vfs.OpPatch, "a.txt", "reconciled"})
		// A second external edit arriving after reassignment still stops consolidation.
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("newer external"), newFileMode); err != nil {
			t.Fatal(err)
		}
		if err := f.ConsolidateCheckpoint(key, "cp-newer-drift", reconciled.Revision, false); !errors.Is(err, vfs.ErrBaseChanged) {
			t.Fatalf("ConsolidateCheckpoint() after post-reassign drift = %v; want ErrBaseChanged", err)
		}
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(externalContent), newFileMode); err != nil {
			t.Fatal(err)
		}
		if err := f.ConsolidateCheckpoint(key, "cp-after-reconcile", reconciled.Revision, false); err != nil {
			t.Fatalf("ConsolidateCheckpoint() after reconcile = %v; want nil", err)
		}
		if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != "reconciled" {
			t.Fatalf("a.txt = %q; want reconciled", data)
		}
	})

	t.Run("partial handover preserves external edit until re-staged and refreshes unstaged paths", func(t *testing.T) {
		f, root, _ := newStore(t)
		key := bind(t, f, "dev", "u", "dev", "a.txt", "b.txt", "idle.txt")
		apply(t, f, applyCase{key, "w-a", 0, vfs.OpCreate, "a.txt", "staged-a"})
		apply(t, f, applyCase{key, "w-b", 1, vfs.OpCreate, "b.txt", "staged-b"})
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(externalContent), newFileMode); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "idle.txt"), []byte("external-idle"), newFileMode); err != nil {
			t.Fatal(err)
		}
		moved, err := f.ReassignScope(vfs.Identity{
			SessionID: "s", WorkUnitID: "take-a", AgentID: "fix", Specialist: "fix",
		}, key, []string{"a.txt", "idle.txt"})
		if err != nil || moved == key {
			t.Fatalf("ReassignScope(handover) = %q, %v; want new key", moved, err)
		}
		if err := f.ConsolidateCheckpoint(moved, "cp-unreconciled", 0, false); !errors.Is(err, vfs.ErrBaseChanged) {
			t.Fatalf("ConsolidateCheckpoint(moved without re-stage) = %v; want ErrBaseChanged", err)
		}
		if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != externalContent {
			t.Fatalf("a.txt = %q; want preserved external content %q", data, externalContent)
		}
		// Re-staging a.txt promotes the base captured at handover, and unstaged
		// idle.txt already refreshed its base.
		r1 := apply(t, f, applyCase{moved, "reconcile-a", 0, vfs.OpPatch, "a.txt", "reconciled-a"})
		r2 := apply(t, f, applyCase{moved, "write-idle", r1.Revision, vfs.OpPatch, "idle.txt", "updated-idle"})
		if err := f.ConsolidateCheckpoint(moved, "cp-moved", r2.Revision, false); err != nil {
			t.Fatalf("ConsolidateCheckpoint(moved) = %v; want nil", err)
		}
		if data, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(data) != "reconciled-a" {
			t.Fatalf("a.txt = %q; want reconciled-a", data)
		}
		if data, _ := os.ReadFile(filepath.Join(root, "idle.txt")); string(data) != "updated-idle" {
			t.Fatalf("idle.txt = %q; want updated-idle", data)
		}
	})
}
