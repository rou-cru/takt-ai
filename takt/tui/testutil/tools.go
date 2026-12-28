package testutil

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rou-cru/takt-ai/takt/archify"
	"github.com/rou-cru/takt-ai/takt/codegraph"
	"github.com/rou-cru/takt-ai/takt/internal/flock"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/memory/embed"
	"github.com/rou-cru/takt-ai/takt/setup"
)

// executableFileMode is the mode required by fake command fixtures on PATH.
const executableFileMode os.FileMode = 0o755

// WriteFakeTool writes an executable fake command named name into dir, creating dir, and returns its path.
func WriteFakeTool(t testing.TB, dir, name, script string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), executableFileMode); err != nil {
		t.Fatal(err)
	}
	return path
}

// FakeCodegraphScript is the single fake `codegraph --version` stub, so a
// CodegraphVersion bump cannot leave a stale fixture below the minimum.
func FakeCodegraphScript(version string) []byte {
	return []byte("#!/bin/sh\necho " + version + "\n")
}

// FakeOpenCodeScript provides the V2 read/reload surface used by lifecycle
// verification tests without invoking a developer's real OpenCode process.
func FakeOpenCodeScript() []byte {
	return []byte(`#!/bin/sh
case "$*" in
  'api GET /api/info') printf '%s' '{"version":"` + opencodeapi.MinimumVersion + `"}' ;;
  'api GET /api/model') printf '%s' '{"location":{},"data":[{"id":"fake/fake-model","modelID":"fake-model","providerID":"fake","name":"Fake Model","status":"active","enabled":true,"capabilities":{"tools":true,"input":["text"],"output":["text"]},"limit":{"context":128000,"output":4096},"time":{"released":0},"cost":[]}]}' ;;
  'api GET /api/model/default') printf '%s' '{"location":{},"data":null}' ;;
  'api GET /api/agent'|'api GET /api/skill'|'api GET /api/mcp'|'api GET /api/plugin') printf '%s' '{"location":{},"data":[]}' ;;
  'service restart'|'api POST /api/location/reload') exit 0 ;;
  *) echo "unexpected OpenCode invocation: $*" >&2; exit 1 ;;
esac
`)
}

// FakeOpenCodeModelsScript answers the model and provider listings with two
// real model choices of two providers, so a reassignment has something new to
// pick, and fails any other OpenCode invocation.
const FakeOpenCodeModelsScript = `#!/bin/sh
case "$*" in
  'api GET /api/model') printf '%s' '{"location":{},"data":[{"providerID":"opencode","id":"big-pickle","modelID":"big-pickle","limit":{"context":1000,"output":100}},{"providerID":"provider","id":"other-model","modelID":"other-model","limit":{"context":2000,"output":200}}]}' ;;
  'api GET /api/provider') printf '%s' '{"location":{},"data":[{"id":"opencode","name":"opencode"},{"id":"provider","name":"provider"}]}' ;;
  *) echo "unexpected OpenCode invocation: $*" >&2; exit 1 ;;
esac
`

// fakeNpmScript stands in for npm so no test reaches the network: an install it is asked for
// succeeds without leaving anything behind.
const fakeNpmScript = `#!/bin/sh
exit 0
`

// RunWithFakeTools runs m with compatible fake opencode, codegraph and npm first on PATH, so tests
// never use host binaries or the network, and lets the binary act as the memory owner. Call it from
// TestMain.
func RunWithFakeTools(m *testing.M) int {
	ServeMemoryIfRequested()
	memoryDir, err := os.MkdirTemp(memoryDirRoot, "tkt")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(memoryDir) }()
	defer StopMemoryOwner(memoryDir)
	if err := os.Setenv(memory.EnvDir, memoryDir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	dir, err := os.MkdirTemp("", "takt-fake-tools-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	scripts := map[string][]byte{
		"opencode":  FakeOpenCodeScript(),
		"codegraph": FakeCodegraphScript(codegraph.CodegraphVersion),
		"npm":       []byte(fakeNpmScript),
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), script, executableFileMode); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

const (
	// memoryDirRoot keeps memory directories short enough for a Unix socket path.
	memoryDirRoot = "/tmp"
	// ownerStopWait bounds how long a test waits for its memory owner to release the lock.
	ownerStopWait = 15 * time.Second
	// fakeModelFile is the name of the one small file FakeModel serves.
	fakeModelFile = "tokenizer.json"
)

// ServeMemoryIfRequested makes the test binary act as the memory owner when the service launches it
// as `memory serve`, because Ensure and Start launch os.Executable(). Call it first in TestMain.
func ServeMemoryIfRequested() {
	if len(os.Args) != 3 || os.Args[1] != "memory" || os.Args[2] != "serve" {
		return
	}
	dir, err := memory.ResolveDir()
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		err = memory.Serve(ctx, dir, setup.BuildVersion)
	}
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// MemoryDir creates a short memory directory, points TAKT_MEMORY_DIR at it for the test, and stops
// whatever owner serves it when the test ends.
func MemoryDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(memoryDirRoot, "tkt")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(memory.EnvDir, dir)
	t.Cleanup(func() {
		StopMemoryOwner(dir)
		_ = os.RemoveAll(dir)
	})
	return dir
}

// StopMemoryOwner stops the owner process recorded in dir's lock file and waits for it to release the
// lock. A service running inside the test process is stopped by cancelling its context instead.
func StopMemoryOwner(dir string) {
	lockPath := filepath.Join(dir, memory.LockFile)
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid == os.Getpid() || syscall.Kill(pid, syscall.SIGTERM) != nil {
		return
	}
	lock, err := os.OpenFile(lockPath, os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = lock.Close() }()
	_ = flock.Exclusive(context.Background(), lock, ownerStopWait)
}

// FakeModel serves a one-file model over HTTP and returns the manifest that names it, so install
// acquires a model without the network. The server closes when the test ends.
func FakeModel(t *testing.T) *embed.Manifest {
	t.Helper()
	body := []byte("fake model file")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	digest := sha256.Sum256(body)
	return &embed.Manifest{
		BaseURL: server.URL,
		Files:   []embed.File{{Name: fakeModelFile, SHA256: hex.EncodeToString(digest[:]), Size: int64(len(body))}},
	}
}

// ArchifyTemplateAsset is the Archify-skill-relative slash path of the asset
// FakeArchify ships, which a test removes to damage a managed copy.
const ArchifyTemplateAsset = "assets/template.html"

// FakeArchify serves a minimal valid Archify zip over HTTP and returns its
// manifest, so install acquires Archify without the network.
func FakeArchify(t *testing.T) *archify.Manifest {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"archify/SKILL.md":                "---\nname: archify\ndescription: diagrams\n---\n",
		"archify/package.json":            fmt.Sprintf(`{"name":"archify","version":%q}`, archify.Version),
		"archify/bin/archify.mjs":         "#!/usr/bin/env node\nif (process.argv[2] === 'doctor') { console.log('ok'); }\n",
		"archify/" + ArchifyTemplateAsset: "<!doctype html>\n",
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	payload := buf.Bytes()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)
	digest := sha256.Sum256(payload)
	return &archify.Manifest{
		URL:     server.URL,
		SHA256:  hex.EncodeToString(digest[:]),
		Size:    int64(len(payload)),
		Version: archify.Version,
	}
}

// WriteTinyModel writes the smallest model the memory service loads (a two-token vocabulary with
// one-dimensional vectors) into dir, so a service started with HOME set to its owner reports its
// semantic model loaded without the real download.
func WriteTinyModel(t *testing.T, dir string) {
	t.Helper()
	const tokenizer = `{"normalizer":{"type":"BertNormalizer"},"pre_tokenizer":{"type":"BertPreTokenizer"},` +
		`"model":{"type":"WordPiece","vocab":{"[UNK]":0,"a":1},"unk_token":"[UNK]","continuing_subword_prefix":"##","max_input_chars_per_word":100}}`
	const header = `{"embeddings":{"dtype":"F32","shape":[2,1],"data_offsets":[0,8]}}`
	weights := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	weights = append(weights, header...)
	weights = append(weights, make([]byte, 8)...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"tokenizer.json": []byte(tokenizer), "model.safetensors": weights} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// InstalledWithMemory installs into a fresh root through install, then starts
// the memory service in a private directory, so tests can record entries and
// uninstall.
func InstalledWithMemory(t *testing.T, install func(root string) error) (root, dir string) {
	t.Helper()
	dir = MemoryDir(t)
	root = t.TempDir()
	if err := install(root); err != nil {
		t.Fatalf("install error = %v", err)
	}
	if _, err := memory.Start(context.Background(), dir, true); err != nil {
		t.Fatalf("memory.Start: %v", err)
	}
	return root, dir
}

// ManagedPaths lists the paths an installed root's ownership manifest records,
// sorted.
func ManagedPaths(t *testing.T, root string) []string {
	t.Helper()
	manifest, err := setup.LoadOwnershipManifest(root)
	if err != nil {
		t.Fatalf("LoadOwnershipManifest() error = %v", err)
	}
	paths := slices.Sorted(maps.Keys(manifest.Entries))
	if len(paths) == 0 {
		t.Fatal("installed manifest has no managed entries")
	}
	return paths
}

// InstalledRootWithEdit installs into a fresh root through install, then
// appends a line to the managed file pick chooses, so a scan finds exactly one
// user-edited file; it returns the root and the edited path.
func InstalledRootWithEdit(t *testing.T, install func(root string) error, pick func(root string) string) (root, edited string) {
	t.Helper()
	root = t.TempDir()
	if err := install(root); err != nil {
		t.Fatalf("install error = %v", err)
	}
	edited = pick(root)
	full := filepath.Join(root, filepath.FromSlash(edited))
	content, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", full, err)
	}
	if err := os.WriteFile(full, append(content, "\n# tampered by test\n"...), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", full, err)
	}
	return root, edited
}
