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
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/history"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// mcpServer is one remote MCP server entry of opencode.json.
type mcpServer struct {
	Disabled bool   `json:"disabled"`
	Type     string `json:"type"`
	URL      string `json:"url"`
}

// mcpConfig is the opencode.json "mcp" entry, shaped to deep-merge.
type mcpConfig struct {
	Servers map[string]mcpServer `json:"servers"`
}

// context7Config returns the context7 MCP server entry.
func context7Config() *mcpConfig {
	return &mcpConfig{Servers: map[string]mcpServer{
		string(model.ComponentContext7): {Type: mcpTypeRemote, URL: shared.Context7RemoteURL},
	}}
}

// permissionsConfig returns the canonical permission rules; blanket allows
// precede the narrower rules that override them under last-match-wins.
func permissionsConfig() []permissionRule {
	rules := []permissionRule{
		{actionShell, model.GlobAny, effectAllow},
		// Redirection, tee, sed -i, cp and mv carry no static "ask" rule: the VFS
		// plugin wraps non-orchestrator shells with kernel confinement per role
		// profile and staged-view capture (`PR-HAR-11`), while permission.hook("evaluate")
		// retains explicit role denials and planning/interlocutor native "ask" rules.
		// PR-HAR-15's staged capture operates at the view/kernel boundary rather than by
		// blanket static command-verb globs.
		// A plain local commit needs no confirmation (PR-VFS-GIT-5); amending
		// one rewrites history.
		{actionShell, model.GitPatternAmend, effectAsk},
		{actionShell, shellGitPush, effectAsk},
		{actionShell, shellGitPushAny, effectAsk},
		{actionShell, shellGitPushForce, effectAsk},
		{actionShell, shellGitRebase, effectAsk},
		{actionShell, shellGitResetHard, effectAsk},
		// clean and restore discard untracked or uncommitted work, as a hard
		// reset does.
		{actionShell, shellGitClean, effectAsk},
		{actionShell, shellGitCleanAny, effectAsk},
		{actionShell, shellGitRestore, effectAsk},
	}
	rules = append(rules, harnessCLIShellDenies()...)
	// Sensitive paths are denied to every agent by default; only the orchestrator
	// turns the deny into an approval in agentPermissionRules().
	rules = append(rules, permissionRule{model.OpenCodeToolRead, model.GlobAny, effectAllow})
	rules = append(rules, sensitiveRules(model.OpenCodeToolRead, effectDeny)...)
	// The orchestrator's declarations and the VFS tools are denied to any agent
	// Takt does not render; agentPermissionRules() grants them per role and instance.
	rules = append(rules, denyRules(orchestratorToolNames)...)
	// The automation tools are denied to every agent, Takt's own and any other.
	rules = append(rules, denyRules(automationTools)...)
	for _, a := range capabilityActions {
		rules = append(rules, permissionRule{a.action, model.GlobAny, effectDeny})
	}
	// Native write tools stay denied globally so VFS authors cannot bypass VFS
	// or perform unanchored native opens in .takt-outbox/; orchestrator and
	// direct-edit roles receive explicit edit rules in agentPermissionRules().
	return append(rules, permissionRule{model.OpenCodeToolEdit, model.GlobAny, effectDeny})
}

// harnessCLIShellDenies keep agents off the harness CLIs the plugins drive.
// Memory is written only through the takt-memory plugin tools, and crew
// dispatch and GC coordination through the takt-vfs plugin's own hooks; each
// injects the harness-resolved identity and session. Agents never shell them
// directly; the orchestrator may, once the user approves the command
// (agentPermissionRules).
func harnessCLIShellDenies() []permissionRule {
	return []permissionRule{
		{actionShell, shellTaktMemory, effectDeny},
		{actionShell, shellAnyTaktMemory, effectDeny},
		{actionShell, shellTaktGC, effectDeny},
		{actionShell, shellAnyTaktGC, effectDeny},
		{actionShell, shellTaktDispatch, effectDeny},
		{actionShell, shellAnyTaktDispatch, effectDeny},
	}
}

//go:embed assets/takt-memory.ts
var taktMemoryPluginSource string

// TaktMemoryPluginArtifact returns the plugin that binds each crew memory
// call to its caller, given the takt-ai path it runs to start the service and
// learn its socket.
func TaktMemoryPluginArtifact(taktAIBinary string) Artifact {
	return taktPluginArtifact(taktMemoryPluginSource, MemoryPluginFile, map[string]string{
		placeholderAIBinary:        jsonValue(taktAIBinary),
		placeholderConfirmationPfx: jsonValue(confirmationPrefix),
		placeholderCrewRoster:      jsonValue(crewRosterIDs()),
		placeholderMemoryWire: jsonValue(map[string]string{
			wireKeyToolPrefix: model.MemoryPrefixedToolName(model.Empty),
			wireKeyRecord:     model.MemoryToolRecord,
			wireKeyBind:       model.MemoryAdminBind,
			wireKeyAdminPath:  model.MemoryPathAdmin,
		}),
		placeholderMemoryCommand: jsonValue(map[string]string{
			wireKeyCommand: memory.CommandName,
			wireKeyStart:   memory.CommandStart,
		}),
		placeholderMemoryScopes: jsonValue(map[string]string{
			string(memory.ScopeWorkspace): string(memory.ScopeWorkspace),
			string(memory.ScopeGlobal):    string(memory.ScopeGlobal),
		}),
		placeholderMemoryRPC: jsonValue(memory.ProtocolNames()),
		placeholderIPC:       jsonValue(model.IPCVocabulary()),
		placeholderObs:       jsonValue(obs.WireNames()),
		placeholderPrompts:   jsonValue(prompts.Default().BundleForOwner(ownerMemoryPlugin)),
		placeholderUITexts:   jsonValue(DefaultPluginUI().BundleForOwner(ownerMemoryPlugin)),
	})
}

//go:embed assets/takt-vfs.ts
var taktVFSPluginSource string

// TaktVFSPluginArtifact returns the OpenCode plugin exposing the governed
// VFS tools; taktAIBinary is the absolute takt-ai path the plugin spawns.
func TaktVFSPluginArtifact(taktAIBinary string) Artifact {
	claimTools := []string{}
	for _, a := range capabilityActions {
		if a.capability.ClaimBound() {
			claimTools = append(claimTools, a.action)
		}
	}
	return taktPluginArtifact(taktVFSPluginSource, model.VFSPluginFile, map[string]string{
		placeholderAIBinary:        jsonValue(taktAIBinary),
		placeholderConfirmationPfx: jsonValue(confirmationPrefix),
		placeholderOrchestratorID:  jsonValue(shared.OrchestratorID),
		placeholderVFSAuthors:      jsonValue(shared.Catalog().VFSAuthors()),
		placeholderMemoryTools: jsonValue(map[string]string{
			wireKeyRecord: model.MemoryCodeModeToolPath(model.MemoryToolRecord),
			wireKeyRead:   model.MemoryCodeModeToolPath(model.MemoryToolRead),
		}),
		placeholderResultAgents:  jsonValue(resultAgentIDs()),
		placeholderVFSTools:      jsonValue(claimTools),
		placeholderPrompts:       jsonValue(prompts.Default().BundleForOwner(ownerVFSPlugin)),
		placeholderUITexts:       jsonValue(DefaultPluginUI().BundleForOwner(ownerVFSPlugin)),
		placeholderVFSErrorCodes: jsonValue(model.VFSErrorCodes()),
		placeholderMaxRationale:  jsonValue(strconv.Itoa(history.MaxRationale)),
		placeholderIPC:           jsonValue(model.IPCVocabulary()),
		placeholderToolNames:     jsonValue(pluginToolNames()),
		placeholderHistory:       jsonValue(history.WireNames()),
		placeholderObs:           jsonValue(obs.WireNames()),
		placeholderExecutionMode: jsonValue(map[string]string{
			wireKeyEnvApprovals:        model.EnvApprovals,
			wireKeyApprovalsAutonomous: model.ApprovalsAutonomous,
		}),
	})
}

// pluginToolNames keys by itself every tool name the VFS plugin registers or
// matches: Takt's plugin tools and the OpenCode native tools it governs.
func pluginToolNames() map[string]string {
	names := []string{model.OpenCodeToolRead, model.OpenCodeToolEdit, model.OpenCodeToolGrep, model.OpenCodeToolGlob,
		actionShell, actionSubagent, model.ToolDispatchHandoff, model.ToolDeliverResult}
	names = append(names, orchestratorToolNames...)
	names = append(names, switchTools...)
	for _, a := range capabilityActions {
		names = append(names, a.action)
	}
	record := make(map[string]string, len(names))
	for _, n := range names {
		record[n] = n
	}
	return record
}

// taktSkillIDs lists every skill Takt manages in OpenCode, sorted.
// Component-owned skills are included only when their component is active.
func taktSkillIDs(archifyEnabled bool) []string {
	var selected []model.ComponentID
	if archifyEnabled {
		selected = []model.ComponentID{model.ComponentArchify}
	}
	ids := []string{}
	for _, skill := range shared.Catalog().Skills {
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

// crewRosterIDs lists, sorted, every deployable catalog instance: the crew roster
// a memory author must belong to, read from the catalog that
// VFSAuthors reads.
func crewRosterIDs() []string {
	ids := []string{}
	for _, def := range shared.Catalog().Agents {
		ids = append(ids, def.Instances...)
	}
	slices.Sort(ids)
	return ids
}

// resultAgentIDs lists the catalog instances designed to use takt-result-handoff:
// the producers that deliver a complete memory artifact as their final result.
func resultAgentIDs() []string {
	ids := []string{}
	for _, def := range shared.Catalog().Agents {
		if slices.Contains(def.Skills, resultHandoffSkill) {
			ids = append(ids, def.Instances...)
		}
	}
	slices.Sort(ids)
	return ids
}

// placeholderValue is what a plugin placeholder can stand for: a string, a
// string list or a string map, all of which always marshal.
type placeholderValue interface {
	~string | ~[]string | ~map[string]string
}

// jsonValue renders value as the JSON literal a plugin placeholder stands for.
func jsonValue[T placeholderValue](value T) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf(texts.OpenCodeMarshalPlaceholderFmt, err))
	}
	return string(encoded)
}

// taktPluginArtifact fills each quoted placeholder of a plugin source with its
// JSON value. A placeholder must occur exactly once, so a plugin that renamed
// or dropped one fails here instead of deploying without its binding.
func taktPluginArtifact(source, file string, values map[string]string) Artifact {
	replacements := make([]string, 0, 2*len(values))
	for placeholder, value := range values {
		token := placeholderQuote + placeholder + placeholderQuote
		if n := strings.Count(source, token); n != 1 {
			panic(fmt.Sprintf(texts.OpenCodePlaceholderCountFmt, file, token, n))
		}
		replacements = append(replacements, token, value)
	}
	return Artifact{
		Path:    ConfigDir() + pluginsSubdir + file,
		Content: []byte(strings.NewReplacer(replacements...).Replace(source)),
	}
}

// PluginArtifacts returns every plugin file Takt deploys to OpenCode, bound to
// taktAIBinary: the DAG, memory and VFS plugins and the helper module they import.
func PluginArtifacts(taktAIBinary string) []Artifact {
	return []Artifact{TaktDagPluginArtifact(taktAIBinary), TaktMemoryPluginArtifact(taktAIBinary), TaktVFSPluginArtifact(taktAIBinary), taktSharedArtifact()}
}

//go:embed assets/takt-lib/shared.ts
var taktSharedSource string

// taktSharedArtifact returns the helper module the plugins import. It sits in
// plugins/takt-lib/, a directory OpenCode discovers no plugin in, and keeps
// the layout of assets/ so each plugin's relative import resolves in both.
func taktSharedArtifact() Artifact {
	return Artifact{Path: ConfigDir() + pluginsSubdir + SharedPluginFile, Content: []byte(taktSharedSource)}
}

//go:embed assets/takt-dag/tui.tsx
var taktDagPluginSource string

// TaktDagPluginArtifact returns the OpenCode TUI plugin rendering Takt's
// read-only execution DAG projection (PRD_DAG_TUI.md). It is deployed at the
// documented discovery path <config>/plugins/<name>/tui.tsx, so no config
// file registers it; taktAIBinary is the takt-ai path it polls.
func TaktDagPluginArtifact(taktAIBinary string) Artifact {
	return taktPluginArtifact(taktDagPluginSource, DagPluginFile, map[string]string{
		placeholderAIBinary: jsonValue(taktAIBinary),
		placeholderPrompts:  jsonValue(prompts.Default().BundleForOwner(ownerDagPlugin)),
		placeholderUITexts:  jsonValue(DefaultPluginUI().BundleForOwner(ownerDagPlugin)),
		placeholderIPC:      jsonValue(model.IPCVocabulary()),
		placeholderHistory:  jsonValue(history.WireNames()),
	})
}

// TaktPluginIDs lists Takt's required server plugins in /api/plugin.
// The TUI-only DAG plugin is not exposed by that server inventory.
func TaktPluginIDs() []string {
	return []string{pluginIDMemory, pluginIDVFS}
}
