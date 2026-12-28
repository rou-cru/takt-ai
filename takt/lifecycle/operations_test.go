package lifecycle_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// installedRootWithEdit installs a real root and appends to one non-JSON
// planned artifact, returning the root and that artifact's path. The
// ownership manifest also lists runtime binaries, which drift and preview
// never compare, so the artifact comes from the install plan.
func installedRootWithEdit(t *testing.T) (root, edited string) {
	t.Helper()
	request := setuputil.TestPlanRequest()
	install := func(root string) error {
		_, err := installRuntime(t).Run(context.Background(), "install", root, request)
		return err
	}
	return testutil.InstalledRootWithEdit(t, install, func(string) string {
		var artifact string
		for _, plan := range setuputil.TargetPlans(t, request) {
			for _, planned := range plan.Artifacts {
				if !strings.HasSuffix(planned.Path, ".json") {
					artifact = planned.Path
				}
			}
		}
		if artifact == "" {
			t.Fatal("no non-JSON artifact found in the install plan")
		}
		return artifact
	})
}

func TestInstalledPreviewReportsEditedFile(t *testing.T) {
	root, edited := installedRootWithEdit(t)
	preview, err := lifecycle.InstalledPreview(root)
	if err != nil {
		t.Fatalf("InstalledPreview() error = %v", err)
	}
	if !slices.ContainsFunc(preview.Conflicts, func(c setup.ConflictEntry) bool { return c.Path == edited }) {
		t.Errorf("InstalledPreview().Conflicts = %+v, want the tampered path %q", preview.Conflicts, edited)
	}
}

func TestInstalledPreviewOfACleanInstallHasNoConflicts(t *testing.T) {
	root := t.TempDir()
	if _, err := installRuntime(t).Run(context.Background(), "install", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	preview, err := lifecycle.InstalledPreview(root)
	if err != nil || len(preview.Conflicts) != 0 {
		t.Fatalf("InstalledPreview() = %+v, %v; want no conflicts", preview.Conflicts, err)
	}
}

func TestPreviewUninstallListsWhatAnInstalledRootRemoves(t *testing.T) {
	root := t.TempDir()
	if _, err := installRuntime(t).Run(context.Background(), "install", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	result, err := lifecycle.PreviewUninstall(root)
	if err != nil || len(result.Removed) == 0 {
		t.Fatalf("PreviewUninstall() = %+v, %v; want something to remove", result, err)
	}
}

// A root without an ownership manifest manages nothing, so every config is the
// user's own; an invalid manifest is reported, never read as an empty one.
func TestConfigChangesDistinguishesMissingFromInvalidManifest(t *testing.T) {
	root := t.TempDir()
	configs, err := lifecycle.ConfigChanges(root, []string{"opencode.json", "a.txt"}, []string{"b.json"})
	if err != nil {
		t.Fatalf("ConfigChanges() error = %v", err)
	}
	want := []lifecycle.ConfigChange{{Path: "b.json", Merged: true}, {Path: "opencode.json", Merged: true}}
	if !slices.Equal(configs, want) {
		t.Fatalf("ConfigChanges() = %+v, want %+v", configs, want)
	}
	if err := os.WriteFile(filepath.Join(root, setup.OwnershipManifestFilename), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lifecycle.ConfigChanges(root, []string{"opencode.json"}, nil); err == nil {
		t.Fatal("ConfigChanges() with an invalid manifest succeeded, want its parse error")
	}
}
