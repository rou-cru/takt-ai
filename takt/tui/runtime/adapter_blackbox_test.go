package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// installedRoot installs a real root with the fake opencode and codegraph
// binaries TestMain puts on PATH, so previews that shell out to them run
// against a deterministic fake tool instead of a real one, and returns the
// root plus the components installed.
func installedRoot(t *testing.T) (string, []string) {
	t.Helper()
	root := t.TempDir()
	components, err := setup.AllComponents()
	if err != nil {
		t.Fatalf("AllComponents() error = %v", err)
	}
	names := make([]string, len(components))
	for i, c := range components {
		names[i] = string(c)
	}
	request := setuputil.TestPlanRequest()
	request.Components = names
	if _, err := (lifecycle.Runtime{Model: testutil.FakeModel(t)}).Run(context.Background(), "install", root, request); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	return root, names
}

// nonJSONPlannedPath selects a non-mergeable artifact from the path-sorted
// install plan of components. The ownership manifest also lists runtime
// binaries, which drift and preview never compare, so picking from it by map
// order made the edit-detection tests fail whenever a binary came first.
func nonJSONPlannedPath(t *testing.T, components []string) string {
	t.Helper()
	request := setuputil.TestPlanRequest()
	request.Components = components
	plans := setuputil.TargetPlans(t, request)
	for _, plan := range plans {
		for _, artifact := range plan.Artifacts {
			if !strings.HasSuffix(artifact.Path, ".json") {
				return artifact.Path
			}
		}
	}
	t.Fatal("no non-JSON artifact found in the install plan")
	return ""
}

func TestPreviewPlanOnFreshInstallHasNothingToChange(t *testing.T) {
	root, components := installedRoot(t)

	plan, err := runtime.PreviewPlan(t.Context(), runtime.PreviewRequest{Action: runtime.ActionInstall, RootDir: root, Components: components})
	if err != nil {
		t.Fatalf("PreviewPlan() error = %v", err)
	}
	if len(plan.Add) != 0 || len(plan.Modify) != 0 {
		t.Errorf("PreviewPlan() on an unchanged install = %+v, want no Add/Modify", plan)
	}
	if len(plan.Plans) == 0 {
		t.Error("PreviewPlan() returned no plans for a fully-selected install")
	}
}

func TestPreviewPlanReportsModifiedFile(t *testing.T) {
	root, components := installedRoot(t)
	edited := nonJSONPlannedPath(t, components)
	full := filepath.Join(root, filepath.FromSlash(edited))
	content, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if err := os.WriteFile(full, append(content, []byte("\n# tampered\n")...), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	plan, err := runtime.PreviewPlan(t.Context(), runtime.PreviewRequest{Action: runtime.ActionInstall, RootDir: root, Components: components})
	if err != nil {
		t.Fatalf("PreviewPlan() error = %v", err)
	}
	found := false
	for _, path := range plan.Modify {
		if path == edited {
			found = true
		}
	}
	if !found {
		t.Errorf("PreviewPlan().Modify = %v, want it to include the tampered path %q", plan.Modify, edited)
	}
}

func TestOpenCodeModels(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFakeTool(t, dir, "opencode", string(testutil.FakeOpenCodeScript()))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	models, err := runtime.OpenCodeModels(context.Background())
	if err != nil {
		t.Fatalf("OpenCodeModels() error = %v", err)
	}
	if models == nil {
		t.Error("OpenCodeModels() = nil, want a non-nil (possibly empty) slice")
	}
}
