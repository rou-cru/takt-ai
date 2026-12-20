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
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// TestRenderConfigComponents checks each requested component reaches its key
// in the rendered config, and leaves it out when not requested.
func TestRenderConfigComponents(t *testing.T) {
	const assigned = "openai/gpt-5.6-luna"
	for _, tc := range []struct {
		name       string
		components bool
	}{{"with components", true}, {"without components", false}} {
		t.Run(tc.name, func(t *testing.T) {
			artifact, err := opencode.RenderConfig(opencode.ConfigRequest{
				Assignment:  model.ModelAssignment{Model: assigned},
				Context7:    tc.components,
				Permissions: tc.components,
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
			if ok != tc.components || context7.Disabled {
				t.Errorf("context7 server present = %v (disabled %v), want present and enabled = %v", ok, context7.Disabled, tc.components)
			}
			if (len(config.Permissions) > 0) != tc.components {
				t.Errorf("permissions = %v, want them rendered = %v", config.Permissions, tc.components)
			}
			if tc.components {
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
				for _, r := range rules {
					if r.Action == "read" && r.Effect == "deny" {
						t.Errorf("unexpected static read deny rule %+v; reads must reach permission.evaluate path-guard", r)
					}
				}
				for _, glob := range model.HomeSecretResourceGlobs() {
					if got := effectOf(rules, "edit", "**/"+glob); got != "deny" {
						t.Errorf("home secret path %s must be denied for edit, got %q", glob, got)
					}
				}
				for _, workspaceGlob := range []string{".env", ".env.*", "*.pem", "*.key", "secrets/**", "credentials.json"} {
					if got := effectOf(rules, "edit", "**/"+workspaceGlob); got != "" {
						t.Errorf("workspace glob %s must not have a static edit deny rule, got %q", workspaceGlob, got)
					}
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
	source, err := os.ReadFile("assets/takt-dag.tsx")
	if err != nil {
		t.Fatal(err)
	}
	promptsJSON, _ := json.Marshal(prompts.Default().BundleForOwner("plugin/takt-dag"))
	want := strings.Replace(string(source), `"__TAKT_AI_BINARY__"`, `"`+binary+`"`, 1)
	want = strings.Replace(want, `"__TAKT_PROMPTS__"`, string(promptsJSON), 1)
	uiTextsJSON, _ := json.Marshal(opencode.DefaultPluginUI().BundleForOwner("plugin/takt-dag"))
	want = strings.Replace(want, `"__TAKT_UI_TEXTS__"`, string(uiTextsJSON), 1)
	if want == string(source) {
		t.Fatal("plugin source no longer carries the takt-ai placeholders")
	}
	if string(artifact.Content) != want {
		t.Error("artifact differs from the plugin source with the takt-ai binary and prompts injected")
	}
}

func TestTaktVFSPluginArtifact(t *testing.T) {
	artifact := opencode.TaktVFSPluginArtifact("/usr/local/bin/takt-ai", true)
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
	if !strings.Contains(content, `const VFS_SHELL_ENFORCED: boolean = requireBoolean(true, `) || strings.Contains(content, "__TAKT_VFS_SHELL_ENFORCED__") {
		t.Error("plugin missing the injected shell enforcement switch")
	}
	tools, _ := json.Marshal(map[string]string{
		"record": memory.PrefixedToolName(memory.ToolRecord), "read": memory.PrefixedToolName(memory.ToolRead),
	})
	if !strings.Contains(content, string(tools)) {
		t.Errorf("plugin lacks the memory tool names %s", tools)
	}
	off := string(opencode.TaktVFSPluginArtifact("/usr/local/bin/takt-ai", false).Content)
	if !strings.Contains(off, `const VFS_SHELL_ENFORCED: boolean = requireBoolean(false, `) {
		t.Error("plugin rendered with enforcement off keeps shell interception on")
	}
	for _, toolName := range []string{
		"vfs_bind", "vfs_write", "vfs_read", "vfs_verify", "vfs_consolidate",
		"dispatch_commit", "dispatch_declare_recovery", "dispatch_close_recovery",
		"dispatch_restore", "dispatch_exception", "dispatch_contest",
	} {
		if !strings.Contains(content, toolName) {
			t.Errorf("plugin missing the %s tool", toolName)
		}
	}
	if !strings.Contains(content, `id: "takt.vfs"`) || !strings.Contains(content, "export default Plugin.define(") {
		t.Error("plugin missing the V2 default export")
	}
	if !strings.Contains(content, `"codegraph", "ensure-index"`) || !strings.Contains(content, "await Promise.all([") {
		t.Error("plugin must await workspace CodeGraph initialization during setup")
	}

}

func TestOpenCodePluginPackageArtifact(t *testing.T) {
	artifact := opencode.OpenCodePluginPackageArtifact()
	if artifact.Path != ".config/opencode/plugins/package.json" {
		t.Fatalf("path = %q", artifact.Path)
	}
	var manifest struct {
		Private      bool              `json:"private"`
		Type         string            `json:"type"`
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(artifact.Content, &manifest); err != nil {
		t.Fatalf("invalid manifest: %v", err)
	}
	if !manifest.Private || manifest.Type != "module" {
		t.Errorf("manifest metadata = private:%v type:%q", manifest.Private, manifest.Type)
	}
	// OpenCode installs nothing for a local plugin, so the plugins import
	// only the SDK the runtime provides.
	if want := map[string]string{"@opencode/plugin": opencode.OpenCodePluginSDKVersion}; !maps.Equal(manifest.Dependencies, want) {
		t.Errorf("dependencies = %v; want %v", manifest.Dependencies, want)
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
		"tool_prefix": memory.PrefixedToolName(""), "record": memory.ToolRecord, "bind": memory.AdminBind,
		"describe": memory.AdminDescribe, "admin_path": memory.PathAdmin,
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
