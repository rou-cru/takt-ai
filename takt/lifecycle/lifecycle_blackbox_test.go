package lifecycle_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/codegraph"
	"github.com/rou-cru/takt-ai/takt/lifecycle"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
)

func TestCancelledOutcome(t *testing.T) {
	if got := lifecycle.CancelledOutcome(0); got != lifecycle.OutcomeCancelledNothingApplied {
		t.Errorf("CancelledOutcome(0) = %v, want %v", got, lifecycle.OutcomeCancelledNothingApplied)
	}
	if got := lifecycle.CancelledOutcome(3); got != lifecycle.OutcomeCancelledPartial {
		t.Errorf("CancelledOutcome(3) = %v, want %v", got, lifecycle.OutcomeCancelledPartial)
	}
}

func TestCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !lifecycle.Cancelled(ctx, ctx.Err()) {
		t.Error("Cancelled(cancelled ctx, ctx.Err()) = false, want true")
	}
	if lifecycle.Cancelled(context.Background(), errors.New("some other error")) {
		t.Error("Cancelled(live ctx, unrelated error) = true, want false")
	}
	if lifecycle.Cancelled(context.Background(), nil) {
		t.Error("Cancelled(live ctx, nil) = true, want false")
	}
}

func TestPreviewLifecycleInstall(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	got, err := lifecycle.PreviewLifecycle("install", root, request)
	if err != nil {
		t.Fatalf("PreviewLifecycle(install) error = %v", err)
	}
	preview, ok := got.(lifecycle.InstallPreview)
	if !ok {
		t.Fatalf("PreviewLifecycle(install) = %T, want lifecycle.InstallPreview", got)
	}
	if len(preview.Plans) == 0 {
		t.Error("PreviewLifecycle(install) Plans is empty, want at least the OpenCode and skills plans")
	}
}

func TestPreviewLifecycleUninstallOnFreshRoot(t *testing.T) {
	got, err := lifecycle.PreviewLifecycle("uninstall", t.TempDir(), setuputil.TestPlanRequest())
	if err != nil {
		t.Fatalf("PreviewLifecycle(uninstall) error = %v", err)
	}
	result, ok := got.(setup.UninstallResult)
	if !ok {
		t.Fatalf("PreviewLifecycle(uninstall) = %T, want setup.UninstallResult", got)
	}
	if len(result.Removed) != 0 {
		t.Errorf("PreviewLifecycle(uninstall) on a fresh root Removed = %v, want none", result.Removed)
	}
}

func TestPreviewLifecycleUnsupportedAction(t *testing.T) {
	if _, err := lifecycle.PreviewLifecycle("teleport", t.TempDir(), setuputil.TestPlanRequest()); err == nil {
		t.Fatal("PreviewLifecycle(teleport) error = nil, want an error")
	}
}

func TestRunInstallThenUninstallRoundTrip(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()

	installed, err := installRuntime(t).Run(context.Background(), "install", root, request)
	if err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	if installed.Outcome != lifecycle.OutcomeCompleted {
		t.Errorf("Run(install) Outcome = %v, want %v", installed.Outcome, lifecycle.OutcomeCompleted)
	}
	if len(installed.Changed) == 0 {
		t.Error("Run(install) Changed is empty, want at least the deployed artifacts")
	}
	if !setup.IsInstalled(root) {
		t.Error("IsInstalled() after Run(install) = false, want true")
	}

	uninstalled, err := (lifecycle.Runtime{}).Run(context.Background(), "uninstall", root, request)
	if err != nil {
		t.Fatalf("Run(uninstall) error = %v", err)
	}
	if uninstalled.Outcome != lifecycle.OutcomeCompleted {
		t.Errorf("Run(uninstall) Outcome = %v, want %v", uninstalled.Outcome, lifecycle.OutcomeCompleted)
	}
	if setup.IsInstalled(root) {
		t.Error("IsInstalled() after Run(uninstall) = true, want false")
	}
}

func TestRunSyncAfterInstall(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	if _, err := installRuntime(t).Run(context.Background(), "install", root, request); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	result, err := installRuntime(t).Run(context.Background(), "sync", root, request)
	if err != nil {
		t.Fatalf("Run(sync) error = %v", err)
	}
	if result.Outcome != lifecycle.OutcomeCompleted {
		t.Errorf("Run(sync) Outcome = %v, want %v", result.Outcome, lifecycle.OutcomeCompleted)
	}
}

func TestNewRuntimeWiresProductionSeams(t *testing.T) {
	runtime := lifecycle.NewRuntime()
	if runtime.OpenCodeHandshake == nil {
		t.Error("NewRuntime() OpenCodeHandshake = nil, want the production handshake wired")
	}
	if runtime.Reload == nil {
		t.Error("NewRuntime() Reload = nil, want the production reload wired")
	}
}

func TestInstallCodegraphInjectsIntoRoot(t *testing.T) {
	root := t.TempDir()
	// InstallCodegraph only writes the MCP entry; it needs the OpenCode
	// config file to already exist as an install would have deployed it.
	configPath := filepath.Join(root, ".config", "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(configPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := lifecycle.InstallCodegraph(context.Background(), root); err != nil {
		t.Fatalf("InstallCodegraph() error = %v", err)
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if len(content) == 0 {
		t.Error("InstallCodegraph() left opencode.json unchanged, want the codegraph MCP entry injected")
	}
}

func TestRunInstallHandshakeFailurePropagates(t *testing.T) {
	root := t.TempDir()
	runtime := lifecycle.Runtime{OpenCodeHandshake: func(context.Context) error { return errors.New("preflight refused") }}
	if _, err := runtime.Run(context.Background(), "install", root, setuputil.TestPlanRequest()); err == nil {
		t.Fatal("Run(install) with a failing handshake error = nil, want an error")
	}
	if _, statErr := os.Stat(filepath.Join(root, ".config")); !os.IsNotExist(statErr) {
		t.Error("Run(install) with a failing handshake wrote files, want the root untouched")
	}
}

// TestRunUninstallRefusesSymlinkedStateDir checks that a .takt-ai symlink
// planted after install cannot redirect the managed codegraph deletion
// outside the root.
func TestRunUninstallRefusesSymlinkedStateDir(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	request := setuputil.TestPlanRequest()
	if _, err := installRuntime(t).Run(context.Background(), "install", root, request); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	victim := filepath.Join(outside, "codegraph", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(victim), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, ".takt-ai")
	if err := os.RemoveAll(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, state); err != nil {
		t.Fatal(err)
	}
	_, err := (lifecycle.Runtime{}).Run(context.Background(), "uninstall", root, request)
	if err == nil || !strings.Contains(err.Error(), "remove managed codegraph") {
		t.Errorf("Run(uninstall) through a symlinked state directory = %v; want the codegraph removal refused", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("outside tree deleted: %v", err)
	}
}

func TestRunRejectsUnsupportedAction(t *testing.T) {
	result, err := (lifecycle.Runtime{}).Run(context.Background(), "remove", t.TempDir(), setup.PlanRequest{})
	if err == nil || !strings.Contains(err.Error(), `unsupported action "remove"`) {
		t.Fatalf("Run() error = %v, want unsupported action", err)
	}
	if len(result.Changed)+len(result.Unchanged)+len(result.Removed)+len(result.Preserved) != 0 {
		t.Fatalf("Run() result = %+v, want zero value", result)
	}
}

// TestRunInstallPersistsCustomInstalledConfig verifies a custom install's chosen components survive on
// disk, so a later partial change can reapply the real configuration instead of the default request.
func TestRunInstallPersistsCustomInstalledConfig(t *testing.T) {
	root := t.TempDir()
	request := setuputil.TestPlanRequest()
	request.Components = []string{"context7"}
	if _, err := installRuntime(t).Run(context.Background(), "install", root, request); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	loaded, err := setup.LoadInstalledConfig(root)
	if err != nil {
		t.Fatalf("LoadInstalledConfig() error = %v", err)
	}
	if !reflect.DeepEqual(loaded, request) {
		t.Fatalf("loaded installed config = %+v, want %+v", loaded, request)
	}
}

// TestRunUninstallRestoresPreExistingMergedConfig verifies that an uninstall without later edits leaves
// a user's pre-existing opencode.json as before the install.
func TestRunUninstallRestoresPreExistingMergedConfig(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, ".config", "opencode", "opencode.json")
	original := []byte("{\n  \"user_setting\": true\n}\n")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	request := setuputil.TestPlanRequest()
	if _, err := installRuntime(t).Run(context.Background(), "install", root, request); err != nil {
		t.Fatalf("install error = %v", err)
	}
	if merged, _ := os.ReadFile(configPath); string(merged) == string(original) {
		t.Fatal("install did not merge into opencode.json; test premise broken")
	}
	result, err := (lifecycle.Runtime{}).Run(context.Background(), "uninstall", root, request)
	if err != nil {
		t.Fatalf("uninstall error = %v", err)
	}
	if !slices.Contains(result.Restored, ".config/opencode/opencode.json") {
		t.Fatalf("restored = %v, want opencode.json", result.Restored)
	}
	if got, _ := os.ReadFile(configPath); string(got) != string(original) {
		t.Fatalf("opencode.json = %s, want the pre-install content", got)
	}
}

// editServers installs, then lets edit change the MCP servers in the
// OpenCode config the way a user would.
func editServers(t *testing.T, root string, edit func(servers map[string]any)) string {
	t.Helper()
	if _, err := installRuntime(t).Run(context.Background(), "install", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("install error = %v", err)
	}
	configPath := filepath.Join(root, ".config", "opencode", "opencode.json")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	edit(config["mcp"].(map[string]any)["servers"].(map[string]any))
	if raw, err = json.Marshal(config); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return configPath
}

func uninstalledServers(t *testing.T, root, configPath string) map[string]any {
	t.Helper()
	if _, err := (lifecycle.Runtime{}).Run(context.Background(), "uninstall", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("uninstall error = %v", err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		MCP struct {
			Servers map[string]any `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("config is not JSON: %v", err)
	}
	return config.MCP.Servers
}

func TestRunUninstallRemovesAnInjectedServerWithTheUserKeysInIt(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		servers[memory.ServerKey].(map[string]any)["timeout"] = 5
		servers["mine"] = map[string]any{"type": "local", "command": []any{"mine"}}
	})
	servers := uninstalledServers(t, root, configPath)
	if _, kept := servers[memory.ServerKey]; kept || servers["mine"] == nil {
		t.Fatalf("servers = %v, want only the user's own server left", servers)
	}
}

func TestRunUninstallKeepsAnInjectedServerTheUserRepointed(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		servers[memory.ServerKey].(map[string]any)["command"] = []any{"my-memory"}
	})
	servers := uninstalledServers(t, root, configPath)
	if server, kept := servers[memory.ServerKey].(map[string]any); !kept || !reflect.DeepEqual(server["command"], []any{"my-memory"}) {
		t.Fatalf("servers = %v, want the user's memory server kept", servers)
	}
}

func TestRunUninstallRemovesTheServersOfAnInstallationWithoutTheirRecord(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		servers["mine"] = map[string]any{"type": "local", "command": []any{"mine"}}
	})
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	config := ".config/opencode/opencode.json"
	entry := manifest.Entries[config]
	delete(entry.Applied, memory.ServerKey)
	delete(entry.Applied, codegraph.ServerKey)
	manifest.Entries[config] = entry
	if err := manifest.Save(root); err != nil {
		t.Fatal(err)
	}
	servers := uninstalledServers(t, root, configPath)
	if servers[memory.ServerKey] != nil || servers[codegraph.ServerKey] != nil || servers["mine"] == nil {
		t.Fatalf("servers = %v, want only the user's own server left", servers)
	}
}

func TestRunSyncKeepsTheUsersEditsOfAnInjectedServer(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		servers[memory.ServerKey].(map[string]any)["disabled"] = true
		servers[codegraph.ServerKey].(map[string]any)["command"] = []any{"my-codegraph"}
	})
	if _, err := installRuntime(t).Run(context.Background(), "sync", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("sync error = %v", err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		MCP struct {
			Servers map[string]map[string]any `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("config is not JSON: %v", err)
	}
	if config.MCP.Servers[memory.ServerKey]["disabled"] != true || !reflect.DeepEqual(config.MCP.Servers[codegraph.ServerKey]["command"], []any{"my-codegraph"}) {
		t.Fatalf("servers = %v, want the disabled memory server and the user's codegraph command kept", config.MCP.Servers)
	}
}

func TestRunUninstallRestoresTheUsersOwnCodegraphServer(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, ".config", "opencode", "opencode.json")
	original := []byte(`{"mcp":{"servers":{"codegraph":{"type":"local","command":["my-codegraph"]}}}}`)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := installRuntime(t).Run(context.Background(), "install", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("install error = %v", err)
	}
	if _, err := (lifecycle.Runtime{}).Run(context.Background(), "uninstall", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("uninstall error = %v", err)
	}
	if got, _ := os.ReadFile(configPath); string(got) != string(original) {
		t.Fatalf("opencode.json = %s, want the user's own codegraph server back", got)
	}
}

func readServers(t *testing.T, configPath string) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		MCP struct {
			Servers map[string]map[string]any `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("config is not JSON: %v", err)
	}
	return config.MCP.Servers
}

func TestRestoreMemoryAndCodegraphOverwriteDriftWhileSyncPreservesIt(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		for _, key := range []string{memory.ServerKey, codegraph.ServerKey} {
			entry := servers[key].(map[string]any)
			entry["disabled"] = true
			entry["command"] = []any{"custom-" + key}
			entry["timeout"] = 5
		}
		servers["mine"] = map[string]any{"type": "local", "command": []any{"mine"}}
	})

	if err := lifecycle.InjectMemory(root); err != nil {
		t.Fatalf("InjectMemory() error = %v", err)
	}
	if err := lifecycle.InstallCodegraph(context.Background(), root); err != nil {
		t.Fatalf("InstallCodegraph() error = %v", err)
	}
	servers := readServers(t, configPath)
	if servers[memory.ServerKey]["disabled"] != true || servers[codegraph.ServerKey]["disabled"] != true {
		t.Fatalf("sync injection overwrote disabled=true: %v", servers)
	}

	changed, err := lifecycle.RestoreMemory(root)
	if err != nil || !changed {
		t.Fatalf("RestoreMemory() = (%v, %v), want (true, nil)", changed, err)
	}
	servers = readServers(t, configPath)
	if servers[memory.ServerKey]["disabled"] != false || servers[memory.ServerKey]["timeout"] != float64(5) {
		t.Fatalf("after RestoreMemory, takt_memory = %v, want disabled=false and timeout=5", servers[memory.ServerKey])
	}
	if servers[codegraph.ServerKey]["disabled"] != true {
		t.Fatalf("RestoreMemory touched codegraph = %v", servers[codegraph.ServerKey])
	}
	if changedAgain, err := lifecycle.RestoreMemory(root); err != nil || changedAgain {
		t.Fatalf("second RestoreMemory() = (%v, %v), want (false, nil)", changedAgain, err)
	}

	resolvedCodegraph, err := exec.LookPath("codegraph")
	if err != nil {
		t.Fatal(err)
	}
	changed, err = lifecycle.RestoreCodegraph(context.Background(), root)
	if err != nil || !changed {
		t.Fatalf("RestoreCodegraph() = (%v, %v), want (true, nil)", changed, err)
	}
	servers = readServers(t, configPath)
	wantCmd := []any{resolvedCodegraph, "serve", "--mcp"}
	if servers[codegraph.ServerKey]["disabled"] != false || !reflect.DeepEqual(servers[codegraph.ServerKey]["command"], wantCmd) || servers[codegraph.ServerKey]["timeout"] != float64(5) {
		t.Fatalf("after RestoreCodegraph, codegraph = %v, want disabled=false, command=%v, timeout=5", servers[codegraph.ServerKey], wantCmd)
	}
	if changedAgain, err := lifecycle.RestoreCodegraph(context.Background(), root); err != nil || changedAgain {
		t.Fatalf("second RestoreCodegraph() = (%v, %v), want (false, nil)", changedAgain, err)
	}

	afterUninstall := uninstalledServers(t, root, configPath)
	if afterUninstall[memory.ServerKey] != nil || afterUninstall[codegraph.ServerKey] != nil || afterUninstall["mine"] == nil {
		t.Fatalf("servers after uninstall = %v, want only mine kept", afterUninstall)
	}
}

func TestLegacyUninstallCancellationRetryAndReAddedServer(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		servers["mine"] = map[string]any{"type": "local", "command": []any{"mine"}}
	})
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	cfgRel := ".config/opencode/opencode.json"
	entry := manifest.Entries[cfgRel]
	entry.Applied = nil
	manifest.Entries[cfgRel] = entry
	if err := manifest.Save(root); err != nil {
		t.Fatal(err)
	}

	var triggerPath string
	for path := range manifest.Entries {
		if path != cfgRel && path != model.ArchifyManagedMarkerKey {
			triggerPath = path
			break
		}
	}
	if triggerPath == "" {
		t.Fatal("expected at least one non-config managed artifact")
	}

	ctx := cancelOnceGone{Context: context.Background(), path: filepath.Join(root, filepath.FromSlash(triggerPath))}
	cancelled, err := (lifecycle.Runtime{}).Run(ctx, "uninstall", root, setuputil.TestPlanRequest())
	if err != nil {
		t.Fatalf("cancelled Run(uninstall) error = %v, want nil", err)
	}
	if cancelled.Outcome != lifecycle.OutcomeCancelledPartial || !slices.Contains(cancelled.NotApplied, cfgRel) {
		t.Fatalf("cancelled outcome = %v, NotApplied = %v; want partial with %s pending", cancelled.Outcome, cancelled.NotApplied, cfgRel)
	}
	if !setup.IsInstalled(root) {
		t.Fatal("cancelled uninstall forgot the installation")
	}
	servers := readServers(t, configPath)
	if servers[memory.ServerKey] == nil || servers[codegraph.ServerKey] == nil || servers["mine"] == nil {
		t.Fatalf("servers after cancelled uninstall = %v, want takt_memory, codegraph, and mine still present", servers)
	}

	retried, err := (lifecycle.Runtime{}).Run(context.Background(), "uninstall", root, setuputil.TestPlanRequest())
	if err != nil {
		t.Fatalf("retry Run(uninstall) error = %v", err)
	}
	if retried.Outcome != lifecycle.OutcomeCompleted || !slices.Contains(retried.Changed, cfgRel) {
		t.Fatalf("retry outcome = %v, Changed = %v; want completed with %s changed", retried.Outcome, retried.Changed, cfgRel)
	}
	if setup.IsInstalled(root) {
		t.Fatal("installation still recorded after retry completed")
	}
	servers = readServers(t, configPath)
	if servers[memory.ServerKey] != nil || servers[codegraph.ServerKey] != nil || servers["mine"] == nil {
		t.Fatalf("servers after retry = %v, want only mine left", servers)
	}

	// Re-adding a server with the same key after uninstall must stay untouched on a subsequent uninstall.
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["mcp"].(map[string]any)["servers"].(map[string]any)[memory.ServerKey] = map[string]any{
		"type":    "local",
		"command": []any{"user-memory"},
	}
	updated, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, updated, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (lifecycle.Runtime{}).Run(context.Background(), "uninstall", root, setuputil.TestPlanRequest()); err != nil {
		t.Fatalf("subsequent Run(uninstall) error = %v", err)
	}
	servers = readServers(t, configPath)
	if servers[memory.ServerKey] == nil || servers["mine"] == nil {
		t.Fatalf("servers after re-add uninstall = %v, want user-added %s and mine untouched", servers, memory.ServerKey)
	}
}
