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
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/setup"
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
	_, modify, err := setup.PlannedChanges(root, configPlan(configV2))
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
	add, modify, err := setup.PlannedChanges(root, configPlan(configV1))
	if err != nil || len(add)+len(modify) != 0 {
		t.Fatalf("PlannedChanges() = %v, %v, %v; want nothing to change", add, modify, err)
	}
}

func TestEntryRecordedBeforeFieldOwnershipIsAdopted(t *testing.T) {
	root := t.TempDir()
	installConfig(t, root, configV1)
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entries[opencode.ConfigPath()]
	entry.Applied = nil
	manifest.Entries[opencode.ConfigPath()] = entry
	if err := manifest.Save(root); err != nil {
		t.Fatal(err)
	}
	addForeignServer(t, root)

	conflicts, err := setup.DetectConflicts(root, configPlan(configV2))
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("DetectConflicts() = %+v, %v; want none", conflicts, err)
	}
	installConfig(t, root, configV2)
	assertForeignServerKept(t, readConfig(t, root))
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
