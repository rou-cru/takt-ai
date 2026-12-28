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
	if len(result.Changed)+len(result.Unchanged)+len(result.Uninstall.Removed)+len(result.Uninstall.Preserved) != 0 {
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
	if !slices.Contains(result.Uninstall.Restored, ".config/opencode/opencode.json") {
		t.Fatalf("restored = %v, want opencode.json", result.Uninstall.Restored)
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
	edit(setuputil.Object(t, config, "mcp", "servers"))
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
		setuputil.Object(t, servers, memory.ServerKey)["timeout"] = 5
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
		setuputil.Object(t, servers, memory.ServerKey)["command"] = []any{"my-memory"}
	})
	servers := uninstalledServers(t, root, configPath)
	if server, kept := servers[memory.ServerKey].(map[string]any); !kept || !reflect.DeepEqual(server["command"], []any{"my-memory"}) {
		t.Fatalf("servers = %v, want the user's memory server kept", servers)
	}
}

func TestRunSyncKeepsTheUsersEditsOfAnInjectedServer(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		setuputil.Object(t, servers, memory.ServerKey)["disabled"] = true
		setuputil.Object(t, servers, codegraph.ServerKey)["command"] = []any{"my-codegraph"}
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
			entry := setuputil.Object(t, servers, key)
			entry["disabled"] = true
			entry["command"] = []any{"custom-" + key}
			entry["timeout"] = 5
		}
		servers["mine"] = map[string]any{"type": "local", "command": []any{"mine"}}
	})

	if err := lifecycle.InjectMemory(root); err != nil {
		t.Fatalf("InjectMemory() error = %v", err)
	}
	resolvedCodegraph, err := exec.LookPath("codegraph")
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.InjectCodegraph(root, resolvedCodegraph); err != nil {
		t.Fatalf("InjectCodegraph() error = %v", err)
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

// A user's own MCP server under a name Takt registers shows in the plan. Keeping the conflict keeps only
// that server, through the install and every later sync: Takt's fields and its other server still deploy.
func TestInstallKeepingTheAdoptionKeepsOnlyTheUsersServer(t *testing.T) {
	root := t.TempDir()
	config := model.OpenCodeConfigRelativePath
	configPath := filepath.Join(root, config)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(`{"mcp":{"servers":{"codegraph":{"command":["mine"]}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	request := setuputil.TestPlanRequest()
	preview, err := lifecycle.PreviewLifecycle("install", root, request)
	if err != nil {
		t.Fatal(err)
	}
	installPreview, ok := preview.(lifecycle.InstallPreview)
	if !ok {
		t.Fatalf("preview is %T, want lifecycle.InstallPreview", preview)
	}
	conflicts := installPreview.Conflicts
	if !slices.ContainsFunc(conflicts, func(c setup.ConflictEntry) bool {
		return c.Path == config && slices.Equal(c.Fields, []string{"/mcp/servers/codegraph"})
	}) {
		t.Fatalf("conflicts = %+v, want the adopted codegraph server", conflicts)
	}
	if _, err := installRuntime(t).Run(context.Background(), "install", root, request, config); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	check := func(action string) {
		t.Helper()
		raw, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		var deployed map[string]any
		if err := json.Unmarshal(raw, &deployed); err != nil {
			t.Fatalf("config is not JSON: %v", err)
		}
		if deployed["agents"] == nil {
			t.Errorf("after %s, config = %s, want Takt's agents deployed", action, raw)
		}
		servers := readServers(t, configPath)
		if !reflect.DeepEqual(servers[codegraph.ServerKey], map[string]any{"command": []any{"mine"}}) || servers[memory.ServerKey] == nil {
			t.Errorf("after %s, servers = %v, want the user's codegraph kept and takt_memory injected", action, servers)
		}
	}
	check("install")
	if _, err := installRuntime(t).Run(context.Background(), "sync", root, request); err != nil {
		t.Fatalf("Run(sync) error = %v", err)
	}
	check("sync")
}

// Keeping a managed config's unrelated conflict still refreshes Takt's MCP servers.
func TestInstallKeepingAManagedConfigStillInjectsTheServers(t *testing.T) {
	root := t.TempDir()
	configPath := editServers(t, root, func(servers map[string]any) {
		delete(servers, memory.ServerKey)
	})
	if _, err := installRuntime(t).Run(context.Background(), "install", root, setuputil.TestPlanRequest(), model.OpenCodeConfigRelativePath); err != nil {
		t.Fatalf("Run(install) error = %v", err)
	}
	if servers := readServers(t, configPath); servers[memory.ServerKey] == nil {
		t.Fatalf("servers = %v, want takt_memory injected into the kept config", servers)
	}
}
