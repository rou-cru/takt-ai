package setup_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

func TestDetectConflictsClassifiesImpact(t *testing.T) {
	root := t.TempDir()
	installed := []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: []string{".config/opencode/agents/takt-dev.md", ".config/opencode/agents/takt-pm.md", ".config/opencode/opencode.json", ".config/opencode/cli.json"},
		Artifacts: []setup.Artifact{
			{Path: ".config/opencode/agents/takt-dev.md", Content: []byte("dev v1\n")},
			{Path: ".config/opencode/agents/takt-pm.md", Content: []byte("pm v1\n")},
			{Path: ".config/opencode/opencode.json", Content: []byte("{\"a\": 1}\n")},
			{Path: ".config/opencode/cli.json", Content: []byte("{}\n")},
		},
	}}
	if _, err := setup.ApplyContext(context.Background(), root, installed); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".config/opencode/agents/takt-dev.md", "my dev\n") // Takt version unchanged below: unrelated
	write(".config/opencode/agents/takt-pm.md", "my pm\n")   // Takt version changes: uncertain
	write(".config/opencode/opencode.json", "not json")      // injected JSON merge: incompatible
	if err := os.Remove(filepath.Join(root, ".config/opencode/cli.json")); err != nil {
		t.Fatal(err)
	}

	requested := []setup.TargetPlan{{
		Target:       "opencode",
		ManagedPaths: installed[0].ManagedPaths,
		Artifacts: []setup.Artifact{
			{Path: ".config/opencode/agents/takt-dev.md", Content: []byte("dev v1\n")},
			{Path: ".config/opencode/agents/takt-pm.md", Content: []byte("pm v2\n")},
			{Path: ".config/opencode/opencode.json", Content: []byte("{\"a\": 2}\n")},
			{Path: ".config/opencode/cli.json", Content: []byte("{\"b\": 1}\n")},
		},
	}}
	conflicts, err := setup.DetectConflicts(root, requested)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]setup.ConflictEntry{}
	for _, conflict := range conflicts {
		got[conflict.Path] = conflict
	}
	for path, want := range map[string]setup.Impact{
		".config/opencode/agents/takt-dev.md": setup.ImpactUnrelated,
		".config/opencode/agents/takt-pm.md":  setup.ImpactUncertain,
		".config/opencode/opencode.json":      setup.ImpactIncompatible,
		".config/opencode/cli.json":           setup.ImpactUncertain,
	} {
		if got[path].Impact != want {
			t.Errorf("%s impact = %q, want %q (%+v)", path, got[path].Impact, want, got[path])
		}
	}
	if pm := got[".config/opencode/agents/takt-pm.md"]; pm.Affects != "OpenCode takt-pm agent" || pm.SHA256 == "" || pm.Consequence != fmt.Sprintf(texts.ConflictUncertainKeptFmt, "OpenCode takt-pm agent") {
		t.Errorf("uncertain entry = %+v", pm)
	}
	if cfg := got[".config/opencode/opencode.json"]; cfg.Alternative == "" {
		t.Errorf("incompatible entry has no alternative: %+v", cfg)
	}
}

// A user's MCP server under a name Takt registers, with no record that Takt wrote it, is adopted by
// install; the plan shows it (PR-INS-4) until the record exists.
func TestDetectConflictsShowsAnAdoptedMCPServer(t *testing.T) {
	root := t.TempDir()
	config := model.OpenCodeConfigRelativePath
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(config)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, config), []byte(`{"mcp":{"servers":{"codegraph":{"command":["mine"]}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	plans := []setup.TargetPlan{{
		Target:       setup.TargetOpenCode,
		ManagedPaths: []string{config},
		Artifacts:    []setup.Artifact{{Path: config, Content: []byte("{\"a\": 1}\n")}},
	}}
	conflicts, err := setup.DetectConflicts(root, plans)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want the adopted server", conflicts)
	}
	got := conflicts[0]
	if got.Path != config || got.Reason != setup.ReasonPreExisting || got.Impact != setup.ImpactUncertain || !slices.Equal(got.Fields, []string{"/mcp/servers/codegraph"}) || got.SHA256 == "" || got.Affects != "codegraph MCP server" {
		t.Errorf("conflict = %+v", got)
	}
}
