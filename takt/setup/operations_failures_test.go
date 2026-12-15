package setup_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
)

func TestApplyContextRejectsEmptyPlans(t *testing.T) {
	if _, err := setup.ApplyContext(context.Background(), t.TempDir(), nil, setup.ProviderRuntime{}); err == nil || !strings.Contains(err.Error(), "at least one target plan") {
		t.Fatalf("error = %v", err)
	}
}

func TestApplyContextFailsWhenExistingConfigIsUnreadable(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "cfg.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := setup.ApplyContext(context.Background(), root, opsPlan("opencode", map[string]string{"cfg.json": "{}"}), setup.ProviderRuntime{})
	if err == nil || !strings.Contains(err.Error(), "cfg.json") {
		t.Fatalf("error = %v", err)
	}
}

func TestApplyContextFailsWhenManifestCannotBeSaved(t *testing.T) {
	root := t.TempDir()
	progress := func(event setup.DeploymentProgress) {
		if event.Stage == "applied" {
			// Obstruct the manifest destination with a non-empty directory after files commit so Save fails.
			if err := os.MkdirAll(filepath.Join(root, setup.OwnershipManifestFilename, "keep"), 0o755); err != nil {
				t.Errorf("plant manifest obstruction: %v", err)
			}
		}
	}
	_, err := setup.ApplyContextProgress(context.Background(), root, opsPlan("opencode", map[string]string{"a.txt": "a"}), setup.ProviderRuntime{}, progress)
	if err == nil || !strings.Contains(err.Error(), "ownership manifest") {
		t.Fatalf("error = %v", err)
	}
}

func TestApplyContextFailsOnUninspectableArtifactPath(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("n", opsNameTooLongLength)
	_, err := setup.ApplyContext(context.Background(), root, opsPlan("opencode", map[string]string{long: "a"}), setup.ProviderRuntime{})
	if err == nil || !strings.Contains(err.Error(), "inspect managed file") {
		t.Fatalf("error = %v", err)
	}
}

func TestTakeoverBackupFailures(t *testing.T) {
	plans := opsPlan("opencode", map[string]string{"a.txt": "takt"})
	tests := []struct {
		name    string
		prepare func(t *testing.T, root, outside string)
		wantErr string
	}{
		{"backup dir is a symlink out of the root", func(t *testing.T, root, outside string) {
			if err := os.Symlink(outside, filepath.Join(root, setup.BackupDir)); err != nil {
				t.Fatal(err)
			}
		}, "stage backup"},
		{"backup dir is a regular file", func(t *testing.T, root, _ string) {
			opsWriteFile(t, filepath.Join(root, setup.BackupDir), "in the way")
		}, "stage backup"},
		{"backup target and its suffixed copy are directories", func(t *testing.T, root, _ string) {
			for _, name := range []string{"a.txt", "a.txt." + opsSHA256([]byte("original"))[:8]} {
				if err := os.MkdirAll(filepath.Join(root, setup.BackupDir, name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}, "write backup"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			opsWriteFile(t, filepath.Join(root, "a.txt"), "original")
			tt.prepare(t, root, t.TempDir())
			_, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
			}
			if readString(t, filepath.Join(root, "a.txt")) != "original" {
				t.Error("file was overwritten although its backup failed")
			}
		})
	}
}

func TestSyncPreserveListAndNewArtifacts(t *testing.T) {
	root := t.TempDir()
	mustApply(t, root, opsPlan("opencode", map[string]string{"old.txt": "v1"}))

	result, err := setup.SyncContextProgress(context.Background(), root,
		opsPlan("opencode", map[string]string{"old.txt": "v2", "fresh.txt": "n", "held.txt": "h"}), setup.ProviderRuntime{}, nil, "held.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Changed, []string{"fresh.txt", "old.txt"}) || !slices.Contains(result.Unchanged, "held.txt") {
		t.Errorf("result = %+v", result)
	}
	if _, err := os.Stat(filepath.Join(root, "held.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("preserved path was written: %v", err)
	}
}

func TestDetectConflictsSkipsUneditedManagedFile(t *testing.T) {
	root := t.TempDir()
	mustApply(t, root, opsPlan("opencode", map[string]string{"a.txt": "v1"}))
	conflicts, err := setup.DetectConflicts(root, opsPlan("opencode", map[string]string{"a.txt": "v2"}))
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("conflicts = %+v, err = %v; want none for an unedited managed file", conflicts, err)
	}
}

func TestUninstallPreservesEditedPreExistingFileWithoutRestore(t *testing.T) {
	root := t.TempDir()
	opsWriteFile(t, filepath.Join(root, "a.txt"), "original")
	mustApply(t, root, opsPlan("opencode", map[string]string{"a.txt": "takt"}))
	opsWriteFile(t, filepath.Join(root, "a.txt"), "user edit")

	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Preserved, []string{"a.txt"}) || len(result.Restored) != 0 {
		t.Errorf("result = %+v", result)
	}
	if readString(t, filepath.Join(root, "a.txt")) != "user edit" {
		t.Error("edited file was replaced")
	}
}

func TestUninstallAndPreviewFailWhenManagedPathBecameADirectory(t *testing.T) {
	root := t.TempDir()
	mustApply(t, root, opsPlan("opencode", map[string]string{"a.txt": "a"}))
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "a.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.PreviewUninstall(root, setup.TargetOpenCode); err == nil || !strings.Contains(err.Error(), "inspect managed file") {
		t.Errorf("preview error = %v", err)
	}
	if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err == nil || !strings.Contains(err.Error(), "inspect managed file") {
		t.Errorf("uninstall error = %v", err)
	}
	if _, err := setup.LoadOwnershipManifest(root); err != nil {
		t.Errorf("manifest lost after failed uninstall: %v", err)
	}
}

func TestUninstallFailsWhenAFileCannotBeStaged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	root := t.TempDir()
	mustApply(t, root, opsPlan("opencode", map[string]string{"sub/a.txt": "a"}))
	subDir := filepath.Join(root, "sub")
	if err := os.Chmod(subDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(subDir, 0o755) })

	_, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err == nil || !strings.Contains(err.Error(), "stage managed file") {
		t.Fatalf("error = %v", err)
	}
	if readString(t, filepath.Join(root, "sub", "a.txt")) != "a" {
		t.Error("managed file was touched")
	}
}

func TestPartialUninstallFailsWhenManifestCannotBeSaved(t *testing.T) {
	root := t.TempDir()
	plans := append(
		opsPlan("opencode", map[string]string{"a.txt": "a"}),
		opsPlan("skills", map[string]string{"skill.md": "s"})...,
	)
	mustApply(t, root, plans)

	// Obstruct the manifest path after UninstallContext loads it into memory, so
	// removing a.txt succeeds and rewriting the remaining skills entry fails.
	ctx := &hookOnCheckContext{
		Context: context.Background(),
		trigger: 0,
		onCheck: func() {
			manifestPath := filepath.Join(root, setup.OwnershipManifestFilename)
			if err := os.Remove(manifestPath); err != nil {
				t.Errorf("remove manifest: %v", err)
			}
			if err := os.MkdirAll(filepath.Join(manifestPath, "keep"), 0o755); err != nil {
				t.Errorf("obstruct manifest: %v", err)
			}
		},
	}

	// The skills entry stays owned, so the manifest must be rewritten, and that write fails.
	if _, err := setup.UninstallContext(ctx, root, setup.TargetOpenCode); err == nil || !strings.Contains(err.Error(), "ownership manifest") {
		t.Fatalf("error = %v", err)
	}
	if readString(t, filepath.Join(root, "a.txt")) != "a" {
		t.Error("a removal the unsaved manifest still records was not rolled back")
	}
}

func TestApplyModelOverrideChangeRejectsUnknownInstalledComponent(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	request.Components = []string{"no-such-component"}
	if err := setup.RecordInstallation(root, request); err != nil {
		t.Fatal(err)
	}
	_, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"takt-dev": {Model: "provider/model"}}, setup.ProviderRuntime{})
	if err == nil || !strings.Contains(err.Error(), "unknown component") {
		t.Fatalf("error = %v", err)
	}
}

func TestUninstallRollbackKeepsASaveThatLandedOnAReleasedConfig(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.json", "b.json"} {
		opsWriteFile(t, filepath.Join(root, name), `{"mine":1}`)
	}
	mustApply(t, root, opsPlan("opencode", map[string]string{"a.json": `{"takt":1}`, "b.json": `{"takt":1}`}))
	for _, name := range []string{"a.json", "b.json"} {
		opsWriteFile(t, filepath.Join(root, name), `{"mine":2,"takt":1}`)
	}
	// Make b.json's backup unreadable as a file so releasing b.json fails after
	// a.json has already been released and placed read-only.
	bBackup := filepath.Join(root, setup.BackupDir, "b.json")
	if err := os.Remove(bBackup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(bBackup, 0o755); err != nil {
		t.Fatal(err)
	}

	// Context checks: 0=plan(a.json), 1=plan(b.json), 2=release(a.json), 3=release(b.json).
	// On check 3, a.json is released and placed read-only; atomic rename still lands a save on it.
	ctx := &hookOnCheckContext{
		Context: context.Background(),
		trigger: 3,
		onCheck: func() {
			tmp, err := os.CreateTemp(root, "save-*")
			if err != nil {
				t.Errorf("create temp save: %v", err)
				return
			}
			tmpPath := tmp.Name()
			if _, err := tmp.WriteString(`{"other":1}`); err != nil {
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
				t.Errorf("write temp save: %v", err)
				return
			}
			if err := tmp.Close(); err != nil {
				_ = os.Remove(tmpPath)
				t.Errorf("close temp save: %v", err)
				return
			}
			if err := os.Rename(tmpPath, filepath.Join(root, "a.json")); err != nil {
				_ = os.Remove(tmpPath)
				t.Errorf("rename save onto released config: %v", err)
			}
		},
	}
	_, err := setup.UninstallContext(ctx, root, setup.TargetOpenCode)
	if err == nil || !strings.Contains(err.Error(), "is kept at") {
		t.Fatalf("error = %v, want the original that could not go back named", err)
	}
	if got := readString(t, filepath.Join(root, "a.json")); got != `{"other":1}` {
		t.Errorf("a.json = %s, want the save made during the uninstall", got)
	}
	recovery, _ := filepath.Glob(filepath.Join(root, ".takt-uninstall-staging*", "*", "a.json"))
	if !slices.ContainsFunc(recovery, func(path string) bool { return readString(t, path) == `{"mine":2,"takt":1}` }) {
		t.Fatalf("recovery copies = %v, want a.json's original among them", recovery)
	}

	if err := os.Remove(bBackup); err != nil {
		t.Fatal(err)
	}
	opsWriteFile(t, bBackup, `{"mine":1}`)
	if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err != nil {
		t.Fatalf("retry error = %v", err)
	}
	for _, path := range recovery {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("recovery copy %s lost on retry: %v", path, err)
		}
	}
}
