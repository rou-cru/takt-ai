package opencode_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/tui/testutil"
)

// Only native OpenCode and the CodeGraph index transport are doubles. Every
// admission, assignment, gate adoption, read, verdict and consolidation runs
// the rendered plugin against a fresh CLI process and durable core/history.
func TestRenderedVFSUsesLiveAuthorities(t *testing.T) {
	if testing.Short() {
		t.Skip("rendered plugin and real CLI integration")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "takt-ai")
	cmd := exec.Command("go", "build", "-o", bin, "../../cli")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	write := func(path string, data []byte) {
		t.Helper()
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", []byte(`{"type":"module"}`))
	write("takt-vfs.ts", opencode.TaktVFSPluginArtifact(bin, true).Content)
	write("node_modules/@opencode/plugin/package.json", []byte(`{"type":"module","exports":"./index.js"}`))
	write("node_modules/@opencode/plugin/index.js", []byte(`export const Plugin = { define: d => d }`))
	data, err := os.ReadFile("testdata/ssot.mjs")
	if err != nil {
		t.Fatal(err)
	}
	write("ssot.mjs", data)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// MemoryDir sets TAKT_MEMORY_DIR, so the CLI and the fixture share one service the CLI launches.
	memoryDir := testutil.MemoryDir(t)
	cmd = exec.CommandContext(ctx, node, "ssot.mjs", bin)
	cmd.Dir = dir
	cmd.Env = nativeHost(t, dir)
	init := exec.CommandContext(ctx, bin, "memory", "start", "--init")
	init.Env = cmd.Env
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("memory start --init in %s: %v\n%s", memoryDir, err, out)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("SSoT rendered integration: %v\n%s", err, out)
	}
}

// Faults are injected only at the persisted-state/host boundary. The rendered
// plugin and all operation, ownership, repair and admission decisions are real.
func TestRenderedNormalFlowRepairsUseRealCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("rendered plugin and real CLI fault scenarios")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "takt-ai")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cli").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	write := func(path string, data []byte) {
		t.Helper()
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", []byte(`{"type":"module"}`))
	write("takt-vfs.ts", opencode.TaktVFSPluginArtifact(bin, true).Content)
	write("node_modules/@opencode/plugin/package.json", []byte(`{"type":"module","exports":"./index.js"}`))
	write("node_modules/@opencode/plugin/index.js", []byte(`export const Plugin={define:d=>d}`))
	data, err := os.ReadFile("testdata/flow-recovery.mjs")
	if err != nil {
		t.Fatal(err)
	}
	write("flow-recovery.mjs", data)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	memoryDir := testutil.MemoryDir(t)
	cmd := exec.CommandContext(ctx, node, "flow-recovery.mjs", bin)
	cmd.Dir = dir
	cmd.Env = append(nativeHost(t, dir), "TAKT_OPENCODE_URL=http://127.0.0.1:4096")
	init := exec.CommandContext(ctx, bin, "memory", "start", "--init")
	init.Env = cmd.Env
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("memory start --init in %s: %v\n%s", memoryDir, err, out)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("normal flow recovery integration: %v\n%s", err, out)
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
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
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
