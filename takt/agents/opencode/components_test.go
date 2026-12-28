// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package opencode_test

import (
	"encoding/json"
	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// TestRenderConfigComponents checks the context7 component reaches its key in
// the rendered config only when requested, and the canonical permissions are
// always rendered.
func TestRenderConfigComponents(t *testing.T) {
	const assigned = "openai/gpt-5.6-luna"
	for _, tc := range []struct {
		name     string
		context7 bool
	}{{"with context7", true}, {"without context7", false}} {
		t.Run(tc.name, func(t *testing.T) {
			artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
				Assignment: model.ModelAssignment{Model: assigned},
				Context7:   tc.context7,
			})
			if err != nil {
				t.Fatalf("opencode.RenderConfig() error = %v", err)
			}
			if artifact.Path != ".config/opencode/opencode.json" {
				t.Fatalf("path = %q", artifact.Path)
			}
			var config struct {
				Model string `json:"model"`
				MCP   struct {
					Servers map[string]struct {
						Disabled bool `json:"disabled"`
					} `json:"servers"`
				} `json:"mcp"`
				Permissions []rule `json:"permissions"`
			}
			if err := json.Unmarshal(artifact.Content, &config); err != nil {
				t.Fatal(err)
			}
			if config.Model != assigned {
				t.Errorf("model = %q, want %q", config.Model, assigned)
			}
			context7, ok := config.MCP.Servers["context7"]
			if ok != tc.context7 || context7.Disabled {
				t.Errorf("context7 server present = %v (disabled %v), want present and enabled = %v", ok, context7.Disabled, tc.context7)
			}
			rules := config.Permissions
			if got := effectOf(rules, "edit", "*"); got != "deny" {
				t.Errorf("default edit permission = %q, want deny", got)
			}
			if got := effectOf(rules, "edit", model.OutboxDirName+"/**"); got != "" {
				t.Errorf("root outbox edit permission = %q, want none overriding default deny", got)
			}
			if got := effectOf(rules, "edit", "**/"+model.OutboxDirName+"/**"); got != "" {
				t.Errorf("nested outbox edit permission = %q, want none overriding default deny", got)
			}
			if got := effectOf(rules, "read", "*"); got != "allow" {
				t.Errorf("default read permission = %q, want allow", got)
			}
			for _, rule := range model.SensitivePathRules() {
				if got := effectOf(rules, "read", "**/"+rule.Glob); !rule.Exempt && got != "deny" {
					t.Errorf("sensitive path %s must be denied for read by default, got %q", rule.Glob, got)
				}
			}
			for _, ordinary := range []string{"*.pem", "secrets/**", "credentials.json", ".env.example"} {
				if got := effectOf(rules, "read", "**/"+ordinary); got == "deny" {
					t.Errorf("non-secret glob %s must stay readable", ordinary)
				}
			}
		})
	}
}

// TestTaktDagPluginArtifact checks the rendered artifact is the embedded TUI
// plugin at OpenCode's discovery path, with the takt-ai binary injected. The
// plugin's behavior is covered by its own tests in assets/.
func TestTaktDagPluginArtifact(t *testing.T) {
	const binary = "/opt/takt/bin/takt-ai"
	artifact := opencode.TaktDagPluginArtifact(binary)
	// OpenCode v2 discovers <config>/plugins/<name>/tui.tsx with no config entry.
	if artifact.Path != ".config/opencode/plugins/takt-dag/tui.tsx" {
		t.Fatalf("path = %q, want .config/opencode/plugins/takt-dag/tui.tsx", artifact.Path)
	}
	content := string(artifact.Content)
	if strings.Contains(content, "__TAKT_") {
		t.Fatalf("plugin has an unrendered placeholder:\n%s", content)
	}
	if !strings.Contains(content, `"`+binary+`"`) {
		t.Errorf("plugin lacks the injected takt-ai binary %s", binary)
	}
}

// TestPluginArtifactsDeploySharedHelper checks the helper module deploys
// verbatim under a directory of its own, where OpenCode loads no plugin.
func TestPluginArtifactsDeploySharedHelper(t *testing.T) {
	artifacts := opencode.PluginArtifacts("/usr/local/bin/takt-ai")
	i := slices.IndexFunc(artifacts, func(a opencode.Artifact) bool {
		return a.Path == ".config/opencode/plugins/takt-lib/shared.ts"
	})
	if i < 0 {
		t.Fatal("no helper module deployed at .config/opencode/plugins/takt-lib/shared.ts")
	}
	artifact := artifacts[i]
	source, err := os.ReadFile("assets/takt-lib/shared.ts")
	if err != nil {
		t.Fatal(err)
	}
	if string(artifact.Content) != string(source) {
		t.Error("artifact differs from the embedded helper module")
	}
}

func TestTaktVFSPluginArtifact(t *testing.T) {
	artifact := opencode.TaktVFSPluginArtifact("/usr/local/bin/takt-ai")
	if artifact.Path != ".config/opencode/plugins/takt-vfs.ts" {
		t.Fatalf("path = %q, want .config/opencode/plugins/takt-vfs.ts", artifact.Path)
	}
	content := string(artifact.Content)
	if !strings.Contains(content, `"/usr/local/bin/takt-ai"`) {
		t.Error("plugin missing the injected takt-ai binary path")
	}
	if !strings.Contains(content, `const ORCHESTRATOR_ID = "takt"`) || strings.Contains(content, "__TAKT_ORCHESTRATOR_ID__") {
		t.Error("plugin missing the injected orchestrator identity")
	}
	tools, _ := json.Marshal(map[string]string{
		"record": model.MemoryCodeModeToolPath(memory.ToolRecord), "read": model.MemoryCodeModeToolPath(memory.ToolRead),
	})
	if !strings.Contains(content, string(tools)) {
		t.Errorf("plugin lacks the memory tool names %s", tools)
	}
	for _, toolName := range []string{
		"vfs_bind", "vfs_write", "vfs_read", "vfs_verify", "vfs_consolidate",
		"dispatch_commit", "dispatch_status", "dispatch_declare_recovery", "dispatch_close_recovery",
		"dispatch_restore", "dispatch_exception", "dispatch_contest",
	} {
		if !strings.Contains(content, toolName) {
			t.Errorf("plugin missing the %s tool", toolName)
		}
	}
	claimTools := `["vfs_bind","vfs_write","vfs_read","vfs_delete","vfs_discard","vfs_verify","vfs_consolidate"]`
	if !strings.Contains(content, claimTools) {
		t.Errorf("plugin lacks the claim-bound tool list %s", claimTools)
	}
}

func TestTaktMemoryPluginArtifact(t *testing.T) {
	artifact := opencode.TaktMemoryPluginArtifact(`/opt/takt "ai"/takt-ai`)
	if artifact.Path != ".config/opencode/plugins/takt-memory.ts" {
		t.Fatalf("path = %q", artifact.Path)
	}
	content := string(artifact.Content)
	if strings.Contains(content, "__TAKT_") {
		t.Fatalf("plugin has an unrendered placeholder:\n%s", content)
	}
	pack, err := catalog.LoadPackages()
	if err != nil {
		t.Fatal(err)
	}
	var roster []string
	for _, def := range pack.Agents {
		roster = append(roster, def.Instances...)
	}
	slices.Sort(roster)
	wantRoster, _ := json.Marshal(roster)
	wantBinary, _ := json.Marshal(`/opt/takt "ai"/takt-ai`)
	wire, _ := json.Marshal(map[string]string{
		"tool_prefix": model.MemoryPrefixedToolName(""), "record": memory.ToolRecord, "bind": memory.AdminBind,
		"admin_path": memory.PathAdmin,
	})
	for name, want := range map[string]string{"wire names": string(wire), "binary": string(wantBinary), "crew roster": string(wantRoster)} {
		if !strings.Contains(content, want) {
			t.Errorf("rendered plugin lacks the %s %s", name, want)
		}
	}
}

func TestPluginToolDescriptionsCarryConductOnly(t *testing.T) {
	reg := prompts.Default()
	checked := 0
	for _, tool := range reg.Tools {
		if tool.Owner != "plugin/takt-vfs" {
			continue
		}
		texts := make([]string, 0, 1+len(tool.Params))
		if tool.Description != "" {
			texts = append(texts, tool.Description)
		}
		for _, desc := range tool.Params {
			texts = append(texts, desc)
		}
		for _, text := range texts {
			checked++
			for _, term := range []string{"PR-", "IR-", "harness", "plugin"} {
				if strings.Contains(text, term) {
					t.Errorf("tool %s description explains mechanism with %q: %s", tool.Name, term, text)
				}
			}
		}
	}
	if checked < 20 {
		t.Fatalf("checked only %d tool descriptions; expected at least 20", checked)
	}
}

func TestRenderCLIConfigPlacesAttentionInCLIConfig(t *testing.T) {
	artifact, err := opencode.RenderCLIConfig()
	if err != nil {
		t.Fatalf("opencode.RenderCLIConfig() error = %v", err)
	}
	if artifact.Path != ".config/opencode/cli.json" {
		t.Fatalf("cli config path = %q, want .config/opencode/cli.json", artifact.Path)
	}
	var config struct {
		Attention struct {
			Notifications bool `json:"notifications"`
		} `json:"attention"`
	}
	if err := json.Unmarshal(artifact.Content, &config); err != nil || !config.Attention.Notifications {
		t.Fatalf("cli config = %s (%v), want attention.notifications enabled", artifact.Content, err)
	}
}
