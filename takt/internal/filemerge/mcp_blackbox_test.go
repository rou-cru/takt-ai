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
	result, err := filemerge.InjectMCPServer(path, "example", []string{"example", "mcp"}, nil)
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

func TestInjectMCPServerKeepsUserEditsOfARecordedEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	recorded := `{"mcp":{"servers":{"example":{"command":["old"],"type":"local","disabled":false}}}}`
	// The user disabled the server and removed its type; Takt's command moved.
	seed := "{\n  // mine\n  \"mcp\": {\n    \"servers\": {\n      \"example\": {\n        \"command\": [\"old\"],\n        \"disabled\": true\n      }\n    }\n  }\n}\n"
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := filemerge.InjectMCPServer(path, "example", []string{"new"}, []byte(recorded)); err != nil {
		t.Fatalf("InjectMCPServer() error = %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  // mine\n  \"mcp\": {\n    \"servers\": {\n      \"example\": {\n        \"command\": [\n          \"new\"\n        ],\n        \"disabled\": true,\n        \"type\": \"local\"\n      }\n    }\n  }\n}\n"
	if string(content) != want {
		t.Fatalf("config =\n%s\nwant the user's disabled and comment kept, Takt's command updated and the removed type back:\n%s", content, want)
	}
}

func TestInjectMCPServerRefusesAConfigTooLargeToReadBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	seed := []byte(`{"note":"` + strings.Repeat("x", 16<<20-32) + `"}`)
	if err := os.WriteFile(path, seed, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := filemerge.InjectMCPServer(path, "example", []string{"example"}, nil); err == nil {
		t.Fatal("InjectMCPServer() wrote a config larger than Takt reads, want a refusal")
	}
	if content, err := os.ReadFile(path); err != nil || !slices.Equal(content, seed) {
		t.Fatalf("config changed after a refused injection: %v", err)
	}
}

func TestInjectMCPServerKeepsUserKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	seed := `{"mcp":{"servers":{"example":{"command":"old-example","type":"local","timeout":9007199254740993}}}}`
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := filemerge.InjectMCPServer(path, "example", []string{"example", "mcp"}, nil); err != nil {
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
	if err := json.Unmarshal(server["command"], &command); err != nil || string(server["timeout"]) != "9007199254740993" || !slices.Equal(command, []string{"example", "mcp"}) {
		t.Fatalf("server = %s, want the user's timeout kept and Takt's command written", content)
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

func TestRestoreMCPServerRestoresDriftedFieldsWhileKeepingUserKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	recorded := `{"mcp":{"servers":{"example":{"command":["old"],"type":"local","disabled":false}}}}`
	seed := "{\n  // mine\n  \"mcp\": {\n    \"servers\": {\n      \"example\": {\n        \"command\": [\"drifted\"],\n        \"type\": \"remote\",\n        \"disabled\": true,\n        \"timeout\": 5000\n      }\n    }\n  }\n}\n"
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := filemerge.RestoreMCPServer(path, "example", []string{"example", "mcp"}, []byte(recorded))
	if err != nil {
		t.Fatalf("RestoreMCPServer() error = %v", err)
	}
	if !res.Changed {
		t.Fatal("RestoreMCPServer() Changed = false, want true")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !filemerge.SameJSONComments([]byte(seed), content) {
		t.Fatalf("comment lost:\ngot: %s", content)
	}
	var config struct {
		MCP struct {
			Servers map[string]struct {
				Command  []string `json:"command"`
				Type     string   `json:"type"`
				Disabled bool     `json:"disabled"`
				Timeout  int      `json:"timeout"`
			} `json:"servers"`
		} `json:"mcp"`
	}
	standardized := strings.ReplaceAll(string(content), "  // mine\n", "")
	if err := json.Unmarshal([]byte(standardized), &config); err != nil {
		t.Fatalf("Unmarshal() error = %v\n%s", err, content)
	}
	got := config.MCP.Servers["example"]
	if !slices.Equal(got.Command, []string{"example", "mcp"}) || got.Type != "local" || got.Disabled || got.Timeout != 5000 {
		t.Fatalf("restored server = %+v, want command=[example mcp], type=local, disabled=false, timeout=5000", got)
	}
}
