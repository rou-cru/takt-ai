// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package opencode

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// context7Config returns the context7 MCP server entry, shaped to deep-merge
// into opencode.json.
func context7Config() map[string]any {
	return map[string]any{
		"servers": map[string]any{
			string(model.ComponentContext7): map[string]any{
				"type":     "remote",
				"url":      shared.Context7RemoteURL,
				"disabled": false,
			},
		},
	}
}

// permissionsConfig returns the canonical permission rules; blanket allows
// precede the narrower rules that override them under last-match-wins.
func permissionsConfig() []permissionRule {
	rules := []permissionRule{
		{"shell", allResources, "allow"},
		// Redirection, tee, sed -i, cp and mv carry no static "ask" rule: the VFS
		// plugin wraps non-orchestrator shells with kernel confinement per role
		// profile and staged-view capture (`PR-HAR-11`), while permission.hook("evaluate")
		// retains explicit role denials and planning/interlocutor native "ask" rules.
		// PR-HAR-15's staged capture operates at the view/kernel boundary rather than by
		// blanket static command-verb globs.
		// A plain local commit needs no confirmation (PR-VFS-GIT-5); amending
		// one rewrites history.
		{"shell", "git commit *--amend*", "ask"},
		{"shell", "git push", "ask"},
		{"shell", "git push *", "ask"},
		{"shell", "git push --force *", "ask"},
		{"shell", "git rebase *", "ask"},
		{"shell", "git reset --hard *", "ask"},
		// clean and restore discard untracked or uncommitted work, as a hard
		// reset does.
		{"shell", "git clean", "ask"},
		{"shell", "git clean *", "ask"},
		{"shell", "git restore *", "ask"},
	}
	rules = append(rules, harnessCLIShellDenies()...)
	rules = append(rules,
		permissionRule{"read", allResources, "allow"},
		permissionRule{"read", "*.env", "deny"},
		permissionRule{"read", "*.env.*", "deny"},
	)
	for _, glob := range model.SensitivePathGlobs {
		rules = append(rules, permissionRule{"read", "**/" + glob, "deny"})
	}
	// Native write tools stay denied globally so VFS authors cannot bypass VFS
	// or perform unanchored native opens in .takt-outbox/; orchestrator and
	// direct-edit roles receive explicit edit rules in agentPermissionRules().
	rules = append(rules, permissionRule{"edit", allResources, "deny"})
	return append(rules, sensitiveEditDenies()...)
}

// harnessCLIShellDenies keep agents off the harness CLIs the plugins drive.
// Memory is written only through the takt-memory plugin tools, and crew
// dispatch and GC coordination through the takt-vfs plugin's own hooks; each
// injects the harness-resolved identity and session. Agents never shell them
// directly; the orchestrator may, once the user approves the command
// (agentPermissionRules).
func harnessCLIShellDenies() []permissionRule {
	return []permissionRule{
		{"shell", "takt-ai memory*", "deny"},
		{"shell", "*takt-ai memory*", "deny"},
		{"shell", "takt-ai gc*", "deny"},
		{"shell", "*takt-ai gc*", "deny"},
		{"shell", "takt-ai dispatch*", "deny"},
		{"shell", "*takt-ai dispatch*", "deny"},
	}
}

//go:embed assets/takt-memory.ts
var taktMemoryPluginSource string

// TaktMemoryPluginArtifact returns the plugin that binds each crew memory
// call to its caller, given the takt-ai path it runs to start the service and
// learn its socket.
func TaktMemoryPluginArtifact(taktAIBinary string) Artifact {
	artifact := taktPluginArtifact(taktMemoryPluginSource, "takt-memory.ts", taktAIBinary)
	rosterJSON, _ := json.Marshal(crewRosterIDs()) // a string slice always marshals
	wireJSON, _ := json.Marshal(map[string]string{ // a string map always marshals
		"tool_prefix": model.MemoryPrefixedToolName(""),
		"record":      model.MemoryToolRecord,
		"bind":        model.MemoryAdminBind,
		"describe":    model.MemoryAdminDescribe,
		"admin_path":  model.MemoryPathAdmin,
	})
	promptsJSON, _ := json.Marshal(prompts.Default().BundleForOwner("plugin/takt-memory"))
	uiTextsJSON, _ := json.Marshal(DefaultPluginUI().BundleForOwner("plugin/takt-memory"))
	content := strings.Replace(string(artifact.Content), `"__TAKT_MEMORY_WIRE__"`, string(wireJSON), 1)
	content = strings.Replace(content, `"__TAKT_CREW_ROSTER__"`, string(rosterJSON), 1)
	content = strings.Replace(content, `"__TAKT_PROMPTS__"`, string(promptsJSON), 1)
	artifact.Content = []byte(strings.Replace(content, `"__TAKT_UI_TEXTS__"`, string(uiTextsJSON), 1))
	return artifact
}

//go:embed assets/takt-vfs.ts
var taktVFSPluginSource string

// TaktVFSPluginArtifact returns the OpenCode plugin exposing the governed
// VFS tools; taktAIBinary is the absolute takt-ai path the plugin spawns and
// shellEnforced decides whether it intercepts specialist shell commands.
func TaktVFSPluginArtifact(taktAIBinary string, shellEnforced bool) Artifact {
	artifact := taktPluginArtifact(taktVFSPluginSource, model.VFSPluginFile, taktAIBinary)
	enforced, _ := json.Marshal(shellEnforced)             // a bool always marshals
	resultAgents, _ := json.Marshal(resultAgentIDs())      // a string slice always marshals
	authors, _ := json.Marshal(loadCatalog().VFSAuthors()) // a string slice always marshals
	memoryTools, _ := json.Marshal(map[string]string{      // a string map always marshals
		"record": model.MemoryPrefixedToolName(model.MemoryToolRecord),
		"read":   model.MemoryPrefixedToolName(model.MemoryToolRead),
	})
	promptsJSON, _ := json.Marshal(prompts.Default().BundleForOwner("plugin/takt-vfs"))
	uiTextsJSON, _ := json.Marshal(DefaultPluginUI().BundleForOwner("plugin/takt-vfs"))
	errorCodesJSON, _ := json.Marshal(model.VFSErrorCodes())
	content := strings.Replace(string(artifact.Content), `"__TAKT_VFS_SHELL_ENFORCED__"`, string(enforced), 1)
	content = strings.Replace(content, `"__TAKT_VFS_AUTHORS__"`, string(authors), 1)
	content = strings.Replace(content, `"__TAKT_MEMORY_TOOLS__"`, string(memoryTools), 1)
	content = strings.Replace(content, `"__TAKT_RESULT_AGENTS__"`, string(resultAgents), 1)
	content = strings.Replace(content, `"__TAKT_PROMPTS__"`, string(promptsJSON), 1)
	content = strings.Replace(content, `"__TAKT_UI_TEXTS__"`, string(uiTextsJSON), 1)
	artifact.Content = []byte(strings.Replace(content, `"__TAKT_VFS_ERROR_CODES__"`, string(errorCodesJSON), 1))
	return artifact
}

// taktSkillIDs lists every skill Takt manages in OpenCode, sorted.
// Component-owned skills are included only when their component is active.
func taktSkillIDs(archifyEnabled bool) []string {
	var selected []model.ComponentID
	if archifyEnabled {
		selected = []model.ComponentID{model.ComponentArchify}
	}
	ids := []string{}
	for _, skill := range loadCatalog().Skills {
		if catalog.SkillActive(skill.Component, selected) {
			ids = append(ids, skill.ID)
		}
	}
	if archifyEnabled {
		ids = append(ids, model.ArchifySkillID)
	}
	slices.Sort(ids)
	return ids
}

// loadCatalog reads the embedded catalog, which its own tests validate.
func loadCatalog() catalog.Catalog {
	pack, err := catalog.LoadPackages()
	if err != nil {
		panic("load embedded Takt catalog: " + err.Error())
	}
	return pack
}

// crewRosterIDs lists, sorted, every deployable catalog instance: the crew roster
// a memory author must belong to, read from the catalog that
// VFSAuthors reads.
func crewRosterIDs() []string {
	ids := []string{}
	for _, def := range loadCatalog().Agents {
		ids = append(ids, def.Instances...)
	}
	slices.Sort(ids)
	return ids
}

// resultAgentIDs lists the catalog instances designed to use takt-result-handoff:
// the producers that deliver a complete memory artifact as their final result.
func resultAgentIDs() []string {
	ids := []string{}
	for _, def := range loadCatalog().Agents {
		if slices.Contains(def.Skills, "takt-result-handoff") {
			ids = append(ids, def.Instances...)
		}
	}
	slices.Sort(ids)
	return ids
}

// OpenCodePluginPackageArtifact returns the shared plugin directory's package
// manifest. OpenCode installs nothing for a local plugin and provides
// @opencode/plugin itself, so the plugins import no other package at runtime.
func OpenCodePluginPackageArtifact() Artifact {
	manifest := struct {
		Private      bool              `json:"private"`
		Type         string            `json:"type"`
		Dependencies map[string]string `json:"dependencies"`
	}{
		Private: true,
		Type:    "module",
		Dependencies: map[string]string{
			"@opencode/plugin": pluginDevDependency("@opencode/plugin"),
		},
	}
	content, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		panic("marshal OpenCode plugin package manifest: " + err.Error())
	}
	return Artifact{
		Path:    ConfigDir() + "/plugins/package.json",
		Content: append(content, '\n'),
	}
}

//go:embed assets/package.json
var pluginPackageJSON []byte

// pluginDevDependency reads a pin from assets/package.json, the single source
// the plugin assets are also typechecked against.
func pluginDevDependency(name string) string {
	var pkg struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(pluginPackageJSON, &pkg); err != nil {
		panic("parse assets/package.json: " + err.Error())
	}
	version, ok := pkg.DevDependencies[name]
	if !ok {
		panic("assets/package.json has no devDependency " + name)
	}
	return version
}

// OpenCodePluginSDKVersion pins the plugin SDK to the deployed OpenCode
// runtime.
var OpenCodePluginSDKVersion = pluginDevDependency("@opencode/plugin")

func taktPluginArtifact(source, file, taktAIBinary string) Artifact {
	quoted, _ := json.Marshal(taktAIBinary) // a string always marshals
	orchestrator, _ := json.Marshal(shared.OrchestratorID)
	prefix, _ := json.Marshal(confirmationPrefix)
	content := strings.Replace(source, `"__TAKT_AI_BINARY__"`, string(quoted), 1)
	content = strings.Replace(content, `"__TAKT_ORCHESTRATOR_ID__"`, string(orchestrator), 1)
	content = strings.Replace(content, `"__TAKT_CONFIRMATION_PREFIX__"`, string(prefix), 1)
	return Artifact{
		Path:    ConfigDir() + "/plugins/" + file,
		Content: []byte(content),
	}
}

//go:embed assets/takt-dag.tsx
var taktDagPluginSource string

// TaktDagPluginArtifact returns the OpenCode TUI plugin rendering Takt's
// read-only execution DAG projection (PRD_DAG_TUI.md). It is deployed at the
// documented discovery path <config>/plugins/<name>/tui.tsx, so no config
// file registers it; taktAIBinary is the takt-ai path it polls.
func TaktDagPluginArtifact(taktAIBinary string) Artifact {
	artifact := taktPluginArtifact(taktDagPluginSource, "takt-dag/tui.tsx", taktAIBinary)
	promptsJSON, _ := json.Marshal(prompts.Default().BundleForOwner("plugin/takt-dag"))
	uiTextsJSON, _ := json.Marshal(DefaultPluginUI().BundleForOwner("plugin/takt-dag"))
	content := strings.Replace(string(artifact.Content), `"__TAKT_PROMPTS__"`, string(promptsJSON), 1)
	artifact.Content = []byte(strings.Replace(content, `"__TAKT_UI_TEXTS__"`, string(uiTextsJSON), 1))
	return artifact
}

// TaktPluginIDs lists Takt's required server plugins in /api/plugin.
// The TUI-only DAG plugin is not exposed by that server inventory.
func TaktPluginIDs() []string {
	return []string{"takt.memory", "takt.vfs"}
}
