package main_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/memory/embed"
	"github.com/rou-cru/takt-ai/takt/setup"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	skillsutil "github.com/rou-cru/takt-ai/takt/skills/testutil"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// TestMain puts fake opencode, codegraph and npm first on PATH, so setup never touches the host
// tools or the network, and lets this test binary act as the memory owner that memory.Ensure launches.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakeTools(m))
}

// TestRunWithoutTerminalRefusesTUI verifies the TUI refuses to start without a terminal.
func TestRunWithoutTerminalRefusesTUI(t *testing.T) {
	res := newSession(t, buildTaktAI(t)).run()
	if res.code == 0 {
		t.Fatal("takt-ai without a terminal succeeded")
	}
	if !strings.Contains(res.stderr, "Usage:") || !strings.Contains(res.stderr, "requires a terminal") {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

// TestRunVersionPrintsResolvedVersion verifies every version flag prints the resolved version.
func TestRunVersionPrintsResolvedVersion(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	for _, arg := range []string{"version", "--version", "-v"} {
		t.Run(arg, func(t *testing.T) {
			res := s.run(arg)
			if res.code != 0 || !strings.HasPrefix(res.stdout, "takt-ai ") || res.stderr != "" {
				t.Errorf("%s = %+v, want the version line", arg, res)
			}
		})
	}
}

// installPayload is the plan request the install tests send, with the selected components set when given.
func installPayload(t *testing.T, components ...string) string {
	t.Helper()
	payload, err := json.Marshal(setuputil.TestPlanRequest())
	if err != nil {
		t.Fatal(err)
	}
	if components == nil {
		return string(payload)
	}
	var request setup.PlanRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		t.Fatal(err)
	}
	request.Components = components
	payload, err = json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
}

// TestRunLifecycleDeploysAndRemovesSkills verifies skills deploy, survive sync edits, and uninstall cleanly.
func TestRunLifecycleDeploysAndRemovesSkills(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	root := t.TempDir()
	skillPath, embedded := skillsutil.FirstSkill(t)
	skillFile := filepath.Join(root, filepath.FromSlash(skillPath))
	payload := installPayload(t)

	if res := s.runIn(payload, "setup", "install", "--root", root, "--yes"); res.code != 0 {
		t.Fatalf("install exited %d: %s", res.code, res.stderr)
	}
	if _, err := os.Stat(skillFile); err != nil {
		t.Fatalf("deployed skill file: %v", err)
	}
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	entry, ok := manifest.Entries[skillPath]
	if !ok || !slices.Contains(entry.Targets, setup.OwnershipTarget("skills")) {
		t.Fatalf("manifest entry for %q = %+v, want skills ownership", skillPath, entry)
	}

	local := append(append([]byte(nil), embedded...), []byte("\nlocal edit")...)
	if err := os.WriteFile(skillFile, local, 0o644); err != nil {
		t.Fatal(err)
	}
	res := s.runIn(payload, "setup", "sync", "--root", root, "--yes", "--json")
	if res.code != 0 {
		t.Fatalf("sync exited %d: %s", res.code, res.stderr)
	}
	var syncResult setup.DeploymentResult
	if err := json.Unmarshal([]byte(res.stdout), &syncResult); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(syncResult.Changed, skillPath) {
		t.Fatalf("sync changed = %v, want locally modified skill preserved", syncResult.Changed)
	}
	current, err := os.ReadFile(skillFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(current, local) {
		t.Fatal("sync did not preserve the locally modified skill content")
	}

	// Uninstall preserves locally modified managed files, so restore the
	// embedded content before uninstalling.
	if err := os.WriteFile(skillFile, embedded, 0o644); err != nil {
		t.Fatal(err)
	}
	// The CLI leaves a memory store's retain-or-discard decision to the TUI (PR-INS-42), so this
	// uninstall runs where no store exists.
	s.env = append(s.env, memory.EnvDir+"="+filepath.Join(t.TempDir(), "absent"))
	if res := s.runIn("{}", "setup", "uninstall", "--root", root, "--yes"); res.code != 0 {
		t.Fatalf("uninstall exited %d: %s", res.code, res.stderr)
	}
	if _, err := os.Stat(skillFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("skill file after uninstall stat error = %v, want removed", err)
	}
}

// TestRunInstallBlocksOnAFileOnlyTheTUICanDecide verifies a user's own file at a managed path is reported, not overwritten.
func TestRunInstallBlocksOnAFileOnlyTheTUICanDecide(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	root := t.TempDir()
	owned := filepath.Join(".config", "opencode", "takt", "agents", "takt", "PERSONA.md")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, owned)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, owned), []byte("my own persona"), 0o644); err != nil {
		t.Fatal(err)
	}
	requireRefusal(t, s.runIn(installPayload(t), "setup", "install", "--root", root, "--yes"), owned)
	if got, err := os.ReadFile(filepath.Join(root, owned)); err != nil || string(got) != "my own persona" {
		t.Fatalf("the refused install touched the file: %q, %v", got, err)
	}
}

// TestRunInstallRejectsUnknownRequestFields verifies typos in the request fail instead of being ignored.
func TestRunInstallRejectsUnknownRequestFields(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	if res := s.runIn(`{"components":["context7"],"bogus":true}`, "setup", "install", "--root", t.TempDir(), "--yes"); res.code == 0 {
		t.Fatal("install accepted an unknown request field")
	}
}

// TestRunInstallDeploysSelectedComponents verifies chosen components land in the right files.
func TestRunInstallDeploysSelectedComponents(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	root := t.TempDir()
	if res := s.runIn(installPayload(t, "context7"), "setup", "install", "--root", root, "--yes"); res.code != 0 {
		t.Fatalf("install exited %d: %s", res.code, res.stderr)
	}

	config, err := os.ReadFile(filepath.Join(root, ".config", "opencode", "opencode.json"))
	if err != nil {
		t.Fatalf("read opencode.json: %v", err)
	}
	if !bytes.Contains(config, []byte(`"context7"`)) {
		t.Fatalf("opencode.json missing the selected component:\n%s", config)
	}
	if _, err := os.Stat(filepath.Join(root, ".config", "opencode", "plugins", "takt-dag", "tui.tsx")); err != nil {
		t.Errorf("deployed component artifact: %v", err)
	}
	cli, err := os.ReadFile(filepath.Join(root, ".config", "opencode", "cli.json"))
	if err != nil || !bytes.Contains(cli, []byte(`"attention"`)) {
		t.Errorf("cli.json must carry the attention settings OpenCode V2 reads there: %v\n%s", err, cli)
	}
}

// TestUninstallWithAMemoryStoreIsRefusedBeforeMutation proves the CLI leaves the retain-or-discard
// decision to the TUI (PR-INS-42, PR-INS-43): it fails naming the store and touches nothing.
func TestUninstallWithAMemoryStoreIsRefusedBeforeMutation(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	res := s.runIn("{}", "setup", "uninstall", "--root", t.TempDir(), "--yes")
	out := res.stdout + res.stderr
	if res.code == 0 {
		t.Fatalf("uninstall with a store succeeded:\n%s", out)
	}
	store := filepath.Join(s.memoryDir, memory.StoreFile)
	if !strings.Contains(out, store) || !strings.Contains(out, "TUI") {
		t.Fatalf("refusal does not name the store and the TUI:\n%s", out)
	}
	if _, err := os.Stat(store); err != nil {
		t.Fatalf("the store was touched: %v", err)
	}
}

// TestUninstallWithASetAsideMemoryIsRefusedBeforeMutation proves a memory an earlier uninstall left set
// aside needs the same TUI decision as a live store: a CLI retry cannot discard it.
func TestUninstallWithASetAsideMemoryIsRefusedBeforeMutation(t *testing.T) {
	s := newSession(t, buildTaktAI(t))
	dir := filepath.Join(t.TempDir(), "memory")
	setAside := filepath.Join(dir+".removed-1", memory.StoreFile)
	if err := os.MkdirAll(filepath.Dir(setAside), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setAside, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The later value wins: the configured memory directory has no live store, only the set-aside copy.
	s.env = append(s.env, memory.EnvDir+"="+dir)
	res := s.runIn("{}", "setup", "uninstall", "--root", t.TempDir(), "--yes")
	out := res.stdout + res.stderr
	if res.code == 0 {
		t.Fatalf("uninstall with a set-aside memory succeeded:\n%s", out)
	}
	if !strings.Contains(out, filepath.Dir(setAside)) || !strings.Contains(out, "TUI") {
		t.Fatalf("refusal does not name the set-aside memory and the TUI:\n%s", out)
	}
	if data, err := os.ReadFile(setAside); err != nil || string(data) != "kept" {
		t.Fatalf("the set-aside memory was touched: %q, %v", data, err)
	}
}

// TestUninstallReportsUnfinishedCleanupInsteadOfCompleting verifies an uninstall that could not finish
// part of its cleanup names it, exits nonzero and never announces completion (PR-INS-10, PR-INS-34).
func TestUninstallReportsUnfinishedCleanupInsteadOfCompleting(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a directory mode does not stop root from removing the memory model")
	}
	for _, asJSON := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "json"}[asJSON], func(t *testing.T) {
			s := newSession(t, buildTaktAI(t))
			root := t.TempDir()
			if res := s.runIn(installPayload(t), "setup", "install", "--root", root, "--yes"); res.code != 0 {
				t.Fatalf("install exited %d: %s", res.code, res.stderr)
			}
			// The model's parent directory refuses the removal of the model, a cleanup step uninstall cannot finish.
			parent := filepath.Dir(embed.ModelDir(root))
			if err := os.Chmod(parent, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
			s.env = append(s.env, memory.EnvDir+"="+filepath.Join(t.TempDir(), "absent"))
			args := []string{"setup", "uninstall", "--root", root, "--yes"}
			if asJSON {
				args = append(args, "--json")
			}
			res := s.runIn("{}", args...)
			if res.code != 1 {
				t.Fatalf("uninstall exited %d, want 1: %s%s", res.code, res.stdout, res.stderr)
			}
			if asJSON {
				var uninstalled setup.UninstallResult
				if err := json.Unmarshal([]byte(res.stdout), &uninstalled); err != nil {
					t.Fatal(err)
				}
				if len(uninstalled.Incomplete) != 1 || uninstalled.Incomplete[0].Subject != texts.IncompleteMemoryModelSubject {
					t.Fatalf("incomplete = %+v, want the memory model", uninstalled.Incomplete)
				}
				return
			}
			if strings.Contains(res.stdout, "Uninstall complete") || !strings.Contains(res.stdout, "Uninstall incomplete") || !strings.Contains(res.stdout, "[incomplete] "+texts.IncompleteMemoryModelSubject+": ") {
				t.Fatalf("stdout = %q, want the unfinished cleanup named and no completion", res.stdout)
			}
		})
	}
}
