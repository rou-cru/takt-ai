package setup_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
)

func simplePlan(content string) []setup.TargetPlan {
	return []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{"a.txt"},
		Artifacts:    []setup.Artifact{{Path: "a.txt", Content: []byte(content)}},
	}}
}

func TestApplyContextInstallsAndReapplyIsUnchanged(t *testing.T) {
	root := t.TempDir()
	plans := simplePlan("hello")

	result, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{})
	if err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	if len(result.Changed) != 1 || result.Changed[0] != "a.txt" {
		t.Fatalf("first ApplyContext() Changed = %v, want [a.txt]", result.Changed)
	}
	content, err := os.ReadFile(filepath.Join(root, "a.txt"))
	if err != nil || string(content) != "hello" {
		t.Fatalf("a.txt content = %q, %v, want %q", content, err, "hello")
	}
	if _, err := setup.LoadOwnershipManifest(root); err != nil {
		t.Fatalf("LoadOwnershipManifest() error = %v, want the manifest to exist after install", err)
	}

	result, err = setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{})
	if err != nil {
		t.Fatalf("second ApplyContext() error = %v", err)
	}
	if len(result.Changed) != 0 {
		t.Errorf("second ApplyContext() Changed = %v, want none (identical content)", result.Changed)
	}
	if len(result.Unchanged) != 1 || result.Unchanged[0] != "a.txt" {
		t.Errorf("second ApplyContext() Unchanged = %v, want [a.txt]", result.Unchanged)
	}
}

func TestApplyContextRejectsUnsupportedTarget(t *testing.T) {
	root := t.TempDir()
	plans := []setup.TargetPlan{{
		Target:       "not-a-real-target",
		ManagedPaths: []string{"a.txt"},
		Artifacts:    []setup.Artifact{{Path: "a.txt", Content: []byte("x")}},
	}}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err == nil {
		t.Fatal("ApplyContext() error = nil, want an error for an unsupported target")
	}
}

func TestUninstallContextRemovesOwnedFiles(t *testing.T) {
	root := t.TempDir()
	plans := simplePlan("hello")
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}

	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil {
		t.Fatalf("UninstallContext() error = %v", err)
	}
	if len(result.Removed) != 1 || result.Removed[0] != "a.txt" {
		t.Fatalf("UninstallContext() Removed = %v, want [a.txt]", result.Removed)
	}
	if _, statErr := os.Stat(filepath.Join(root, "a.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a.txt still exists after uninstall: %v", statErr)
	}
	if _, err := setup.LoadOwnershipManifest(root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("LoadOwnershipManifest() error = %v, want the manifest gone once every entry is removed", err)
	}
}

func TestUninstallContextNothingInstalled(t *testing.T) {
	root := t.TempDir()
	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil {
		t.Fatalf("UninstallContext() on an empty root error = %v", err)
	}
	if len(result.Removed) != 0 || len(result.Preserved) != 0 {
		t.Errorf("UninstallContext() on an empty root = %+v, want nothing removed or preserved", result)
	}
}

func TestUninstallContextRequiresAtLeastOneTarget(t *testing.T) {
	if _, err := setup.UninstallContext(context.Background(), t.TempDir()); err == nil {
		t.Fatal("UninstallContext() with no targets error = nil, want an error")
	}
}

func TestUninstallContextRequiresRootDir(t *testing.T) {
	if _, err := setup.UninstallContext(context.Background(), "", setup.TargetOpenCode); err == nil {
		t.Fatal("UninstallContext() with an empty root error = nil, want an error")
	}
}

func TestPreviewUninstallDoesNotTouchDisk(t *testing.T) {
	root := t.TempDir()
	plans := simplePlan("hello")
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}

	preview, err := setup.PreviewUninstall(root, setup.TargetOpenCode)
	if err != nil {
		t.Fatalf("PreviewUninstall() error = %v", err)
	}
	if len(preview.Removed) != 1 || preview.Removed[0] != "a.txt" {
		t.Fatalf("PreviewUninstall() Removed = %v, want [a.txt]", preview.Removed)
	}
	if _, statErr := os.Stat(filepath.Join(root, "a.txt")); statErr != nil {
		t.Errorf("PreviewUninstall() must not remove a.txt from disk, stat error = %v", statErr)
	}
	if _, err := setup.LoadOwnershipManifest(root); err != nil {
		t.Errorf("PreviewUninstall() must not touch the manifest, load error = %v", err)
	}
}

func TestUninstallContextPreservesUserEditedFile(t *testing.T) {
	root := t.TempDir()
	plans := simplePlan("hello")
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("user edited this"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil {
		t.Fatalf("UninstallContext() error = %v", err)
	}
	if len(result.Preserved) != 1 || result.Preserved[0] != "a.txt" {
		t.Fatalf("UninstallContext() Preserved = %v, want [a.txt] since the file was edited", result.Preserved)
	}
	content, err := os.ReadFile(filepath.Join(root, "a.txt"))
	if err != nil || string(content) != "user edited this" {
		t.Errorf("edited a.txt content = %q, %v, want it preserved unchanged", content, err)
	}
}

func TestDetectConflictsPreExistingUnmanagedFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("already here"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	plans := simplePlan("hello")

	conflicts, err := setup.DetectConflicts(root, plans)
	if err != nil {
		t.Fatalf("DetectConflicts() error = %v", err)
	}
	if len(conflicts) != 1 {
		t.Fatalf("DetectConflicts() = %+v, want exactly one conflict for the pre-existing file", conflicts)
	}
	if conflicts[0].Reason != "pre-existing" {
		t.Errorf("conflict.Reason = %q, want %q", conflicts[0].Reason, "pre-existing")
	}
	if conflicts[0].Impact != setup.ImpactUncertain {
		t.Errorf("conflict.Impact = %q, want %q", conflicts[0].Impact, setup.ImpactUncertain)
	}
	if conflicts[0].Accepted {
		t.Error("conflict.Accepted = true, want false: nothing was recorded as accepted yet")
	}
}

func TestDetectConflictsNoConflictWhenContentMatches(t *testing.T) {
	root := t.TempDir()
	plans := simplePlan("hello")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	conflicts, err := setup.DetectConflicts(root, plans)
	if err != nil {
		t.Fatalf("DetectConflicts() error = %v", err)
	}
	if len(conflicts) != 0 {
		t.Errorf("DetectConflicts() = %+v, want none when the pre-existing content already matches", conflicts)
	}
}

func TestUninstallContextKeepsSharedFileWhileOtherOwnerRemains(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "shared.txt"), []byte("shared content"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	manifest := setup.NewOwnershipManifest()
	entry, err := setup.NewOwnershipEntry("shared.txt", []byte("shared content"), 0o644, false, "", "", setup.TargetOpenCode, setup.TargetSkills)
	if err != nil {
		t.Fatalf("NewOwnershipEntry() error = %v", err)
	}
	if err := manifest.Add(entry); err != nil {
		t.Fatalf("manifest.Add() error = %v", err)
	}
	if err := manifest.Save(root); err != nil {
		t.Fatalf("manifest.Save() error = %v", err)
	}

	result, err := setup.UninstallContext(context.Background(), root, setup.TargetSkills)
	if err != nil {
		t.Fatalf("UninstallContext(TargetSkills) error = %v", err)
	}
	if len(result.Removed) != 0 {
		t.Errorf("UninstallContext(TargetSkills) Removed = %v, want none: OpenCode still owns the file", result.Removed)
	}
	if _, statErr := os.Stat(filepath.Join(root, "shared.txt")); statErr != nil {
		t.Errorf("shared.txt missing after a partial uninstall: %v", statErr)
	}
	reloaded, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatalf("LoadOwnershipManifest() error = %v", err)
	}
	if len(reloaded.Entries["shared.txt"].Targets) != 2 {
		t.Errorf("shared.txt targets = %v, want both owners still recorded", reloaded.Entries["shared.txt"].Targets)
	}
}

func TestUninstallContextRestoresPreExistingTakenOverFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("original user content"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	// Takt takes over the pre-existing file: it backs up the original
	// content before overwriting it with the deployed artifact.
	if _, err := setup.ApplyContext(context.Background(), root, simplePlan("hello"), setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	content, err := os.ReadFile(filepath.Join(root, "a.txt"))
	if err != nil || string(content) != "hello" {
		t.Fatalf("a.txt content after takeover = %q, %v, want %q", content, err, "hello")
	}

	// Uninstalling an unedited takeover restores the original content.
	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil {
		t.Fatalf("UninstallContext() error = %v", err)
	}
	if len(result.Restored) != 1 || result.Restored[0] != "a.txt" {
		t.Fatalf("UninstallContext() Restored = %v, want [a.txt]", result.Restored)
	}
	restored, err := os.ReadFile(filepath.Join(root, "a.txt"))
	if err != nil || string(restored) != "original user content" {
		t.Errorf("a.txt content after uninstall = %q, %v, want the original pre-existing content", restored, err)
	}
}

func TestPreviewUninstallReportsRestorableForPreExistingFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("original user content"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := setup.ApplyContext(context.Background(), root, simplePlan("hello"), setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}

	preview, err := setup.PreviewUninstall(root, setup.TargetOpenCode)
	if err != nil {
		t.Fatalf("PreviewUninstall() error = %v", err)
	}
	if len(preview.Restored) != 1 || preview.Restored[0] != "a.txt" {
		t.Fatalf("PreviewUninstall() Restored = %v, want [a.txt]", preview.Restored)
	}
	if content, statErr := os.ReadFile(filepath.Join(root, "a.txt")); statErr != nil || string(content) != "hello" {
		t.Errorf("PreviewUninstall() must not touch disk; a.txt = %q, %v", content, statErr)
	}
}

func TestDetectConflictsUserEditedManagedFile(t *testing.T) {
	root := t.TempDir()
	plans := simplePlan("hello")
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	conflicts, err := setup.DetectConflicts(root, plans)
	if err != nil {
		t.Fatalf("DetectConflicts() error = %v", err)
	}
	if len(conflicts) != 1 || conflicts[0].Reason != "user-edited" {
		t.Fatalf("DetectConflicts() = %+v, want one user-edited conflict", conflicts)
	}
}

// TestTakeoverNeverFollowsPlantedSymlinks checks that a symlink planted at an
// artifact or at its backup path neither copies an outside file into the
// backups nor redirects the backup write outside the root.
func TestTakeoverNeverFollowsPlantedSymlinks(t *testing.T) {
	plans := simplePlan("takt")
	backup := func(root, name string) string { return filepath.Join(root, setup.BackupDir, name) }
	suffixed := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return "a.txt." + hex.EncodeToString(sum[:])[:8]
	}
	t.Run("artifact links outside", func(t *testing.T) {
		root, outside := t.TempDir(), filepath.Join(t.TempDir(), "secret")
		writeTestFile(t, outside, "private", 0o644)
		if err := os.Symlink(outside, filepath.Join(root, "a.txt")); err != nil {
			t.Fatal(err)
		}
		if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err == nil {
			t.Fatal("deploy over a symlinked artifact succeeded")
		}
		if _, err := os.Lstat(backup(root, "a.txt")); !os.IsNotExist(err) {
			t.Fatalf("outside content was copied into the backups: %v", err)
		}
	})
	t.Run("backup path links outside", func(t *testing.T) {
		root, outside := t.TempDir(), filepath.Join(t.TempDir(), "victim")
		writeTestFile(t, outside, "untouched", 0o644)
		writeTestFile(t, filepath.Join(root, "a.txt"), "original", 0o644)
		if err := os.MkdirAll(filepath.Join(root, setup.BackupDir), 0o755); err != nil {
			t.Fatal(err)
		}
		// Both the backup path and its collision suffix lead outside.
		for _, name := range []string{"a.txt", suffixed("original")} {
			if err := os.Symlink(outside, backup(root, name)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
			t.Fatal(err)
		}
		if got := readTestFile(t, outside); got != "untouched" {
			t.Fatal("the backup was written through the planted symlink")
		}
	})
	t.Run("other backup at the collision suffix is kept", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "a.txt"), "original", 0o644)
		writeTestFile(t, backup(root, "a.txt"), "first", 0o644)
		writeTestFile(t, backup(root, suffixed("original")), "second", 0o644)
		if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err == nil {
			t.Fatal("deploy replaced an existing backup")
		}
		if got := readTestFile(t, backup(root, suffixed("original"))); got != "second" {
			t.Fatalf("existing backup = %q; want it kept", got)
		}
	})
	t.Run("owner-only original keeps its mode", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "a.txt"), "original", 0o600)
		if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(backup(root, "a.txt"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("backup mode = %v, %v; want 0600", info, err)
		}
	})
	t.Run("edited managed file keeps its current mode", func(t *testing.T) {
		root := t.TempDir()
		if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(root, "a.txt"), "private edit", 0o600)
		if _, err := setup.ApplyContext(context.Background(), root, simplePlan("takt v2"), setup.ProviderRuntime{}); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(backup(root, "a.txt"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("backup mode = %v, %v; want 0600", info, err)
		}
	})
}

// writeTestFile writes content at path with mode, creating parents and
// applying the mode regardless of the umask or an earlier file.
func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestApplyRejectsUnreadableOrInvalidArtifacts(t *testing.T) {
	apply := func(root, content string) error {
		_, err := setup.ApplyContext(context.Background(), root, simplePlan(content), setup.ProviderRuntime{})
		return err
	}
	t.Run("directory in place of a file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "a.txt"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := apply(root, "a"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("directory in place of a managed file", func(t *testing.T) {
		root := t.TempDir()
		if err := apply(root, "a"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(root, "a.txt"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := apply(root, "a"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("empty artifact content", func(t *testing.T) {
		if err := apply(t.TempDir(), ""); err == nil || !strings.Contains(err.Error(), "requires managed content") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("corrupt manifest", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, setup.OwnershipManifestFilename), "{", 0o644)
		if err := apply(root, "a"); err == nil {
			t.Error("corrupt manifest was accepted")
		}
	})
}

func TestReleasePathsHandsBackFilesLikeUninstall(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// taken.txt predates Takt; created.txt, edited.txt and kept.txt do not.
	write("taken.txt", "the user's original")
	plans := []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{"created.txt", "edited.txt", "kept.txt", "taken.txt"},
		Artifacts: []setup.Artifact{
			{Path: "created.txt", Content: []byte("takt")},
			{Path: "edited.txt", Content: []byte("takt")},
			{Path: "kept.txt", Content: []byte("takt")},
			{Path: "taken.txt", Content: []byte("takt")},
		},
	}}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatal(err)
	}
	write("edited.txt", "user edit")

	result, err := setup.ReleasePaths(context.Background(), root, "created.txt", "edited.txt", "taken.txt", "taken.txt", "never-managed.txt")
	if err != nil {
		t.Fatalf("ReleasePaths() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "created.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("created.txt stat = %v, want removed", err)
	}
	if got := read("taken.txt"); got != "the user's original" {
		t.Errorf("taken.txt = %q, want the pre-Takt original restored", got)
	}
	if got := read("edited.txt"); got != "user edit" {
		t.Errorf("edited.txt = %q, want the user's edit kept", got)
	}
	if strings.Join(result.Removed, ",") != "created.txt" || strings.Join(result.Restored, ",") != "taken.txt" || strings.Join(result.Preserved, ",") != "edited.txt" {
		t.Errorf("result = %+v, want created.txt removed, taken.txt restored, edited.txt preserved", result)
	}
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]bool{"created.txt": false, "taken.txt": false, "edited.txt": true, "kept.txt": true} {
		if _, owned := manifest.Entries[rel]; owned != want {
			t.Errorf("manifest records %s = %v, want %v", rel, owned, want)
		}
	}
	if got := read("kept.txt"); got != "takt" {
		t.Errorf("kept.txt = %q, want a path outside the release untouched", got)
	}
}
