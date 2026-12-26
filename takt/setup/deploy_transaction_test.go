package setup_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

const (
	// abortTrigger sorts after every path the tests deploy, so it is committed last.
	abortTrigger = "zz.txt"
	userEdit     = "user edit"
)

// skipIfRoot skips permission-based tests: root ignores mode bits.
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
}

// deployAbortedAfter deploys artifacts plus a final new abortTrigger artifact.
// Once applied is installed, interfere runs and then the user creates
// abortTrigger, so the commit stops on the concurrent edit and rolls back.
func deployAbortedAfter(t *testing.T, root string, artifacts []setup.Artifact, applied string, interfere func()) error {
	t.Helper()
	artifacts = append(artifacts, setup.Artifact{Path: abortTrigger, Content: []byte("Z")})
	managed := make([]string, 0, len(artifacts))
	for _, artifact := range artifacts {
		managed = append(managed, artifact.Path)
	}
	progress := func(event setup.DeploymentProgress) {
		if event.Message == texts.PhaseApplyingFiles && event.Path == applied {
			interfere()
			mustWriteFile(t, filepath.Join(root, abortTrigger), userEdit)
		}
	}
	_, err := setup.DeployContextProgress(context.Background(), root, managed, artifacts, progress)
	return err
}

// stagedTemps lists the deployment temporaries directly under dir.
func stagedTemps(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".takt-setup-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestDeployCancelledBeforeCommitAppliesNothing(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := setup.DeployContextProgress(ctx, root, []string{"new/a.txt", "b.txt"}, []setup.Artifact{
		{Path: "new/a.txt", Content: []byte("a")},
		{Path: "b.txt", Content: []byte("b")},
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if !slices.Equal(result.NotApplied, []string{"b.txt", "new/a.txt"}) || len(result.Changed) != 0 {
		t.Fatalf("result = %+v, want everything not applied", result)
	}
	if _, statErr := os.Stat(filepath.Join(root, "new")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("created directory survived cancellation: %v", statErr)
	}
	assertNoStagedFiles(t, root)
}

func TestDeployCancelledMidCommitKeepsInstalledFiles(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel as soon as the first artifact is reported applied.
	progress := func(event setup.DeploymentProgress) {
		if event.Message == texts.PhaseApplyingFiles {
			cancel()
		}
	}

	result, err := setup.DeployContextProgress(ctx, root, []string{"a.txt", "b.txt"}, []setup.Artifact{
		{Path: "a.txt", Content: []byte("a")},
		{Path: "b.txt", Content: []byte("b")},
	}, progress)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if !slices.Equal(result.Changed, []string{"a.txt"}) || !slices.Equal(result.NotApplied, []string{"b.txt"}) {
		t.Fatalf("result = %+v, want a.txt changed and b.txt not applied", result)
	}
	if got, readErr := os.ReadFile(filepath.Join(root, "a.txt")); readErr != nil || string(got) != "a" {
		t.Errorf("installed a.txt = %q, %v", got, readErr)
	}
	assertNoStagedFiles(t, root)
}

func TestDeployReportsTemporaryCleanupFailureAfterCommit(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "a.txt")
	mustWriteFile(t, target, "old")
	// After the install, swap the leftover backup temp for a non-empty
	// directory so removing it fails.
	progress := func(event setup.DeploymentProgress) {
		if event.Message != texts.PhaseApplyingFiles {
			return
		}
		for _, match := range stagedTemps(t, root) {
			if err := os.Remove(match); err != nil {
				t.Error(err)
			}
			mustWriteFile(t, filepath.Join(match, "child"), "x")
		}
	}

	_, err := setup.DeployContextProgress(context.Background(), root, []string{"a.txt"}, []setup.Artifact{{Path: "a.txt", Content: []byte("new")}}, progress)
	if err == nil || !strings.Contains(err.Error(), "temporary cleanup failed") {
		t.Fatalf("error = %v, want temporary cleanup failure", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "new" {
		t.Errorf("a.txt = %q, want committed content", got)
	}
}

func TestDeployStagingFailureInReadOnlyRootAborts(t *testing.T) {
	skipIfRoot(t)
	for name, artifactPath := range map[string]string{
		"file in root":       "a.txt",
		"file in new subdir": "sub/a.txt",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

			result, err := setup.DeployContextProgress(context.Background(), root, []string{artifactPath}, []setup.Artifact{{Path: artifactPath, Content: []byte("x")}}, nil)
			if err == nil || !strings.Contains(err.Error(), artifactPath) {
				t.Fatalf("error = %v, want failure naming %s", err, artifactPath)
			}
			if len(result.Changed) != 0 {
				t.Errorf("result = %+v, want nothing changed", result)
			}
		})
	}
}

func TestDeployRejectsUnreadableManagedFile(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	target := filepath.Join(root, "a.txt")
	mustWriteFile(t, target, "secret")
	if err := os.Chmod(target, 0); err != nil {
		t.Fatal(err)
	}
	_, err := setup.DeployContextProgress(context.Background(), root, []string{"a.txt"}, []setup.Artifact{{Path: "a.txt", Content: []byte("new")}}, nil)
	if err == nil || !strings.Contains(err.Error(), "read managed artifact") {
		t.Fatalf("error = %v, want read failure", err)
	}
}

func TestDeployFailsOnUninspectablePath(t *testing.T) {
	long := strings.Repeat("n", opsNameTooLongLength)
	_, err := setup.DeployContextProgress(context.Background(), t.TempDir(), []string{long}, []setup.Artifact{{Path: long, Content: []byte("x")}}, nil)
	if err == nil || !strings.Contains(err.Error(), "inspect deployment path") {
		t.Fatalf("error = %v, want path inspection failure", err)
	}
}

func TestDeployRefusesSymlinkedDestinations(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(root, "leaf")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"link/child", "leaf"} {
		_, err := setup.DeployContextProgress(context.Background(), root, []string{rel}, []setup.Artifact{{Path: rel, Content: []byte("x")}}, nil)
		if err == nil || !strings.Contains(err.Error(), "contains a symlink") {
			t.Errorf("DeployContextProgress(%q) error = %v, want symlink refusal", rel, err)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("deployment wrote through a symlink: %v, %v", entries, err)
	}
}

func TestRollbackReportsCreatedDirectoryThatCannotBeRemoved(t *testing.T) {
	root := t.TempDir()
	err := deployAbortedAfter(t, root, []setup.Artifact{{Path: "x/y/a.txt", Content: []byte("a")}}, "x/y/a.txt", func() {
		mustWriteFile(t, filepath.Join(root, "x", "y", "keep"), "user file")
	})
	if err == nil || !strings.Contains(err.Error(), abortTrigger) || !strings.Contains(err.Error(), "rollback failed") || !strings.Contains(err.Error(), "remove created directory") {
		t.Fatalf("error = %v, want the concurrent edit plus a created-directory rollback failure", err)
	}
	if got, readErr := os.ReadFile(filepath.Join(root, "x", "y", "keep")); readErr != nil || string(got) != "user file" {
		t.Errorf("keep = %q, %v, want the user file kept", got, readErr)
	}
}

func TestRollbackReportsParentSyncFailureOfRemovedDirectory(t *testing.T) {
	root := t.TempDir()
	err := deployAbortedAfter(t, root, []setup.Artifact{{Path: "x/y/a.txt", Content: []byte("a")}}, "x/y/a.txt", func() {
		if err := os.RemoveAll(filepath.Join(root, "x")); err != nil {
			t.Fatal(err)
		}
	})
	if err == nil || !strings.Contains(err.Error(), abortTrigger) || !strings.Contains(err.Error(), "sync parent of removed directory") {
		t.Fatalf("error = %v, want the concurrent edit plus a parent sync failure", err)
	}
}

func TestRollbackRestoreFailures(t *testing.T) {
	updated := func(path string) []setup.Artifact { return []setup.Artifact{{Path: path, Content: []byte("new")}} }
	// replaceWithDirectory swaps the installed file for a non-empty directory.
	replaceWithDirectory := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		mustWriteFile(t, filepath.Join(path, "child"), "x")
	}

	t.Run("missing backup fails retry", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "a.txt"), "old")
		err := deployAbortedAfter(t, root, updated("a.txt"), "a.txt", func() {
			for _, backup := range stagedTemps(t, root) {
				if err := os.Remove(backup); err != nil {
					t.Fatal(err)
				}
			}
		})
		if err == nil || !strings.Contains(err.Error(), "restore managed artifact") || !strings.Contains(err.Error(), "retry restore") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("destination that cannot be removed", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "a.txt"), "old")
		err := deployAbortedAfter(t, root, updated("a.txt"), "a.txt", func() { replaceWithDirectory(t, filepath.Join(root, "a.txt")) })
		if err == nil || !strings.Contains(err.Error(), "remove installed file") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("new file already gone", func(t *testing.T) {
		root := t.TempDir()
		err := deployAbortedAfter(t, root, updated("a.txt"), "a.txt", func() {
			if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
				t.Fatal(err)
			}
		})
		if err == nil || !strings.Contains(err.Error(), abortTrigger) || strings.Contains(err.Error(), "rollback failed") {
			t.Fatalf("error = %v, want the concurrent edit alone", err)
		}
	})
	t.Run("new file removal fails", func(t *testing.T) {
		root := t.TempDir()
		err := deployAbortedAfter(t, root, updated("a.txt"), "a.txt", func() { replaceWithDirectory(t, filepath.Join(root, "a.txt")) })
		if err == nil || !strings.Contains(err.Error(), "remove new managed artifact") {
			t.Fatalf("error = %v", err)
		}
	})
}
