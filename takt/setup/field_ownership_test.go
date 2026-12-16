// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

package setup_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
)

// configPlan plans opencode.json with content as Takt's rendered fields.
func configPlan(content string) []setup.TargetPlan {
	return []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{opencode.ConfigPath()},
		Artifacts:    []setup.Artifact{{Path: opencode.ConfigPath(), Content: []byte(content)}},
	}}
}

func installConfig(t *testing.T, root, content string, preserve ...string) setup.DeploymentResult {
	t.Helper()
	result, err := setup.ApplyContext(context.Background(), root, configPlan(content), setup.ProviderRuntime{}, preserve...)
	if err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	return result
}

func readConfig(t *testing.T, root string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath())))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("config is not JSON: %v\n%s", err, raw)
	}
	return config
}

func writeConfig(t *testing.T, root string, config map[string]any) {
	t.Helper()
	raw, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath())), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// addForeignServer adds an MCP server Takt never wrote, as a user would.
func addForeignServer(t *testing.T, root string) {
	t.Helper()
	config := readConfig(t, root)
	config["mcp"].(map[string]any)["servers"].(map[string]any)["mine"] = map[string]any{"type": "local"}
	writeConfig(t, root, config)
}

func assertForeignServerKept(t *testing.T, config map[string]any) {
	t.Helper()
	servers := config["mcp"].(map[string]any)["servers"].(map[string]any)
	if !reflect.DeepEqual(servers["mine"], map[string]any{"type": "local"}) {
		t.Fatalf("the user's server was not kept: %v", servers)
	}
}

const (
	configV1 = `{"permissions":[1],"mcp":{"servers":{"context7":{"url":"x"}}}}`
	configV2 = `{"permissions":[1,2],"mcp":{"servers":{"context7":{"url":"x"}}}}`
)

func TestUpgradeAppliesTaktFieldsAroundForeignConfigWithoutAsking(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	addForeignServer(t, root)

	conflicts, err := setup.DetectConflicts(root, configPlan(configV2))
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("DetectConflicts() = %+v, %v; want none for content Takt never wrote", conflicts, err)
	}
	_, modify, _, err := setup.PlannedChanges(root, configPlan(configV2), false)
	if err != nil || !slices.Equal(modify, []string{opencode.ConfigPath()}) {
		t.Fatalf("PlannedChanges() modify = %v, %v", modify, err)
	}
	installConfig(t, root, configV2)

	config := readConfig(t, root)
	assertForeignServerKept(t, config)
	if !reflect.DeepEqual(config["permissions"], []any{1.0, 2.0}) {
		t.Fatalf("permissions = %v, want the upgrade applied", config["permissions"])
	}
}

func TestForeignConfigAloneIsNoPlannedChange(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	addForeignServer(t, root)
	add, modify, _, err := setup.PlannedChanges(root, configPlan(configV1), false)
	if err != nil || len(add)+len(modify) != 0 {
		t.Fatalf("PlannedChanges() = %v, %v, %v; want nothing to change", add, modify, err)
	}
}

// forgetFields drops the fields recorded for path, as an install made before
// Takt recorded them left its entry.
func forgetFields(t *testing.T, root, path string) {
	t.Helper()
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entries[path]
	entry.Applied = nil
	manifest.Entries[path] = entry
	if err := manifest.Save(root); err != nil {
		t.Fatal(err)
	}
}

func TestEntryRecordedBeforeFieldOwnershipIsDecidedWholeOnceEdited(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	forgetFields(t, root, opencode.ConfigPath())
	addForeignServer(t, root)
	edited, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath())))
	if err != nil {
		t.Fatal(err)
	}

	conflicts, err := setup.DetectConflicts(root, configPlan(configV2))
	if err != nil || len(conflicts) != 1 || conflicts[0].Reason != "user-edited" || len(conflicts[0].Fields) != 0 {
		t.Fatalf("DetectConflicts() = %+v, %v; want one whole-file decision", conflicts, err)
	}
	installConfig(t, root, configV2, opencode.ConfigPath())
	if kept, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))); string(kept) != string(edited) {
		t.Fatalf("a kept file Takt cannot read by field changed: %s", kept)
	}

	installConfig(t, root, configV2)
	config := readConfig(t, root)
	assertForeignServerKept(t, config)
	if !reflect.DeepEqual(config["permissions"], []any{1.0, 2.0}) {
		t.Fatalf("permissions = %v, want Takt's restored", config["permissions"])
	}
	if conflicts, err := setup.DetectConflicts(root, configPlan(configV2)); err != nil || len(conflicts) != 0 {
		t.Fatalf("DetectConflicts() after the restore = %+v, %v; want the fields recorded", conflicts, err)
	}
}

func TestEntryRecordedBeforeFieldOwnershipIsAdoptedWhileUntouched(t *testing.T) {
	all, err := setup.AllComponents()
	if err != nil {
		t.Fatal(err)
	}
	var withContext7, without []string
	for _, component := range all {
		withContext7 = append(withContext7, string(component))
		if component != model.ComponentContext7 {
			without = append(without, string(component))
		}
	}
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	request.Components = withContext7
	plans, _, err := setup.BuildTargetPlans(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatal(err)
	}
	if err := setup.SaveInstalledConfig(root, request); err != nil {
		t.Fatal(err)
	}
	forgetFields(t, root, opencode.ConfigPath())

	request.Components = without
	if plans, _, err = setup.BuildTargetPlans(request); err != nil {
		t.Fatal(err)
	}
	if conflicts, err := setup.DetectConflicts(root, plans); err != nil || len(conflicts) != 0 {
		t.Fatalf("DetectConflicts() = %+v, %v; want none for a file still as Takt wrote it", conflicts, err)
	}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatal(err)
	}
	mcp, _ := readConfig(t, root)["mcp"].(map[string]any)
	if servers, _ := mcp["servers"].(map[string]any); servers["context7"] != nil {
		t.Fatalf("a deselected server Takt wrote before it recorded fields survived: %v", servers)
	}
}

func TestConflictNamesTheFieldBothSidesChanged(t *testing.T) {
	v1 := `{"agents":{"qa":{"model":"m1"}},"snapshots":false}`
	v2 := `{"agents":{"qa":{"model":"m2"}},"snapshots":true}`
	prepare := func(t *testing.T) string {
		root := t.TempDir()
		installConfig(t, root, v1)
		config := readConfig(t, root)
		config["agents"].(map[string]any)["qa"].(map[string]any)["model"] = "mine"
		writeConfig(t, root, config)
		return root
	}

	root := prepare(t)
	conflicts, err := setup.DetectConflicts(root, configPlan(v2))
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("DetectConflicts() = %+v, %v; want one", conflicts, err)
	}
	if got := conflicts[0]; !slices.Equal(got.Fields, []string{"/agents/qa/model"}) || got.Affects != "OpenCode qa agent" {
		t.Fatalf("conflict = %+v, want the qa model named", got)
	}

	t.Run("keep keeps the user's value and applies the rest", func(t *testing.T) {
		root := prepare(t)
		result := installConfig(t, root, v2, opencode.ConfigPath())
		config := readConfig(t, root)
		if config["agents"].(map[string]any)["qa"].(map[string]any)["model"] != "mine" || config["snapshots"] != true {
			t.Fatalf("config = %v", config)
		}
		if !slices.Contains(result.Retained, opencode.ConfigPath()) {
			t.Fatalf("Retained = %v, want the config", result.Retained)
		}
		conflicts, err := setup.DetectConflicts(root, configPlan(v2))
		if err != nil || len(conflicts) != 1 || conflicts[0].Impact != setup.ImpactUnrelated {
			t.Fatalf("a kept field the operation leaves alone must not need a decision: %+v, %v", conflicts, err)
		}
	})
	t.Run("restore applies Takt's value", func(t *testing.T) {
		root := prepare(t)
		installConfig(t, root, v2)
		if got := readConfig(t, root)["agents"].(map[string]any)["qa"].(map[string]any)["model"]; got != "m2" {
			t.Fatalf("model = %v, want m2", got)
		}
	})
}

func TestSyncNeverOverridesAUserChangeToATaktField(t *testing.T) {
	v1 := `{"agents":{"qa":{"model":"m1"}},"snapshots":false}`
	v2 := `{"agents":{"qa":{"model":"m2"}},"snapshots":true}`
	root := t.TempDir()
	installConfig(t, root, v1)
	config := readConfig(t, root)
	config["agents"].(map[string]any)["qa"].(map[string]any)["model"] = "mine"
	writeConfig(t, root, config)
	if _, err := setup.SyncContextProgress(context.Background(), root, configPlan(v2), setup.ProviderRuntime{}, nil); err != nil {
		t.Fatalf("SyncContextProgress() error = %v", err)
	}
	config = readConfig(t, root)
	if config["agents"].(map[string]any)["qa"].(map[string]any)["model"] != "mine" || config["snapshots"] != true {
		t.Fatalf("config = %v, want the user's model kept and the rest synced", config)
	}
}

func TestUninstallReleasesOnlyTaktFields(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	addForeignServer(t, root)
	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil || !slices.Contains(result.Preserved, opencode.ConfigPath()) {
		t.Fatalf("UninstallContext() = %+v, %v", result, err)
	}
	want := map[string]any{"mcp": map[string]any{"servers": map[string]any{"mine": map[string]any{"type": "local"}}}}
	if got := readConfig(t, root); !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %v, want only the user's server", got)
	}
}

func TestUninstallRemovesAConfigHoldingOnlyTaktFields(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil || !slices.Contains(result.Removed, opencode.ConfigPath()) {
		t.Fatalf("UninstallContext() = %+v, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))); !os.IsNotExist(err) {
		t.Fatalf("config still exists: %v", err)
	}
}

func TestRestoringAConflictKeepsUnrelatedUserChanges(t *testing.T) {
	v1 := `{"agents":{"qa":{"model":"m1"}},"snapshots":false}`
	v2 := `{"agents":{"qa":{"model":"m2"}},"snapshots":false}`
	root := t.TempDir()
	installConfig(t, root, v1)
	config := readConfig(t, root)
	config["agents"].(map[string]any)["qa"].(map[string]any)["model"] = "mine"
	config["snapshots"] = true
	writeConfig(t, root, config)

	conflicts, err := setup.DetectConflicts(root, configPlan(v2))
	if err != nil || len(conflicts) != 1 || !slices.Equal(conflicts[0].Fields, []string{"/agents/qa/model"}) {
		t.Fatalf("DetectConflicts() = %+v, %v; want only the field the operation changes to decide", conflicts, err)
	}
	installConfig(t, root, v2)
	config = readConfig(t, root)
	if config["agents"].(map[string]any)["qa"].(map[string]any)["model"] != "m2" || config["snapshots"] != true {
		t.Fatalf("config = %v, want the model restored and the unrelated setting kept", config)
	}
}

func TestDriftCorrectionLeavesUnselectedConfigsAlone(t *testing.T) {
	skill := "skills/x/SKILL.md"
	plans := func(config string) []setup.TargetPlan {
		plan := configPlan(config)
		plan[0].ManagedPaths = append(plan[0].ManagedPaths, skill)
		plan[0].Artifacts = append(plan[0].Artifacts, setup.Artifact{Path: skill, Content: []byte("v2\n")})
		return plan
	}
	root := t.TempDir()
	if _, err := setup.ApplyContext(context.Background(), root, plans(configV1), setup.ProviderRuntime{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, skill), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))
	before, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := setup.CorrectDriftContext(context.Background(), root, plans(configV2), []string{skill}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("CorrectDriftContext() error = %v", err)
	}
	if after, _ := os.ReadFile(configFile); string(after) != string(before) {
		t.Fatalf("an unselected config changed: %s", after)
	}
	if got, _ := os.ReadFile(filepath.Join(root, skill)); string(got) != "v2\n" {
		t.Fatalf("selected skill = %q, want Takt's", got)
	}
}

func TestDriftCorrectionRestoresEveryFieldOfASelectedConfig(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	config := readConfig(t, root)
	config["permissions"] = []any{"mine"}
	writeConfig(t, root, config)
	if _, err := setup.CorrectDriftContext(context.Background(), root, configPlan(configV1), []string{opencode.ConfigPath()}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("CorrectDriftContext() error = %v", err)
	}
	if got := readConfig(t, root)["permissions"]; !reflect.DeepEqual(got, []any{1.0}) {
		t.Fatalf("permissions = %v, want Takt's", got)
	}
}

func TestSyncRestoresADeletedConfig(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.SyncContextProgress(context.Background(), root, configPlan(configV1), setup.ProviderRuntime{}, nil); err != nil {
		t.Fatalf("SyncContextProgress() error = %v", err)
	}
	if got := readConfig(t, root)["permissions"]; !reflect.DeepEqual(got, []any{1.0}) {
		t.Fatalf("permissions = %v, want the config redeployed", got)
	}
}

func TestPlannedChangesFollowsTheDeploymentPolicy(t *testing.T) {
	v1 := `{"agents":{"qa":{"model":"m1"}},"snapshots":false}`
	root := t.TempDir()
	installConfig(t, root, v1)
	config := readConfig(t, root)
	config["agents"].(map[string]any)["qa"].(map[string]any)["model"] = "mine"
	writeConfig(t, root, config)

	if _, modify, _, err := setup.PlannedChanges(root, configPlan(v1), true); err != nil || len(modify) != 0 {
		t.Fatalf("sync PlannedChanges() modify = %v, %v; want nothing, a sync keeps the user's change", modify, err)
	}
	v2 := `{"agents":{"qa":{"model":"m2"}},"snapshots":true}`
	_, modify, keptModify, err := setup.PlannedChanges(root, configPlan(v2), false)
	if err != nil || !slices.Equal(modify, []string{opencode.ConfigPath()}) || !slices.Equal(keptModify, []string{opencode.ConfigPath()}) {
		t.Fatalf("install PlannedChanges() = %v %v, %v; want the config changed whether its conflict is kept or not", modify, keptModify, err)
	}
}

// installPreExisting installs configV1 over a config the user already had.
func installPreExisting(t *testing.T, root, existing string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	installConfig(t, root, configV1)
}

func TestUninstallKeepsWhatASyncKeptInAPreExistingConfig(t *testing.T) {
	root := t.TempDir()
	installPreExisting(t, root, `{"theme":"x"}`)
	addForeignServer(t, root)
	if _, err := setup.SyncContextProgress(context.Background(), root, configPlan(configV1), setup.ProviderRuntime{}, nil); err != nil {
		t.Fatal(err)
	}
	preview, err := setup.PreviewUninstall(root, setup.TargetOpenCode)
	if err != nil || preview.PreservedReasons[opencode.ConfigPath()] != "pre-existing" {
		t.Fatalf("PreviewUninstall() = %+v, %v; want the config preserved", preview, err)
	}
	if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"theme": "x", "mcp": map[string]any{"servers": map[string]any{"mine": map[string]any{"type": "local"}}}}
	if got := readConfig(t, root); !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %v, want the user's content and nothing of Takt's", got)
	}
}

func TestUninstallRestoresAnUntouchedPreExistingConfigByteForByte(t *testing.T) {
	root := t.TempDir()
	existing := "{\n  // mine\n  \"theme\": \"x\",\n  \"permissions\": [9],\n}\n"
	installPreExisting(t, root, existing)
	preview, err := setup.PreviewUninstall(root, setup.TargetOpenCode)
	if err != nil || !slices.Equal(preview.Restored, []string{opencode.ConfigPath()}) {
		t.Fatalf("PreviewUninstall() = %+v, %v; want the config restored", preview, err)
	}
	result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
	if err != nil || !slices.Equal(result.Restored, []string{opencode.ConfigPath()}) {
		t.Fatalf("UninstallContext() = %+v, %v", result, err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))); string(got) != existing {
		t.Fatalf("config = %q, want the original bytes", got)
	}
}

func TestRestoreRefusesToDiscardWhatTheUserAddedToAConfig(t *testing.T) {
	root := t.TempDir()
	installPreExisting(t, root, `{"theme":"x"}`)
	addForeignServer(t, root)
	if _, err := setup.SyncContextProgress(context.Background(), root, configPlan(configV1), setup.ProviderRuntime{}, nil); err != nil {
		t.Fatal(err)
	}
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	result, err := setup.Restore(root, manifest)
	if err != nil || len(result.Conflicts) != 1 || len(result.Restored) != 0 {
		t.Fatalf("Restore() = %+v, %v; want the config reported, not replaced", result, err)
	}
	assertForeignServerKept(t, readConfig(t, root))
}

func TestUninstallAndRestorePutBackABackupThatIsNoJSONObject(t *testing.T) {
	for name, existing := range map[string]string{"empty": "", "malformed": `{"theme":`, "an array": `[]`} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(filepath.FromSlash(opencode.ConfigPath()))
			uninstalled := t.TempDir()
			installPreExisting(t, uninstalled, existing)
			result, err := setup.UninstallContext(context.Background(), uninstalled, setup.TargetOpenCode)
			if err != nil || !slices.Equal(result.Restored, []string{opencode.ConfigPath()}) {
				t.Fatalf("UninstallContext() = %+v, %v; want the config restored", result, err)
			}
			if got, err := os.ReadFile(filepath.Join(uninstalled, path)); err != nil || string(got) != existing {
				t.Fatalf("config after uninstall = %q, %v; want the original bytes", got, err)
			}

			restored := t.TempDir()
			installPreExisting(t, restored, existing)
			manifest, err := setup.LoadOwnershipManifest(restored)
			if err != nil {
				t.Fatal(err)
			}
			if result, err := setup.Restore(restored, manifest); err != nil || len(result.Conflicts) != 0 {
				t.Fatalf("Restore() = %+v, %v; want the backup restored", result, err)
			}
			if got, err := os.ReadFile(filepath.Join(restored, path)); err != nil || string(got) != existing {
				t.Fatalf("config after restore = %q, %v; want the original bytes", got, err)
			}
		})
	}
}

func TestUninstallKeepsWhatTheUserAddedOverABackupThatIsNoJSONObject(t *testing.T) {
	root := t.TempDir()
	installPreExisting(t, root, `[]`)
	addForeignServer(t, root)
	if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"mcp": map[string]any{"servers": map[string]any{"mine": map[string]any{"type": "local"}}}}
	if got := readConfig(t, root); !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %v, want only the user's addition left", got)
	}
}

func TestPlannedChangesRefusesAConfigItCannotRead(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"note":"`+strings.Repeat("x", 16<<20)+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := setup.PlannedChanges(root, configPlan(configV1), false); err == nil {
		t.Fatal("PlannedChanges() listed a config the deployment refuses, want an error")
	}
}

// twoConfigPlan plans two pre-existing JSON configs.
func twoConfigPlan() []setup.TargetPlan {
	return []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{"a.json", "b.json"},
		Artifacts:    []setup.Artifact{{Path: "a.json", Content: []byte(`{"takt":1}`)}, {Path: "b.json", Content: []byte(`{"takt":1}`)}},
	}}
}

func installTwoConfigs(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(`{"mine":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := setup.ApplyContext(context.Background(), root, twoConfigPlan(), setup.ProviderRuntime{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(`{"mine":2,"takt":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestUninstallRollsBackEveryReleaseWhenOneFails(t *testing.T) {
	root := installTwoConfigs(t)
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, filepath.FromSlash(manifest.Entries["b.json"].BackupPath))
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err == nil {
		t.Fatal("UninstallContext() error = nil, want the unreadable backup reported")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.json")); string(got) != `{"mine":2,"takt":1}` {
		t.Fatalf("a.json = %s, want it rolled back", got)
	}
	after, err := setup.LoadOwnershipManifest(root)
	if err != nil || len(after.Entries) != len(manifest.Entries) {
		t.Fatalf("manifest after a failed uninstall = %+v, %v", after, err)
	}
}

// cancelAfter is a context whose cancellation shows from its calls'th Err.
type cancelAfter struct {
	context.Context
	calls int
}

func (c *cancelAfter) Err() error {
	if c.calls--; c.calls < 0 {
		return context.Canceled
	}
	return nil
}

func TestUninstallCancelledBetweenReleasesKeepsTheRestRecorded(t *testing.T) {
	for calls := range 8 {
		root := installTwoConfigs(t)
		result, err := setup.UninstallContext(&cancelAfter{Context: context.Background(), calls: calls}, root, setup.TargetOpenCode)
		if (len(result.NotApplied) > 0) != errors.Is(err, context.Canceled) {
			t.Fatalf("after %d checks: NotApplied=%v, err=%v; want NotApplied non-empty iff context.Canceled", calls, result.NotApplied, err)
		}
		if calls == 3 {
			if !errors.Is(err, context.Canceled) || !slices.Equal(result.Released, []string{"a.json"}) || !slices.Equal(result.NotApplied, []string{"b.json"}) {
				t.Fatalf("after 3 checks: result=%+v, err=%v; want Released=[a.json], NotApplied=[b.json], err=context.Canceled", result, err)
			}
		}
		if calls >= 4 {
			if err != nil || !slices.Equal(result.Released, []string{"a.json", "b.json"}) || len(result.NotApplied) != 0 {
				t.Fatalf("after %d checks (uncancelled): result=%+v, err=%v; want both released with err=nil", calls, result, err)
			}
		}
		entries := map[string]setup.OwnershipEntry{}
		if manifest, loadErr := setup.LoadOwnershipManifest(root); loadErr == nil {
			entries = manifest.Entries
		} else if !errors.Is(loadErr, os.ErrNotExist) {
			t.Fatal(loadErr)
		}
		for _, name := range []string{"a.json", "b.json"} {
			got, readErr := os.ReadFile(filepath.Join(root, name))
			if readErr != nil {
				t.Fatal(readErr)
			}
			_, recorded := entries[name]
			pending := slices.Contains(result.NotApplied, name)
			want := `{"mine":2}`
			if pending {
				want = `{"mine":2,"takt":1}`
			}
			if pending != recorded || !sameJSONText(t, got, want) || slices.Contains(result.Released, name) == pending {
				t.Fatalf("after %d checks %s = %s, recorded %v, not applied %v, released %v: a release must be applied, unrecorded and reported together", calls, name, got, recorded, pending, result.Released)
			}
		}
	}
}

// hookOnCheckContext runs onCheck at the trigger'th Err call.
type hookOnCheckContext struct {
	context.Context
	trigger int
	calls   int
	onCheck func()
}

func (c *hookOnCheckContext) Err() error {
	if c.calls == c.trigger && c.onCheck != nil {
		c.onCheck()
	}
	c.calls++
	return nil
}

func TestUninstallPostRenameManifestSyncFailureKeepsCommittedWork(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	subConfig := "sub/a.json"
	plan := []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{subConfig},
		Artifacts:    []setup.Artifact{{Path: subConfig, Content: []byte(`{"takt":1}`)}},
	}}
	setupRoot := func(t *testing.T) string {
		t.Helper()
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(subConfig)), []byte(`{"mine":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := setup.ApplyContext(context.Background(), root, plan, setup.ProviderRuntime{}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(subConfig)), []byte(`{"mine":2,"takt":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}

	t.Run("manifest removal sync failure", func(t *testing.T) {
		root := setupRoot(t)
		if err := os.Chmod(root, 0o300); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

		result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
		if err == nil {
			t.Fatal("UninstallContext() error = nil, want root syncDir failure")
		}
		if !slices.Equal(result.Released, []string{subConfig}) {
			t.Fatalf("Released = %v, want [%s]", result.Released, subConfig)
		}
		if _, statErr := os.Stat(filepath.Join(root, setup.OwnershipManifestFilename)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("manifest still present after remove: %v", statErr)
		}
		got, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(subConfig)))
		if readErr != nil || !sameJSONText(t, got, `{"mine":2}`) {
			t.Fatalf("%s = %q, %v; want committed release kept", subConfig, got, readErr)
		}
		f, openErr := os.OpenFile(filepath.Join(root, filepath.FromSlash(subConfig)), os.O_WRONLY, 0)
		if openErr != nil {
			t.Fatalf("committed placed file remained read-only: %v", openErr)
		}
		_ = f.Close()
	})

	t.Run("manifest rewrite sync failure", func(t *testing.T) {
		root := setupRoot(t)
		manifest, err := setup.LoadOwnershipManifest(root)
		if err != nil {
			t.Fatal(err)
		}
		skill, err := setup.NewOwnershipEntry("sub/skill.md", []byte("s"), setup.ManagedFileMode, false, "", "", setup.TargetSkills)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "sub", "skill.md"), []byte("s"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := manifest.Add(skill); err != nil {
			t.Fatal(err)
		}
		if err := manifest.Save(root); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(root, 0o300); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

		result, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
		if err == nil {
			t.Fatal("UninstallContext() error = nil, want root syncDir failure")
		}
		if !slices.Equal(result.Released, []string{subConfig}) {
			t.Fatalf("Released = %v, want [%s]", result.Released, subConfig)
		}
		reloaded, loadErr := setup.LoadOwnershipManifest(root)
		if loadErr != nil || len(reloaded.Entries) != 1 || reloaded.Entries["sub/skill.md"].Path != "sub/skill.md" {
			t.Fatalf("reloaded manifest = %+v, %v; want only sub/skill.md kept", reloaded, loadErr)
		}
		got, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(subConfig)))
		if readErr != nil || !sameJSONText(t, got, `{"mine":2}`) {
			t.Fatalf("%s = %q, %v; want committed release kept", subConfig, got, readErr)
		}
	})
}

func TestUninstallPlacedFileWriteProtectionAcrossRollbackAndCommit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	t.Run("uncommitted placed file rejects O_WRONLY and rolls back cleanly", func(t *testing.T) {
		root := installTwoConfigs(t)
		var openErr error
		ctx := &hookOnCheckContext{
			Context: context.Background(),
			trigger: 3,
			onCheck: func() {
				var f *os.File
				f, openErr = os.OpenFile(filepath.Join(root, "a.json"), os.O_WRONLY, 0)
				if f != nil {
					_ = f.Close()
				}
				bPath := filepath.Join(root, "b.json")
				_ = os.Remove(bPath)
				_ = os.Mkdir(bPath, 0o755)
			},
		}
		if _, err := setup.UninstallContext(ctx, root, setup.TargetOpenCode); err == nil {
			t.Fatal("UninstallContext() error = nil, want failure from b.json directory")
		}
		if !errors.Is(openErr, os.ErrPermission) {
			t.Fatalf("open(O_WRONLY) on uncommitted placed file = %v, want permission denied", openErr)
		}
		got, err := os.ReadFile(filepath.Join(root, "a.json"))
		if err != nil || string(got) != `{"mine":2,"takt":1}` {
			t.Fatalf("a.json after rollback = %q, %v; want original restored", got, err)
		}
		f, err := os.OpenFile(filepath.Join(root, "a.json"), os.O_WRONLY, 0)
		if err != nil {
			t.Fatalf("a.json after rollback is not writable: %v", err)
		}
		_ = f.Close()
	})

	t.Run("committed placed file restores writable permissions", func(t *testing.T) {
		root := installTwoConfigs(t)
		if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(filepath.Join(root, "a.json"), os.O_WRONLY, 0)
		if err != nil {
			t.Fatalf("committed placed file is not writable: %v", err)
		}
		_ = f.Close()
	})
}

func TestUninstallRollbackReportsMoveAsideFailureAndKeepsStagingDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	root := t.TempDir()
	subDir := filepath.Join(root, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(subDir, 0o755) })
	if err := os.WriteFile(filepath.Join(subDir, "a.txt"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.json"), []byte(`{"mine":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	plans := []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{"b.json", "sub/a.txt"},
		Artifacts: []setup.Artifact{
			{Path: "b.json", Content: []byte(`{"takt":1}`)},
			{Path: "sub/a.txt", Content: []byte("takt")},
		},
	}}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.json"), []byte(`{"mine":2,"takt":1}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Calls: 0=loop1(b.json), 1=loop1(sub/a.txt), 2=loop2(sub/a.txt restore), 3=loop2(b.json release).
	ctx := &hookOnCheckContext{
		Context: context.Background(),
		trigger: 2,
		onCheck: func() {
			_ = os.Remove(filepath.Join(subDir, "a.txt"))
		},
	}
	failCtx := &hookOnCheckContext{
		Context: ctx,
		trigger: 3,
		onCheck: func() {
			_ = os.Chmod(subDir, 0o555)
			bPath := filepath.Join(root, "b.json")
			_ = os.Remove(bPath)
			_ = os.Mkdir(bPath, 0o755)
		},
	}
	_, err := setup.UninstallContext(failCtx, root, setup.TargetOpenCode)
	if err == nil || !strings.Contains(err.Error(), "could not be moved aside") || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("UninstallContext() error = %v, want moveAside failure naming a.txt", err)
	}
	staging, _ := filepath.Glob(filepath.Join(root, ".takt-uninstall-staging-*"))
	if len(staging) == 0 {
		t.Fatal("staging recovery directory was deleted despite rollback failure")
	}
}

func TestInRootUnmanagedSymlinkKeepAndRefusalContracts(t *testing.T) {
	t.Run("in-root non-JSON symlink allows Keep and blocks replacement", func(t *testing.T) {
		for name, targetContent := range map[string]string{
			"differing": "custom\n",
			"matching":  "takt\n",
		} {
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				realPath := filepath.Join(root, "real.txt")
				if err := os.WriteFile(realPath, []byte(targetContent), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(realPath, filepath.Join(root, "a.txt")); err != nil {
					t.Fatal(err)
				}
				plans := []setup.TargetPlan{{
					Target:       "opencode",
					ManagedPaths: []string{"a.txt"},
					Artifacts:    []setup.Artifact{{Path: "a.txt", Content: []byte("takt\n")}},
				}}
				add, modify, _, err := setup.PlannedChanges(root, plans, false)
				if err != nil {
					t.Fatalf("PlannedChanges() error = %v", err)
				}
				if len(add) != 0 || (targetContent == "custom\n") != slices.Equal(modify, []string{"a.txt"}) {
					t.Fatalf("PlannedChanges() = add:%v modify:%v", add, modify)
				}
				conflicts, err := setup.DetectConflicts(root, plans)
				if err != nil || len(conflicts) != 1 {
					t.Fatalf("DetectConflicts() = %+v, %v; want one conflict", conflicts, err)
				}
				if conflicts[0].Reason != "pre-existing" || conflicts[0].ReplaceErr == "" {
					t.Fatalf("conflict = %+v; want pre-existing with ReplaceErr", conflicts[0])
				}
				if err := setup.RejectKeptIncompatible(root, plans, false, "a.txt"); err != nil {
					t.Fatalf("RejectKeptIncompatible(keep) = %v, want nil", err)
				}
				if err := setup.RejectKeptIncompatible(root, plans, false); err == nil || !strings.Contains(err.Error(), "a.txt") {
					t.Fatalf("RejectKeptIncompatible(replace) = %v, want refusal naming a.txt", err)
				}
			})
		}
	})

	t.Run("escaping symlinks and in-root JSON symlinks fail inspection", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
			t.Fatal(err)
		}
		escapePlan := []setup.TargetPlan{{
			Target:       "opencode",
			ManagedPaths: []string{"escape.txt"},
			Artifacts:    []setup.Artifact{{Path: "escape.txt", Content: []byte("takt")}},
		}}
		if _, _, _, err := setup.PlannedChanges(root, escapePlan, false); err == nil {
			t.Fatal("PlannedChanges() accepted escaping symlink")
		}
		if _, err := setup.DetectConflicts(root, escapePlan); err == nil {
			t.Fatal("DetectConflicts() accepted escaping symlink")
		}

		jsonRoot := t.TempDir()
		realJSON := filepath.Join(jsonRoot, "real.json")
		if err := os.WriteFile(realJSON, []byte(`{"a":1}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(jsonRoot, filepath.FromSlash(opencode.ConfigPath()))
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realJSON, cfgPath); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := setup.PlannedChanges(jsonRoot, configPlan(configV1), false); err == nil {
			t.Fatal("PlannedChanges() accepted unmanaged JSON symlink")
		}
		if _, err := setup.DetectConflicts(jsonRoot, configPlan(configV1)); err == nil {
			t.Fatal("DetectConflicts() accepted unmanaged JSON symlink")
		}
	})
}

func TestUninstallAndRestorePreserveEmptyContainerBackupsByteForByte(t *testing.T) {
	for name, existing := range map[string]string{
		"empty instructions array": `{"instructions":[]}`,
		"empty agents object":      `{"agents":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			plan := configPlan(`{"instructions":["takt"],"agents":{"qa":{"model":"m1"}}}`)
			path := filepath.FromSlash(opencode.ConfigPath())

			uninstalled := t.TempDir()
			cfg := filepath.Join(uninstalled, path)
			if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfg, []byte(existing), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := setup.ApplyContext(context.Background(), uninstalled, plan, setup.ProviderRuntime{}); err != nil {
				t.Fatal(err)
			}
			res, err := setup.UninstallContext(context.Background(), uninstalled, setup.TargetOpenCode)
			if err != nil || !slices.Equal(res.Restored, []string{opencode.ConfigPath()}) {
				t.Fatalf("UninstallContext() = %+v, %v; want restored", res, err)
			}
			if got, _ := os.ReadFile(cfg); string(got) != existing {
				t.Fatalf("config after uninstall = %q, want %q", got, existing)
			}

			restored := t.TempDir()
			cfg2 := filepath.Join(restored, path)
			if err := os.MkdirAll(filepath.Dir(cfg2), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfg2, []byte(existing), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := setup.ApplyContext(context.Background(), restored, plan, setup.ProviderRuntime{}); err != nil {
				t.Fatal(err)
			}
			manifest, err := setup.LoadOwnershipManifest(restored)
			if err != nil {
				t.Fatal(err)
			}
			restoreRes, err := setup.Restore(restored, manifest)
			if err != nil || len(restoreRes.Conflicts) != 0 || !slices.Equal(restoreRes.Restored, []string{opencode.ConfigPath()}) {
				t.Fatalf("Restore() = %+v, %v; want clean restore", restoreRes, err)
			}
			if got, _ := os.ReadFile(cfg2); string(got) != existing {
				t.Fatalf("config after restore = %q, want %q", got, existing)
			}
		})
	}
}

func TestJSONCCommentAddedOverEmptyArrayBackupSurvivesUninstallAndTriggersRestoreConflict(t *testing.T) {
	cfgRel := opencode.ConfigPath()
	comment := "// user comment\n"

	root1 := t.TempDir()
	installPreExisting(t, root1, `[]`)
	cfg1 := filepath.Join(root1, filepath.FromSlash(cfgRel))
	live1, err := os.ReadFile(cfg1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg1, append([]byte(comment), live1...), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := setup.UninstallContext(context.Background(), root1, setup.TargetOpenCode)
	if err != nil || !slices.Contains(res.Preserved, cfgRel) || len(res.Restored) != 0 {
		t.Fatalf("UninstallContext() = %+v, %v; want preserved", res, err)
	}
	after1, _ := os.ReadFile(cfg1)
	if !strings.Contains(string(after1), "// user comment") {
		t.Fatalf("comment lost after uninstall: %q", after1)
	}

	root2 := t.TempDir()
	installPreExisting(t, root2, `[]`)
	cfg2 := filepath.Join(root2, filepath.FromSlash(cfgRel))
	live2, err := os.ReadFile(cfg2)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg2, append([]byte(comment), live2...), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := setup.LoadOwnershipManifest(root2)
	if err != nil {
		t.Fatal(err)
	}
	restoreRes, err := setup.Restore(root2, manifest)
	if err != nil || len(restoreRes.Conflicts) != 1 || restoreRes.Conflicts[0].Reason != setup.ConflictUnverifiedSinceInstall {
		t.Fatalf("Restore() = %+v, %v; want ConflictUnverifiedSinceInstall", restoreRes, err)
	}
}

func TestLegacyUnrecordedOpenCodeConfigReleasesInjectedServersSafely(t *testing.T) {
	cfgRel := opencode.ConfigPath()
	installLegacy := func(t *testing.T, withForeign bool) string {
		t.Helper()
		root := t.TempDir()
		plans := []setup.TargetPlan{{
			Target:       "opencode",
			ManagedPaths: []string{"a.txt", cfgRel},
			Artifacts: []setup.Artifact{
				{Path: "a.txt", Content: []byte("a")},
				{Path: cfgRel, Content: []byte("{}")},
			},
		}}
		if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(root, filepath.FromSlash(cfgRel))
		for name, cmd := range map[string][]string{
			memory.ServerKey:                 {"takt-ai", "memory", "mcp"},
			string(model.ComponentCodegraph): {"codegraph", "serve"},
		} {
			if _, err := filemerge.InjectMCPServer(cfgPath, name, cmd, nil); err != nil {
				t.Fatal(err)
			}
		}
		if withForeign {
			addForeignServer(t, root)
		}
		forgetFields(t, root, cfgRel)
		return root
	}

	t.Run("preview and uninstall release both legacy servers and support cancellation retry", func(t *testing.T) {
		root := installLegacy(t, true)
		preview, err := setup.PreviewUninstall(root, setup.TargetOpenCode)
		if err != nil || preview.PreservedReasons[cfgRel] != "user-content" {
			t.Fatalf("PreviewUninstall() = %+v, %v; want preserved user-content", preview, err)
		}
		// Cancel after a.txt (".config/..." sorts before "a.txt": call 0=cfgRel, 1=a.txt, 2=deferred cfgRel).
		cancelled, err := setup.UninstallContext(&cancelAfter{Context: context.Background(), calls: 2}, root, setup.TargetOpenCode)
		if !errors.Is(err, context.Canceled) || !slices.Equal(cancelled.NotApplied, []string{cfgRel}) {
			t.Fatalf("cancelled UninstallContext() = %+v, %v; want NotApplied=[%s]", cancelled, err, cfgRel)
		}
		// Retry releases both takt_memory and codegraph while keeping "mine".
		res, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode)
		if err != nil || !slices.Equal(res.Released, []string{cfgRel}) {
			t.Fatalf("retry UninstallContext() = %+v, %v", res, err)
		}
		want := map[string]any{"mcp": map[string]any{"servers": map[string]any{"mine": map[string]any{"type": "local"}}}}
		if got := readConfig(t, root); !reflect.DeepEqual(got, want) {
			t.Fatalf("config after release = %v, want only user server", got)
		}
		// Adding takt_memory back after release is never removed on subsequent uninstall.
		cfgPath := filepath.Join(root, filepath.FromSlash(cfgRel))
		if _, err := filemerge.InjectMCPServer(cfgPath, memory.ServerKey, []string{"user-owned"}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err != nil {
			t.Fatal(err)
		}
		servers := readConfig(t, root)["mcp"].(map[string]any)["servers"].(map[string]any)
		if servers[memory.ServerKey] == nil {
			t.Fatal("user-added takt_memory after release was removed")
		}
	})

	t.Run("pre-existing user server under legacy name is restored from backup", func(t *testing.T) {
		root := t.TempDir()
		installPreExisting(t, root, `{"mcp":{"servers":{"`+memory.ServerKey+`":{"type":"local","command":["user-owned"]}}}}`)
		addForeignServer(t, root)
		forgetFields(t, root, cfgRel)
		if _, err := setup.UninstallContext(context.Background(), root, setup.TargetOpenCode); err != nil {
			t.Fatal(err)
		}
		servers := readConfig(t, root)["mcp"].(map[string]any)["servers"].(map[string]any)
		got, _ := servers[memory.ServerKey].(map[string]any)
		if got == nil || !reflect.DeepEqual(got["command"], []any{"user-owned"}) {
			t.Fatalf("takt_memory = %v, want pre-existing user server restored", servers[memory.ServerKey])
		}
		if servers["mine"] == nil {
			t.Fatalf("servers = %v, want user's foreign server kept", servers)
		}
	})
}

// sameJSONText reports whether got holds the JSON value want spells.
func sameJSONText(t *testing.T, got []byte, want string) bool {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("parse %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(gotValue, wantValue)
}
