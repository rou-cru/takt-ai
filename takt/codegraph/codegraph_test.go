package codegraph_test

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

	"github.com/rou-cru/takt-ai/takt/codegraph"
	"github.com/rou-cru/takt-ai/takt/model"
	setuputil "github.com/rou-cru/takt-ai/takt/setup/testutil"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// recorder is a codegraph double on disk: it appends its working directory and
// arguments to the returned log, then runs body.
func recorder(t *testing.T, body string) (binary, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "calls")
	binary = testutil.WriteFakeTool(t, dir, "codegraph", "#!/bin/sh\necho \"$PWD|$*\" >> \""+log+"\"\n"+body+"\n")
	return binary, log
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestEnsureIndexedInitializesBeforeReadyAndIsIdempotent(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary, log := recorder(t, `if [ "$1" = status ]; then
  if [ -d "$2/.codegraph" ]; then echo ready; else echo "Not initialized"; fi
  exit 0
fi
/bin/mkdir "$3/.codegraph" && echo initialized`)

	if err := codegraph.EnsureIndexed(context.Background(), binary, workspace); err != nil {
		t.Fatal(err)
	}
	if err := codegraph.EnsureIndexed(context.Background(), binary, workspace); err != nil {
		t.Fatal(err)
	}
	status, init := workspace+"|status "+workspace, workspace+"|init --yes "+workspace
	if got, want := calls(t, log), []string{status, init, status, status}; !slices.Equal(got, want) {
		t.Fatalf("command order = %q, want %q", got, want)
	}
}

func TestEnsureIndexedDoesNotResetBrokenExistingIndex(t *testing.T) {
	workspace := t.TempDir()
	if err := os.Mkdir(filepath.Join(workspace, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	binary, log := recorder(t, "echo database corrupt\nexit 1")
	if err := codegraph.EnsureIndexed(context.Background(), binary, workspace); err == nil || !strings.Contains(err.Error(), "database corrupt") {
		t.Fatalf("EnsureIndexed error = %v, want existing-index diagnosis", err)
	}
	if got := calls(t, log); len(got) != 1 {
		t.Fatalf("commands = %q, want no destructive re-init", got)
	}
}

func TestEnsureIndexedRefusesHomeBeforeRunningCodegraph(t *testing.T) {
	home := t.TempDir()
	workspaceAlias := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(home, workspaceAlias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	binary, log := recorder(t, "exit 0")

	for _, workspace := range []string{home, workspaceAlias} {
		err := codegraph.EnsureIndexed(context.Background(), binary, workspace)
		if err == nil || !strings.Contains(err.Error(), "refusing to initialize CodeGraph in home directory") {
			t.Errorf("EnsureIndexed(%q) error = %v, want home-directory refusal", workspace, err)
		}
	}
	if got := calls(t, log); len(got) != 0 {
		t.Fatalf("CodeGraph commands = %q, want none for HOME or its symlink", got)
	}
}

func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	return dir
}

func TestResolveAcceptsOnlyCompatibleVersions(t *testing.T) {
	for version, want := range map[string]bool{"1.6.1": false, "1.6.2": false, "1.6.4": false, "1.6.6": false, "1.6.7": true, "2.0.0": true, "1.3.1": false, "1.5.9": false, "1.0.0": false, "0.9.9": false, "dev": false, "1.6.0-beta": false, "": false} {
		t.Run(version, func(t *testing.T) {
			bin := isolate(t)
			testutil.WriteFakeTool(t, bin, "codegraph", "#!/bin/sh\necho \""+version+"\"\n")
			got, found := codegraph.Resolve(t.TempDir())
			if found != want || (found && got != filepath.Join(bin, "codegraph")) {
				t.Fatalf("Resolve with codegraph %q on PATH = %q, %v; want found %v", version, got, found, want)
			}
		})
	}
}

func TestAcquireInstallsPinnedPackageWithNpm(t *testing.T) {
	root := t.TempDir()
	bin := isolate(t)
	managed, log := codegraph.ManagedBinaryPath(root), filepath.Join(bin, "npm-args")
	testutil.WriteFakeTool(t, bin, "npm", `#!/bin/sh
echo "$*" > "`+log+`"
/bin/mkdir -p "`+filepath.Dir(managed)+`"
echo "#!/bin/sh" > "`+managed+`"
echo "echo `+codegraph.CodegraphVersion+`" >> "`+managed+`"
/bin/chmod +x "`+managed+`"
`)
	got, err := codegraph.Acquire(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got != managed {
		t.Fatalf("Acquire = %q, want %q", got, managed)
	}
	args := strings.TrimSpace(read(t, log))
	if !strings.HasPrefix(args, "ci ") || !strings.Contains(args, "--prefix "+codegraph.ManagedPrefix(root)) {
		t.Fatalf("npm args = %q, want a lockfile install into the managed prefix", args)
	}
}

// The lockfile npm installs from pins the package and every bundle by integrity, at the one version.
func TestAcquireWritesTheLockfileOfThePinnedVersion(t *testing.T) {
	root := t.TempDir()
	bin := isolate(t)
	managed := codegraph.ManagedBinaryPath(root)
	testutil.WriteFakeTool(t, bin, "npm", `#!/bin/sh
/bin/mkdir -p "`+filepath.Dir(managed)+`"
echo "#!/bin/sh" > "`+managed+`"
echo "echo `+codegraph.CodegraphVersion+`" >> "`+managed+`"
/bin/chmod +x "`+managed+`"
`)
	if _, err := codegraph.Acquire(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Packages map[string]struct {
			Version      string            `json:"version"`
			Integrity    string            `json:"integrity"`
			Dependencies map[string]string `json:"dependencies"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(codegraph.ManagedPrefix(root), "package-lock.json"))), &lock); err != nil {
		t.Fatal(err)
	}
	if got := lock.Packages[""].Dependencies["@colbymchenry/codegraph"]; got != codegraph.CodegraphVersion {
		t.Errorf("locked dependency = %q, want %q", got, codegraph.CodegraphVersion)
	}
	for name, pkg := range lock.Packages {
		if name != "" && (pkg.Version != codegraph.CodegraphVersion || !strings.HasPrefix(pkg.Integrity, "sha512-")) {
			t.Errorf("%s = %+v, want version %s with a sha512 integrity", name, pkg, codegraph.CodegraphVersion)
		}
	}
	if len(lock.Packages) < 2 {
		t.Errorf("lock lists %d packages, want the package and its platform bundles", len(lock.Packages))
	}
}

func TestAcquireFailsWithoutNpm(t *testing.T) {
	isolate(t)
	if _, err := codegraph.Acquire(context.Background(), t.TempDir()); err == nil {
		t.Fatal("Acquire without npm succeeded")
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInjectOpenCodeKeepsUserKeys(t *testing.T) {
	home := t.TempDir()
	path := model.OpenCodeConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"theme":"x","mcp":{"servers":{"other":{"type":"remote"}}}}`
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := codegraph.Inject(home, "/abs/codegraph", nil); err != nil {
		t.Fatal(err)
	}
	got := read(t, path)
	if !strings.Contains(got, `"theme"`) || !strings.Contains(got, `"other"`) || !strings.Contains(got, "/abs/codegraph") || strings.Count(got, `"codegraph"`) != 1 {
		t.Fatalf("config = %s", got)
	}
	if !strings.Contains(got, `"servers"`) {
		t.Fatalf("codegraph must land under mcp.servers: %s", got)
	}
}

func TestRestoreOpenCodeRestoresDriftedFieldsWhileKeepingUserKeys(t *testing.T) {
	home := t.TempDir()
	path := model.OpenCodeConfigPath(home)
	initial, err := codegraph.Inject(home, "/abs/codegraph", nil)
	if err != nil {
		t.Fatal(err)
	}

	var cfg map[string]any
	if err := json.Unmarshal([]byte(read(t, path)), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["theme"] = "x"
	servers := setuputil.Object(t, cfg, model.MCPKeyOpenCode, model.MCPServersKeyOpenCode)
	entry := setuputil.Object(t, servers, codegraph.ServerKey)
	entry["disabled"] = true
	entry["command"] = []any{"/user/codegraph"}
	entry["type"] = "remote"
	entry["timeout"] = 5000
	drifted, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, drifted, 0o644); err != nil {
		t.Fatal(err)
	}

	restored, err := codegraph.Restore(home, "/abs/codegraph", initial.Fields)
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if !restored.Changed {
		t.Fatal("Restore() Changed = false, want true")
	}

	var after map[string]any
	if err := json.Unmarshal([]byte(read(t, path)), &after); err != nil {
		t.Fatal(err)
	}
	if after["theme"] != "x" {
		t.Fatalf("theme = %v, want x", after["theme"])
	}
	gotEntry := setuputil.Object(t, after, model.MCPKeyOpenCode, model.MCPServersKeyOpenCode, codegraph.ServerKey)
	if gotEntry["disabled"] != false || gotEntry["type"] != "local" || !reflect.DeepEqual(gotEntry["command"], []any{"/abs/codegraph", "serve", "--mcp"}) {
		t.Fatalf("restored codegraph entry = %v, want disabled=false, type=local, command=[/abs/codegraph serve --mcp]", gotEntry)
	}
	if gotEntry["timeout"] != float64(5000) {
		t.Fatalf("user-added key timeout = %v, want 5000", gotEntry["timeout"])
	}

	again, err := codegraph.Restore(home, "/abs/codegraph", restored.Fields)
	if err != nil {
		t.Fatalf("second Restore() error = %v", err)
	}
	if again.Changed {
		t.Fatal("second Restore() Changed = true, want false")
	}
}
