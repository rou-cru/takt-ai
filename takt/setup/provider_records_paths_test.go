package setup_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/setup"
)

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertNoStagedFiles(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && path != root && strings.HasPrefix(entry.Name(), ".takt-setup-") {
			t.Errorf("staged file remains: %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestManifestSaveFailures(t *testing.T) {
	manifest := setup.NewOwnershipManifest()
	if err := manifest.Save(" "); err == nil {
		t.Error("blank root saved")
	}
	blocked := t.TempDir()
	mustWriteFile(t, filepath.Join(blocked, "blocker"), "file")
	if err := manifest.Save(filepath.Join(blocked, "blocker", "sub")); err == nil {
		t.Error("save beneath a regular file succeeded")
	}
	t.Run("staging in read-only root", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("permission checks do not apply to root")
		}
		root := t.TempDir()
		if err := os.Chmod(root, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
		if err := manifest.Save(root); err == nil {
			t.Error("save into read-only root succeeded")
		}
	})
	t.Run("rename failure removes the staged file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, setup.OwnershipManifestFilename), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := manifest.Save(root); err == nil {
			t.Fatal("save over a directory succeeded")
		}
		assertNoStagedFiles(t, root)
	})
}

func conflictsByPath(t *testing.T, root string, plans []setup.TargetPlan) map[string]setup.ConflictEntry {
	t.Helper()
	conflicts, err := setup.DetectConflicts(root, plans)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]setup.ConflictEntry{}
	for _, conflict := range conflicts {
		byPath[conflict.Path] = conflict
	}
	return byPath
}

func TestRiskAcceptanceIsUpsertedAndSurvivesCorruption(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "a.txt"), "kept a")
	mustWriteFile(t, filepath.Join(root, "b.txt"), "kept b")
	plans := []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{"a.txt", "b.txt"},
		Artifacts:    []setup.Artifact{{Path: "a.txt", Content: []byte("new a")}, {Path: "b.txt", Content: []byte("new b")}},
	}}
	conflicts := conflictsByPath(t, root, plans)
	accept := func(path string) setup.RiskAcceptance {
		return setup.RiskAcceptance{Path: path, SHA256: conflicts[path].SHA256, Impact: conflicts[path].Impact}
	}
	if err := setup.RecordRiskAcceptances(root, []setup.RiskAcceptance{accept("a.txt")}); err != nil {
		t.Fatal(err)
	}
	if err := setup.RecordRiskAcceptances(root, []setup.RiskAcceptance{accept("b.txt")}); err != nil {
		t.Fatal(err)
	}
	got := conflictsByPath(t, root, plans)
	if !got["a.txt"].Accepted || !got["b.txt"].Accepted {
		t.Fatalf("accepted = a:%v b:%v, want a kept after recording b", got["a.txt"].Accepted, got["b.txt"].Accepted)
	}

	stale := accept("b.txt")
	stale.SHA256 = "stale"
	if err := setup.RecordRiskAcceptances(root, []setup.RiskAcceptance{stale}); err != nil {
		t.Fatal(err)
	}
	got = conflictsByPath(t, root, plans)
	if got["b.txt"].Accepted || !got["a.txt"].Accepted {
		t.Errorf("accepted = a:%v b:%v, want b replaced and a kept", got["a.txt"].Accepted, got["b.txt"].Accepted)
	}

	mustWriteFile(t, filepath.Join(root, setup.RiskAcceptanceFilename), "not json")
	for path, conflict := range conflictsByPath(t, root, plans) {
		if conflict.Accepted {
			t.Errorf("%s accepted from a corrupt record", path)
		}
	}
}

func TestRecordRiskAcceptancesWriteFailures(t *testing.T) {
	accepted := []setup.RiskAcceptance{{Path: "a"}}
	if err := setup.RecordRiskAcceptances(filepath.Join(t.TempDir(), "absent"), accepted); err == nil {
		t.Error("missing root recorded")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, setup.RiskAcceptanceFilename), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := setup.RecordRiskAcceptances(root, accepted); err == nil {
		t.Fatal("record over a directory succeeded")
	}
	assertNoStagedFiles(t, root)
}
