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

func TestValidateComponentsRejectsBadNames(t *testing.T) {
	all, err := setup.AllComponents()
	if err != nil || len(all) == 0 {
		t.Fatalf("AllComponents() = %v, %v", all, err)
	}
	valid := string(all[0])
	tests := []struct {
		name    string
		input   []string
		wantErr string
	}{
		{"empty", []string{" "}, "component name is empty"},
		{"unknown", []string{"no-such-component"}, `unknown component "no-such-component"`},
		{"duplicate", []string{valid, valid}, "duplicate component"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := setup.ValidateComponents(tt.input); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ValidateComponents() error = %v, want containing %q", err, tt.wantErr)
			}
			if _, _, err := setup.ResolveComponents(tt.input); err == nil {
				t.Error("ResolveComponents accepted the same invalid input")
			}
			request := setup.PlanRequest{Components: tt.input}
			if _, _, err := setup.BuildTargetPlans(request); err == nil {
				t.Error("BuildTargetPlans accepted the same invalid input")
			}
		})
	}
}

func TestValidateComponentsFollowsCanonicalOrder(t *testing.T) {
	all, err := setup.AllComponents()
	if err != nil || len(all) < 2 {
		t.Skipf("need two selectable components, have %v (%v)", all, err)
	}
	got, err := setup.ValidateComponents([]string{string(all[1]), string(all[0])})
	if err != nil || !slices.Equal(got, all[:2]) {
		t.Fatalf("ValidateComponents() = %v, %v; want canonical order %v", got, err, all[:2])
	}
}

func TestApplyModelOverrideChangesPreservesExistingAndDoesNotMutateInput(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	request.OpenCodeModelOverrides = map[string]model.ModelAssignment{"analyst": {Model: "custom/a"}}
	plans, _, err := setup.BuildTargetPlans(request)
	if err != nil {
		t.Fatal(err)
	}
	mustApply(t, root, plans)
	if err := setup.SaveInstalledConfig(root, request); err != nil {
		t.Fatal(err)
	}

	changes := map[string]model.ModelAssignment{"architect": {Model: "custom/b"}}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, changes, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyModelOverrideChanges() error = %v", err)
	}
	if len(changes) != 1 || changes["architect"].Model != "custom/b" {
		t.Fatalf("caller changes map mutated: %v", changes)
	}
	loaded, err := setup.LoadInstalledConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.OpenCodeModelOverrides["analyst"].Model != "custom/a" || loaded.OpenCodeModelOverrides["architect"].Model != "custom/b" {
		t.Fatalf("overrides = %+v, want both analyst and architect", loaded.OpenCodeModelOverrides)
	}
}

func TestCorrectDriftContextRejectsEmptyPlansAndReportsCancellation(t *testing.T) {
	if _, err := setup.CorrectDriftContext(context.Background(), t.TempDir(), nil, nil, setup.ProviderRuntime{}); err == nil {
		t.Error("CorrectDriftContext without plans succeeded")
	}
	root := t.TempDir()
	plans := opsPlan("opencode", map[string]string{"a.txt": "a"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := setup.CorrectDriftContext(ctx, root, plans, []string{"a.txt", "ghost.txt"}, setup.ProviderRuntime{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if !slices.Equal(result.Unresolved, []string{"ghost.txt"}) || !slices.Equal(result.NotApplied, []string{"a.txt"}) {
		t.Errorf("result = %+v", result)
	}
}

func TestCorrectDriftContextPropagatesNonCancellationFailure(t *testing.T) {
	root := t.TempDir()
	opsWriteFile(t, filepath.Join(root, setup.OwnershipManifestFilename), "{")
	_, err := setup.CorrectDriftContext(context.Background(), root, opsPlan("opencode", map[string]string{"a.txt": "a"}), []string{"a.txt"}, setup.ProviderRuntime{})
	if err == nil || !strings.Contains(err.Error(), "parse ownership manifest") {
		t.Fatalf("error = %v", err)
	}
}

func TestApplyModelOverrideChangeSurfacesApplyFailure(t *testing.T) {
	root := t.TempDir()
	if err := setup.RecordInstallation(root, setuputil.TestPlanRequest()); err != nil {
		t.Fatal(err)
	}
	opsWriteFile(t, filepath.Join(root, setup.OwnershipManifestFilename), "{")
	_, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"takt-dev": {Model: "provider/model"}}, setup.ProviderRuntime{})
	if err == nil || !strings.Contains(err.Error(), "parse ownership manifest") {
		t.Fatalf("error = %v", err)
	}
}

func TestForgetInstallationAndVersionHelpers(t *testing.T) {
	root := t.TempDir()
	if got := setup.InstalledVersion(root); got != "" {
		t.Errorf("InstalledVersion(empty) = %q", got)
	}
	if err := setup.RecordInstallation(root, setuputil.TestPlanRequest()); err != nil {
		t.Fatal(err)
	}
	if got := setup.InstalledVersion(root); got != setup.BuildVersion || !setup.IsCurrentVersion(got) || setup.IsCurrentVersion("other") {
		t.Errorf("version helpers disagree: %q vs %q", got, setup.BuildVersion)
	}
	if err := setup.ForgetInstallation(root); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.LoadInstalledConfig(root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("installed config survived ForgetInstallation: %v", err)
	}
	if err := setup.ForgetInstallation(root); err != nil {
		t.Errorf("forgetting twice: %v", err)
	}
	opsWriteFile(t, filepath.Join(root, setup.InstalledConfigFilename, "child"), "x")
	if err := setup.ForgetInstallation(root); err == nil || !strings.Contains(err.Error(), "remove installed config") {
		t.Errorf("error = %v, want removal failure", err)
	}
}

func TestOperationRecordFailuresAndNotice(t *testing.T) {
	dir := t.TempDir()
	opsWriteFile(t, filepath.Join(dir, "blocker"), "file")
	if _, err := setup.BeginOperation(filepath.Join(dir, "blocker", "root"), "install"); err == nil {
		t.Error("BeginOperation under a regular file succeeded")
	}
	if err := os.Mkdir(filepath.Join(dir, setup.OperationRecordFilename), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.BeginOperation(dir, "install"); err == nil {
		t.Error("BeginOperation over a directory succeeded")
	}

	record, found := setup.IncompleteOperation(func() string {
		root := t.TempDir()
		opsWriteFile(t, filepath.Join(root, setup.OperationRecordFilename), "torn{")
		return root
	}())
	if !found || record.Action != "" {
		t.Errorf("torn record = %+v, %v; want found with empty action", record, found)
	}

	notice := setup.OperationRecord{Action: "mystery"}.Notice(t.TempDir())
	if len(notice) != 2 || !strings.Contains(notice[0], "previous operation did not finish.") || strings.Contains(notice[0], "started") {
		t.Errorf("notice = %q", notice)
	}
	if !strings.Contains(notice[1], "not automatic") {
		t.Errorf("recovery = %q", notice[1])
	}
	known := setup.OperationRecord{Action: "reassign-models", Started: record.Started}.Notice(t.TempDir())
	if !strings.Contains(known[0], "model assignment") {
		t.Errorf("notice = %q", known)
	}
}
