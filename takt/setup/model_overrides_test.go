package setup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestApplyModelOverrideChangeSetsAndClearsOverride(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	plans, _, err := setup.BuildTargetPlans(request)
	if err != nil {
		t.Fatalf("BuildTargetPlans() error = %v", err)
	}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	if err := setup.SaveInstalledConfig(root, request); err != nil {
		t.Fatalf("SaveInstalledConfig() error = %v", err)
	}

	assignment := model.ModelAssignment{Model: "custom/override-model"}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"orchestrator": assignment}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyModelOverrideChanges() set error = %v", err)
	}
	loaded, err := setup.LoadInstalledConfig(root)
	if err != nil {
		t.Fatalf("LoadInstalledConfig() error = %v", err)
	}
	if got := loaded.OpenCodeModelOverrides["orchestrator"]; got != assignment {
		t.Fatalf("override after set = %+v, want %+v", got, assignment)
	}

	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"orchestrator": {}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyModelOverrideChanges() clear error = %v", err)
	}
	loaded, err = setup.LoadInstalledConfig(root)
	if err != nil {
		t.Fatalf("LoadInstalledConfig() error = %v", err)
	}
	if _, exists := loaded.OpenCodeModelOverrides["orchestrator"]; exists {
		t.Errorf("override still present after clearing with an empty model: %+v", loaded.OpenCodeModelOverrides)
	}
}

func TestApplyModelOverrideChangeKeepsInjectedMCPServers(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	plans, _, err := setup.BuildTargetPlans(request)
	if err != nil {
		t.Fatalf("BuildTargetPlans() error = %v", err)
	}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	if err := setup.SaveInstalledConfig(root, request); err != nil {
		t.Fatalf("SaveInstalledConfig() error = %v", err)
	}
	configPath := filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))
	for name, command := range map[string][]string{memory.ServerKey: {"takt-ai", "memory", "mcp", "--crew"}, "codegraph": {"codegraph", "serve"}} {
		if _, err := filemerge.InjectMCPServer(configPath, name, command, nil); err != nil {
			t.Fatalf("inject %s: %v", name, err)
		}
	}

	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyModelOverrideChanges() error = %v", err)
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config after reassignment: %v", err)
	}
	var config struct {
		MCP struct {
			Servers map[string]json.RawMessage `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("parse config after reassignment: %v", err)
	}
	for _, name := range []string{memory.ServerKey, "codegraph"} {
		if _, ok := config.MCP.Servers[name]; !ok {
			t.Errorf("MCP server %q dropped by model reassignment; servers = %v", name, config.MCP.Servers)
		}
	}
}

func TestApplyModelOverrideChangeRequiresPriorInstall(t *testing.T) {
	root := t.TempDir()
	assignment := model.ModelAssignment{Model: "custom/override-model"}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"orchestrator": assignment}, setup.ProviderRuntime{}); err == nil {
		t.Fatal("ApplyModelOverrideChanges() on an uninstalled root error = nil, want an error")
	}
}

// installEditedConfig installs, then edits the managed config the way a user
// would: a provider block, a tweak inside another agent, and a private mode.
func installEditedConfig(t *testing.T) (root, configPath string, request setup.PlanRequest) {
	t.Helper()
	root = t.TempDir()
	request = setuputil.TestPlanRequest()
	plans, _, err := setup.BuildTargetPlans(request)
	if err != nil {
		t.Fatalf("BuildTargetPlans() error = %v", err)
	}
	if _, err := setup.ApplyContext(context.Background(), root, plans, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyContext() error = %v", err)
	}
	if err := setup.SaveInstalledConfig(root, request); err != nil {
		t.Fatalf("SaveInstalledConfig() error = %v", err)
	}
	configPath = filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))
	var config map[string]any
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	config["provider"] = map[string]any{"mine": map[string]any{"npm": "@ai-sdk/openai", "options": map[string]any{"baseURL": "https://x.example/v1?a=1&b=2"}}}
	config["agents"].(map[string]any)["architect"].(map[string]any)["description"] = "edited by the user"
	var edited bytes.Buffer
	encoder := json.NewEncoder(&edited)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(config); err != nil {
		t.Fatalf("encode edited config: %v", err)
	}
	if err := os.WriteFile(configPath, edited.Bytes(), 0o600); err != nil {
		t.Fatalf("write edited config: %v", err)
	}
	if err := os.Chmod(configPath, 0o600); err != nil {
		t.Fatalf("chmod edited config: %v", err)
	}
	return root, configPath, request
}

func readConfigMap(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	config, err := filemerge.ParseJSONObject(raw)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	return config
}

func TestApplyModelOverrideChangeKeepsUserEditsInManagedConfig(t *testing.T) {
	root, configPath, request := installEditedConfig(t)

	assignment := model.ModelAssignment{Model: "custom/override-model", Effort: "high"}
	result, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": assignment}, setup.ProviderRuntime{})
	if err != nil {
		t.Fatalf("ApplyModelOverrideChanges() error = %v", err)
	}

	config := readConfigMap(t, configPath)
	if _, ok := config["provider"]; !ok {
		t.Fatal("user-added provider dropped by a model reassignment")
	}
	agents := config["agents"].(map[string]any)
	if got := agents["analyst"].(map[string]any)["model"]; got != "custom/override-model#high" {
		t.Errorf("analyst model = %v, want custom/override-model#high", got)
	}
	if got := agents["architect"].(map[string]any)["description"]; got != "edited by the user" {
		t.Errorf("user edit inside another agent lost: description = %v", got)
	}
	raw, _ := os.ReadFile(configPath)
	if !bytes.Contains(raw, []byte("a=1&b=2")) {
		t.Error("user string rewritten: HTML escaping altered the provider baseURL")
	}
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %v, want 0600 preserved", info.Mode().Perm())
	}
	if !slices.Contains(result.Changed, opencode.ConfigPath()) || slices.Contains(result.Unchanged, opencode.ConfigPath()) {
		t.Errorf("result misreports the patched config: changed=%v unchanged=%v", result.Changed, result.Unchanged)
	}

	path := opencode.ConfigPath()
	plans, _, err := setup.BuildTargetPlans(request)
	if err != nil {
		t.Fatalf("BuildTargetPlans() error = %v", err)
	}
	conflicts, err := setup.DetectConflicts(root, plans)
	if err != nil {
		t.Fatalf("DetectConflicts() error = %v", err)
	}
	flagged := false
	for _, conflict := range conflicts {
		if conflict.Path == path && conflict.Reason == "user-edited" {
			flagged = true
		}
	}
	if !flagged {
		t.Errorf("edited config not reported as user-edited after reassignment: %+v", conflicts)
	}
}

func TestApplyModelOverrideChangeClearsOverrideInEditedConfig(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
	set := map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, set, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("set override error = %v", err)
	}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("clear override error = %v", err)
	}
	config := readConfigMap(t, configPath)
	if _, ok := config["provider"]; !ok {
		t.Fatal("provider dropped when clearing an override")
	}
	if _, has := config["agents"].(map[string]any)["analyst"].(map[string]any)["model"]; has {
		t.Error("analyst still carries a model after clearing its override")
	}
}

func TestApplyModelOverrideChangeLeavesUnparseableConfigUntouched(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
	broken := []byte("{ not json // the user is mid-edit")
	if err := os.WriteFile(configPath, broken, 0o600); err != nil {
		t.Fatalf("write broken config: %v", err)
	}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{}); err == nil {
		t.Fatal("ApplyModelOverrideChanges() on an unparseable edited config error = nil, want an error")
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !bytes.Equal(after, broken) {
		t.Errorf("unparseable config was modified: %q", after)
	}
	loaded, err := setup.LoadInstalledConfig(root)
	if err != nil {
		t.Fatalf("LoadInstalledConfig() error = %v", err)
	}
	if _, recorded := loaded.OpenCodeModelOverrides["analyst"]; recorded {
		t.Error("override recorded although the reassignment was not applied")
	}
}

func TestApplyModelOverrideChangeReadsAnEditedConfigWithComments(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	commented := append([]byte("// my notes\n/* kept by hand */\n"), raw...)
	if err := os.WriteFile(configPath, commented, 0o600); err != nil {
		t.Fatalf("write commented config: %v", err)
	}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyModelOverrideChanges() on a commented config error = %v", err)
	}
	config := readConfigMap(t, configPath)
	if _, ok := config["provider"]; !ok {
		t.Fatal("user-added provider dropped from a commented config")
	}
	if after, _ := os.ReadFile(configPath); !bytes.HasPrefix(after, []byte("// my notes\n/* kept by hand */\n")) {
		t.Errorf("config = %s, want the user's comments kept", after)
	}
	if got := config["agents"].(map[string]any)["analyst"].(map[string]any)["model"]; got != "custom/override-model" {
		t.Errorf("analyst model = %v, want custom/override-model", got)
	}
}

func TestApplyModelOverrideChangeRefusesAnEditedConfigItCannotPatch(t *testing.T) {
	for name, body := range map[string]string{
		"not an object":            `[]`,
		"no agents object":         `{"provider":{}}`,
		"agents of the wrong kind": `{"agents":[]}`,
		"agent missing":            `{"agents":{}}`,
		"agent null":               `{"agents":{"analyst":null}}`,
	} {
		t.Run(name, func(t *testing.T) {
			root, configPath, _ := installEditedConfig(t)
			if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{}); err == nil {
				t.Fatal("ApplyModelOverrideChanges() error = nil, want a refusal")
			}
			if after, _ := os.ReadFile(configPath); string(after) != body {
				t.Errorf("config modified by a refused reassignment: %q", after)
			}
		})
	}
}

func TestApplyModelOverrideChangeRestoresAMissingConfig(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
	if err := os.Remove(configPath); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyModelOverrideChanges() with no config on disk error = %v", err)
	}
	if got := readConfigMap(t, configPath)["agents"].(map[string]any)["analyst"].(map[string]any)["model"]; got != "custom/override-model" {
		t.Errorf("analyst model = %v, want the redeployed override", got)
	}
}

func TestApplyModelOverrideChangeClearsAModelTheUserChanged(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
	set := map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, set, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("set override error = %v", err)
	}
	config := readConfigMap(t, configPath)
	config["agents"].(map[string]any)["analyst"].(map[string]any)["model"] = "mine/edited"
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("clear override error = %v", err)
	}
	if got, has := readConfigMap(t, configPath)["agents"].(map[string]any)["analyst"].(map[string]any)["model"]; has {
		t.Errorf("analyst model = %v after clearing its override, want none", got)
	}
}

func TestApplyModelOverrideChangeSetsAModelTheUserDeleted(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
	set := map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, set, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("set override error = %v", err)
	}
	config := readConfigMap(t, configPath)
	delete(config["agents"].(map[string]any)["analyst"].(map[string]any), "model")
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	reset := map[string]model.ModelAssignment{"analyst": {Model: "custom/other-model"}}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, reset, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("reset override error = %v", err)
	}
	if got := readConfigMap(t, configPath)["agents"].(map[string]any)["analyst"].(map[string]any)["model"]; got != "custom/other-model" {
		t.Errorf("analyst model = %v, want the requested custom/other-model", got)
	}
}

func TestApplyModelOverrideChangeClearsAModelTheUserAddedByHand(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
	config := readConfigMap(t, configPath)
	analyst := config["agents"].(map[string]any)["analyst"].(map[string]any)
	if _, inherits := analyst["model"]; inherits {
		t.Fatalf("analyst = %v, want it to inherit the default model", analyst)
	}
	analyst["model"] = "mine/by-hand"
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("clear override error = %v", err)
	}
	cleared := readConfigMap(t, configPath)
	if got, has := cleared["agents"].(map[string]any)["analyst"].(map[string]any)["model"]; has {
		t.Errorf("analyst model = %v after clearing it, want none", got)
	}
	if got := cleared["agents"].(map[string]any)["architect"].(map[string]any)["description"]; got != "edited by the user" {
		t.Errorf("architect description = %v, want the user's edit kept", got)
	}
}

func TestApplyModelOverrideChangeInAConfigInstalledBeforeFieldOwnershipTouchesOnlyTheModel(t *testing.T) {
	root, configPath, _ := installEditedConfig(t)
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
	if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{}); err != nil {
		t.Fatalf("ApplyModelOverrideChanges() error = %v", err)
	}
	agents := readConfigMap(t, configPath)["agents"].(map[string]any)
	if got := agents["analyst"].(map[string]any)["model"]; got != "custom/override-model" {
		t.Errorf("analyst model = %v, want custom/override-model", got)
	}
	if got := agents["architect"].(map[string]any)["description"]; got != "edited by the user" {
		t.Errorf("an unrelated user edit was reset: description = %v", got)
	}
}

func TestApplyModelOverrideChangesRefusesUnmanagedConfigAfterRelease(t *testing.T) {
	installFull := func(t *testing.T, preExisting string) string {
		t.Helper()
		root := t.TempDir()
		cfgPath := filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))
		if preExisting != "" {
			if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfgPath, []byte(preExisting), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		request := setuputil.TestPlanRequest()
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
		if _, err := setup.ReleasePaths(context.Background(), root, opencode.ConfigPath()); err != nil {
			t.Fatal(err)
		}
		return root
	}

	t.Run("removed after ReleasePaths", func(t *testing.T) {
		root := installFull(t, "")
		installedFile := filepath.Join(root, setup.InstalledConfigFilename)
		beforeInstalled, err := os.ReadFile(installedFile)
		if err != nil {
			t.Fatal(err)
		}
		_, err = setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"orchestrator": {Model: "custom/override-model"}}, setup.ProviderRuntime{})
		if err == nil || !strings.Contains(err.Error(), opencode.ConfigPath()) {
			t.Fatalf("ApplyModelOverrideChanges() error = %v, want refusal naming %s", err, opencode.ConfigPath())
		}
		afterInstalled, err := os.ReadFile(installedFile)
		if err != nil || !bytes.Equal(beforeInstalled, afterInstalled) {
			t.Fatalf("installed config mutated on refused model override: %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))); !os.IsNotExist(statErr) {
			t.Fatalf("released opencode.json was recreated: %v", statErr)
		}
	})

	t.Run("preserved pre-existing config after ReleasePaths", func(t *testing.T) {
		root := installFull(t, `{"theme":"x"}`)
		installedFile := filepath.Join(root, setup.InstalledConfigFilename)
		beforeInstalled, err := os.ReadFile(installedFile)
		if err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(root, filepath.FromSlash(opencode.ConfigPath()))
		beforeConfig, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		_, err = setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{})
		if err == nil || !strings.Contains(err.Error(), opencode.ConfigPath()) {
			t.Fatalf("ApplyModelOverrideChanges() error = %v, want refusal naming %s", err, opencode.ConfigPath())
		}
		if afterInstalled, _ := os.ReadFile(installedFile); !bytes.Equal(beforeInstalled, afterInstalled) {
			t.Fatal("installed config mutated on refused model override")
		}
		if afterConfig, _ := os.ReadFile(cfgPath); !bytes.Equal(beforeConfig, afterConfig) {
			t.Fatal("unmanaged opencode.json mutated on refused model override")
		}
	})

	t.Run("symlinked config refused without mutating installed config", func(t *testing.T) {
		root, cfgPath, _ := installEditedConfig(t)
		installedFile := filepath.Join(root, setup.InstalledConfigFilename)
		beforeInstalled, err := os.ReadFile(installedFile)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, "real.json")
		if err := os.Rename(cfgPath, target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, cfgPath); err != nil {
			t.Fatal(err)
		}
		if _, err := setup.ApplyModelOverrideChanges(context.Background(), root, map[string]model.ModelAssignment{"analyst": {Model: "custom/override-model"}}, setup.ProviderRuntime{}); err == nil {
			t.Fatal("ApplyModelOverrideChanges() on symlinked config succeeded, want refusal")
		}
		if afterInstalled, _ := os.ReadFile(installedFile); !bytes.Equal(beforeInstalled, afterInstalled) {
			t.Fatal("installed config mutated on symlink refusal")
		}
	})
}
