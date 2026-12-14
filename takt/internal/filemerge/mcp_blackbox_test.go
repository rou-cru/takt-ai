package filemerge_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
)

func TestInjectMCPServerOnFreshFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	result, err := filemerge.InjectMCPServer(path, "example", []string{"example", "mcp"})
	if err != nil {
		t.Fatalf("InjectMCPServer() error = %v", err)
	}
	if !result.Changed || len(result.Files) != 1 {
		t.Errorf("InjectMCPServer() result = %+v, want Changed=true and one file", result)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	got := string(content)
	if !strings.Contains(got, `"example"`) || !strings.Contains(got, `"servers"`) {
		t.Errorf("config = %s, want the example server nested under mcp.servers", got)
	}
}

func TestInjectMCPServerDropsLegacyV1Entry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	seed := `{"mcp":{"example":{"command":["old-example"],"type":"local","disabled":false}}}`
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := filemerge.InjectMCPServer(path, "example", []string{"example", "mcp"}); err != nil {
		t.Fatalf("InjectMCPServer() error = %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	got := string(content)
	if strings.Count(got, `"example": {`) != 1 {
		t.Errorf("config = %s, want the flat V1 entry dropped and only the V2 object left", got)
	}
	if !strings.Contains(got, `"servers"`) {
		t.Errorf("config = %s, want the remaining entry nested under mcp.servers", got)
	}
}

func TestRemoveMCPServerPrunesEmptyMCP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	seed := `{"theme":"x","mcp":{"servers":{"example":{"type":"local","command":["example","mcp"]}}}}`
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	result, err := filemerge.RemoveMCPServer(path, "example")
	if err != nil {
		t.Fatalf("RemoveMCPServer() error = %v", err)
	}
	if !result.Changed {
		t.Error("RemoveMCPServer() Changed = false, want true")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	got := string(content)
	if strings.Contains(got, "example") || strings.Contains(got, `"mcp"`) {
		t.Errorf("config = %s, want the mcp section pruned once empty", got)
	}
	if !strings.Contains(got, `"theme"`) {
		t.Errorf("config = %s, want unrelated keys preserved", got)
	}
}

func TestRemoveMCPServerAbsentIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	if err := os.WriteFile(path, []byte(`{"theme":"x"}`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	result, err := filemerge.RemoveMCPServer(path, "example")
	if err != nil {
		t.Fatalf("RemoveMCPServer() error = %v", err)
	}
	if result.Changed {
		t.Error("RemoveMCPServer() on an absent server Changed = true, want false")
	}
}

func TestRemoveMCPServerMissingFileIsNoop(t *testing.T) {
	result, err := filemerge.RemoveMCPServer(filepath.Join(t.TempDir(), "missing.json"), "example")
	if err != nil {
		t.Fatalf("RemoveMCPServer() on a missing file error = %v, want nil", err)
	}
	if result.Changed {
		t.Error("RemoveMCPServer() on a missing file Changed = true, want false")
	}
}

func TestRemoveJSONKeyDeletesAndPrunes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"outer":{"inner":{"target":1}}}`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	changed, err := filemerge.RemoveJSONKey(path, "target", "outer", "inner")
	if err != nil {
		t.Fatalf("RemoveJSONKey() error = %v", err)
	}
	if !changed {
		t.Error("RemoveJSONKey() Changed = false, want true")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if strings.Contains(string(content), "outer") {
		t.Errorf("config = %s, want the now-empty outer/inner objects pruned", content)
	}
}

func TestRemoveJSONKeyMissingKeyIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"outer":{"inner":{"kept":1}}}`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	changed, err := filemerge.RemoveJSONKey(path, "not-there", "outer", "inner")
	if err != nil {
		t.Fatalf("RemoveJSONKey() error = %v", err)
	}
	if changed {
		t.Error("RemoveJSONKey() for a missing key Changed = true, want false")
	}
}

func TestRemoveJSONKeyMissingFileIsNoop(t *testing.T) {
	changed, err := filemerge.RemoveJSONKey(filepath.Join(t.TempDir(), "missing.json"), "target", "outer")
	if err != nil {
		t.Fatalf("RemoveJSONKey() on a missing file error = %v, want nil", err)
	}
	if changed {
		t.Error("RemoveJSONKey() on a missing file Changed = true, want false")
	}
}

func TestRemoveJSONKeyUnparseableFileIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	changed, err := filemerge.RemoveJSONKey(path, "target", "outer")
	if err != nil {
		t.Fatalf("RemoveJSONKey() on an unparseable file error = %v, want nil", err)
	}
	if changed {
		t.Error("RemoveJSONKey() on an unparseable file Changed = true, want false")
	}
}

func TestInjectMCPServerKeepsUserKeysAndDropsObsoleteArgs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	seed := `{"mcp":{"servers":{"example":{"command":"old-example","args":["mcp"],"type":"local","timeout":9007199254740993}}}}`
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := filemerge.InjectMCPServer(path, "example", []string{"example", "mcp"}); err != nil {
		t.Fatalf("InjectMCPServer() error = %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	var config struct {
		MCP struct {
			Servers map[string]map[string]json.RawMessage `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(content, &config); err != nil {
		t.Fatalf("config is not JSON: %v", err)
	}
	server := config.MCP.Servers["example"]
	var command []string
	if err := json.Unmarshal(server["command"], &command); err != nil || string(server["timeout"]) != "9007199254740993" || !slices.Equal(command, []string{"example", "mcp"}) || server["args"] != nil {
		t.Fatalf("server = %s, want the user's timeout kept, Takt's command written and args dropped", content)
	}
}

func TestReadRegularFileRefusesAFIFOWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("Mkfifo() error = %v", err)
	}
	if _, err := filemerge.ReadRegularFile(path); err == nil {
		t.Fatal("ReadRegularFile() on a FIFO succeeded, want a refusal")
	}
}
