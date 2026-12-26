package opencode_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// integration runs one of the plugin's bun integration tests (assets/integration) with the
// rendered plugin bound to the real CLI, against the real memory service.
func integration(t *testing.T, file string, env ...string) {
	t.Helper()
	bin := buildCLI(t)
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Fatal("plugin integration tests require bun on PATH (use -short to skip)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	// The bun run of the host suite ignores assets/integration; this one names it.
	cmd := exec.CommandContext(ctx, bun, "test", "--path-ignore-patterns=node_modules/**", file)
	cmd.Dir = "assets"
	cmd.Env = append(nativeHost(t, t.TempDir()), append(env, "TAKT_TEST_BINARY="+bin)...)
	// The preload renders the plugins with go run; the scenario's HOME must not
	// relocate Go's caches into the temporary tree.
	caches, err := exec.Command("go", "env", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	dirs := strings.Split(strings.TrimSpace(string(caches)), "\n")
	cmd.Env = append(cmd.Env, "GOMODCACHE="+dirs[0], "GOCACHE="+dirs[1])
	startMemory(t, bin, cmd.Env)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", file, err, out)
	}
}

// Only native OpenCode and the CodeGraph index transport are doubles. Every
// admission, assignment, gate adoption, read, verdict and consolidation runs
// the rendered plugin against a fresh CLI process and durable core/history.
func TestRenderedVFSUsesLiveAuthorities(t *testing.T) {
	integration(t, "integration/ssot.test.ts")
}

// Faults are injected only at the persisted-state/host boundary. The rendered
// plugin and all operation, ownership, repair and admission decisions are real.
func TestRenderedNormalFlowRepairsUseRealCLI(t *testing.T) {
	integration(t, "integration/flow-recovery.test.ts", "TAKT_OPENCODE_URL=http://127.0.0.1:4096")
}

// buildCLI builds the CLI and points the memory service it and the scenario
// share at a fresh directory (MemoryDir sets TAKT_MEMORY_DIR) before the
// scenario's environment is taken.
func buildCLI(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("rendered plugin and real CLI integration")
	}
	testutil.MemoryDir(t)
	bin := filepath.Join(t.TempDir(), "takt-ai")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cli").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	return bin
}

func startMemory(t *testing.T, bin string, env []string) {
	t.Helper()
	init := exec.Command(bin, "memory", "start", "--init")
	init.Env = env
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("memory start --init: %v\n%s", err, out)
	}
}

// nativeHost exposes the scripted plugin host through OpenCode's CLI too.
// A native interrupt leaves an observable marker for the host wait.
func nativeHost(t *testing.T, dir string) []string {
	t.Helper()
	const script = `#!/bin/sh
if [ "$1" != "api" ]; then exit 1; fi
shift
if [ "$1" = "--server" ]; then
 if [ -z "$2" ]; then exit 1; fi
 shift 2
fi
case "$1 $2" in
 "GET /api/info") printf '{"version":"2.6.5","pid":%s,"hostname":"%s"}' "$HOST_PID" "$HOST_NAME" ;;
 "GET "/api/experimental/job\?*) echo '{"data":[]}' ;;
 "POST "/api/session/stuck-child/interrupt*) touch "$HOME/interrupted"; echo '{"interrupted":true}' ;;
 *) exit 1 ;;
esac
`
	testutil.WriteFakeTool(t, dir, "opencode", script)
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	var baseEnv []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "TAKT_OPENCODE_URL=") {
			baseEnv = append(baseEnv, entry)
		}
	}
	return append(baseEnv, "HOME="+filepath.Join(dir, "home"), "HOST_NAME="+host, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
