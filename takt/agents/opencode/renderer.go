// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

// Package opencode renders native OpenCode configuration from catalog references.
package opencode

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// permissionRule is one entry of an OpenCode V2 permissions array. V2
// evaluates rules top to bottom and the last match wins, so slice order is
// the contract: broad allows first, specific denies after them.
type permissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// configSchemaURL is the schema opencode.json and its layers declare.
const configSchemaURL = "https://opencode.ai/config.json"

// agentConfig is one agent entry of opencode.json. Fields follow the
// alphabetical order of their keys, the order the file is written in.
type agentConfig struct {
	Description string           `json:"description,omitempty"`
	Disabled    bool             `json:"disabled,omitempty"`
	Mode        string           `json:"mode,omitempty"`
	Model       string           `json:"model,omitempty"`
	Permissions []permissionRule `json:"permissions,omitempty"`
	System      string           `json:"system,omitempty"`
}

// experimentalConfig is the opencode.json "experimental" entry.
type experimentalConfig struct {
	ModelPromotions bool `json:"model_promotions"`
}

// openCodeConfig is the opencode.json document, its fields in the
// alphabetical order of their keys.
type openCodeConfig struct {
	Schema       string                 `json:"$schema"`
	Agents       map[string]agentConfig `json:"agents"`
	DefaultAgent string                 `json:"default_agent"`
	Experimental experimentalConfig     `json:"experimental"`
	Formatter    bool                   `json:"formatter"`
	Instructions []string               `json:"instructions"`
	MCP          *mcpConfig             `json:"mcp,omitempty"`
	Model        string                 `json:"model,omitempty"`
	Permissions  []permissionRule       `json:"permissions"`
	Snapshots    bool                   `json:"snapshots"`
}

// autonomousConfig is the config layer granting the crew's consents.
type autonomousConfig struct {
	Schema string                 `json:"$schema"`
	Agents map[string]agentConfig `json:"agents"`
}

// cliConfig is the terminal client's cli.json document.
type cliConfig struct {
	Schema    string `json:"$schema"`
	Attention struct {
		Notifications bool `json:"notifications"`
	} `json:"attention"`
}

// Artifact is a filesystem-free OpenCode projection. Path is relative to the
// user's home directory and Content is ready for a later deployer to write.
type Artifact = shared.Artifact

// AgentSpec is one native OpenCode agent entry keyed by instance ID.
type AgentSpec struct {
	ID          string
	Description string
	Mode        string
	System      string
	Model       string
	// Variant is the model variant (OpenCode V2's name for the reasoning tier
	// that ModelAssignment.Effort carries); empty leaves the provider default.
	Variant string
	Role    model.RoleClass
	// VFSCapabilities is the explicit operation grant for this exact instance;
	// an empty non-nil slice means no VFS access, while nil is undeclared.
	VFSCapabilities []model.VFSCapability
	// Skills are the Takt skills this agent is designed to use; every other
	// Takt skill is hidden from it. Skills Takt does not install are untouched.
	Skills []string
}

// ConfigRequest contains the native OpenCode global configuration projection.
type ConfigRequest struct {
	Assignment model.ModelAssignment
	// Context7 adds the canonical context7 remote MCP server entry.
	Context7 bool
	// Archify enables Archify skill visibility and role-scoped shell permissions.
	Archify bool
	// Agents are Takt instances registered natively in opencode.json.
	Agents []AgentSpec
}

// RenderConfig returns the native OpenCode opencode.json artifact.
func RenderConfig(request ConfigRequest) (Artifact, error) {
	agents, err := renderAgents(request.Agents, request.Archify)
	if err != nil {
		return Artifact{}, err
	}
	config := openCodeConfig{
		Schema:       configSchemaURL,
		Agents:       agents,
		DefaultAgent: shared.OrchestratorID,
		Experimental: experimentalConfig{
			// Releases leave this flag off, and the API then states a base
			// model's regular price with no word of a running promotion, so
			// Takt's model picker would show a price above the one charged.
			ModelPromotions: true,
		},
		// Enable OpenCode's built-in formatters after file edits and retain
		// snapshots so changes can be reverted through the native UI.
		Formatter: true,
		// OpenCode resolves a relative entry from the workspace, so the
		// installed guidelines are named from the home directory.
		Instructions: []string{model.HomePrefix + DeployPath(catalog.GuidelinesPath)},
		Model:        request.Assignment.Model,
		Permissions:  permissionsConfig(),
		Snapshots:    true,
	}
	if request.Context7 {
		config.MCP = context7Config()
	}
	content, err := json.MarshalIndent(config, model.Empty, model.JSONIndent)
	if err != nil {
		return Artifact{}, fmt.Errorf(texts.OpenCodeMarshalConfigFmt, err)
	}
	return Artifact{
		Path:    ConfigPath(),
		Content: append(content, '\n'),
	}, nil
}

// RenderAutonomousConfig returns a config layer that grants every consent the
// Takt agents in specs would ask the user for. OpenCode appends a later
// layer's agent rules after opencode.json's, so loading it, for instance as
// OPENCODE_CONFIG, runs the crew without asking and leaves opencode.json as
// it is.
func RenderAutonomousConfig(specs []AgentSpec) (Artifact, error) {
	return renderOverlayConfig(AutonomousConfigPath(), specs, true, false)
}

// RenderSandboxConfig returns a config layer allowing workspace secret file
// names inside a sandbox while keeping credential stores and interactive
// approvals intact.
func RenderSandboxConfig(specs []AgentSpec) (Artifact, error) {
	return renderOverlayConfig(SandboxConfigPath(), specs, false, true)
}

// RenderAutonomousSandboxConfig returns a config layer combining autonomous
// approvals with sandbox workspace secret file rules.
func RenderAutonomousSandboxConfig(specs []AgentSpec) (Artifact, error) {
	return renderOverlayConfig(AutonomousSandboxConfigPath(), specs, true, true)
}

func renderOverlayConfig(path string, specs []AgentSpec, autonomous, sandbox bool) (Artifact, error) {
	agents := make(map[string]agentConfig, len(specs))
	for _, spec := range specs {
		agents[spec.ID] = agentConfig{Permissions: modeOverlayRules(spec, autonomous, sandbox)}
	}
	content, err := json.MarshalIndent(autonomousConfig{Schema: configSchemaURL, Agents: agents}, model.Empty, model.JSONIndent)
	if err != nil {
		return Artifact{}, fmt.Errorf(texts.OpenCodeMarshalModeConfigFmt, path, err)
	}
	return Artifact{Path: path, Content: append(content, '\n')}, nil
}

func modeOverlayRules(spec AgentSpec, autonomous, sandbox bool) []permissionRule {
	var rules []permissionRule
	if autonomous {
		rules = append(rules, autonomousRoleRules(spec)...)
	}
	if sandbox {
		rules = append(rules, sandboxRoleRules(spec, autonomous)...)
	}
	if autonomous {
		rules = append(rules, consentRule(effectAllow))
	}
	return rules
}

func autonomousRoleRules(spec AgentSpec) []permissionRule {
	var rules []permissionRule
	switch spec.Role {
	case model.RoleOrchestrator:
		for _, canonical := range model.GitPermissionRules(model.RoleOrchestrator) {
			if canonical.Effect == model.GitEffectAsk {
				rules = append(rules, permissionRule{actionShell, canonical.Pattern, effectAllow})
			}
		}
		rules = append(rules, sensitiveRules(model.OpenCodeToolRead, effectAllow)...)
		rules = append(rules, sensitiveRules(model.OpenCodeToolEdit, effectAllow)...)
		rules = append(rules, permissionRule{actionShell, shellAnyTaktDispatch, effectDeny})
	case model.RolePlanningAuthor, model.RoleDirectInterlocutor:
		rules = append(rules, permissionRule{actionShell, model.GlobAny, effectAllow})
		rules = append(rules, gitRules(spec.Role)...)
		rules = append(rules, vfsShellRules()...)
		rules = append(rules, harnessCLIShellDenies()...)
	case model.RoleExecution, model.RoleVerification, model.RoleQualityAssurance, model.RoleMaintenance:
	}
	return rules
}

func sandboxRoleRules(spec AgentSpec, autonomous bool) []permissionRule {
	rules := workspaceSensitiveRules(model.OpenCodeToolRead, effectAllow)
	restoreStores := !autonomous || spec.Role != model.RoleOrchestrator
	storeEffect := effectDeny
	if spec.Role == model.RoleOrchestrator {
		storeEffect = effectAsk
	}
	if restoreStores {
		rules = append(rules, credentialStoreRules(model.OpenCodeToolRead, storeEffect)...)
	}
	if spec.Role == model.RoleOrchestrator || spec.Role == model.RoleDirectInterlocutor || spec.Role == model.RolePlanningAuthor {
		rules = append(rules, workspaceSensitiveRules(model.OpenCodeToolEdit, effectAllow)...)
		if restoreStores {
			rules = append(rules, credentialStoreRules(model.OpenCodeToolEdit, storeEffect)...)
		}
	}
	return rules
}

// RenderCLIConfig returns the terminal client's cli.json artifact. OpenCode V2
// reads attention (system notifications and sounds) from this file, not from
// opencode.json.
func RenderCLIConfig() (Artifact, error) {
	config := cliConfig{Schema: cliSchemaURL}
	config.Attention.Notifications = true
	content, err := json.MarshalIndent(config, model.Empty, model.JSONIndent)
	if err != nil {
		return Artifact{}, fmt.Errorf(texts.OpenCodeMarshalCLIConfigFmt, err)
	}
	return Artifact{
		Path:    CLIConfigPath(),
		Content: append(content, '\n'),
	}, nil
}

func renderAgents(specs []AgentSpec, archifyEnabled bool) (map[string]agentConfig, error) {
	agents := map[string]agentConfig{
		// OpenCode's built-in agents are disabled: build and plan would compete
		// with the orchestrator in the agent picker, and general and explore
		// would let it reach for a generic sub-agent instead of a Takt
		// specialist. Agents the user adds themselves are left untouched.
		builtinAgentBuild:   {Disabled: true},
		builtinAgentPlan:    {Disabled: true},
		builtinAgentGeneral: {Disabled: true},
		builtinAgentExplore: {Disabled: true},
	}
	var maintenance []string
	for _, spec := range specs {
		if spec.Role == model.RoleMaintenance {
			maintenance = append(maintenance, spec.ID)
		}
	}
	for _, spec := range specs {
		if spec.ID == model.Empty || spec.Description == model.Empty || spec.Mode == model.Empty || spec.System == model.Empty {
			return nil, fmt.Errorf(texts.OpenCodeAgentIncompleteFmt, spec.ID)
		}
		if spec.VFSCapabilities == nil {
			return nil, fmt.Errorf(texts.OpenCodeAgentNoVFSCapabilitiesFmt, spec.ID)
		}
		if _, exists := agents[spec.ID]; exists {
			return nil, fmt.Errorf(texts.OpenCodeAgentDuplicateFmt, spec.ID)
		}
		agents[spec.ID] = agentEntry(spec, maintenance, archifyEnabled)
	}
	return agents, nil
}

// vfsInspectTool reads the recorded journal and execution history; it holds no
// claim and moves nothing.
const vfsInspectTool = "vfs_inspect"

// confirmationPrefix starts the permission action of every consent a Takt
// plugin asks the user for. Each agent's last rule asks for it, so no broader
// allow rule grants a consent the user never gave.
const confirmationPrefix = "takt_confirm_"

// denyRules denies every action, for every resource.
func denyRules(actions []string) []permissionRule {
	rules := make([]permissionRule, 0, len(actions))
	for _, action := range actions {
		rules = append(rules, permissionRule{action, model.GlobAny, effectDeny})
	}
	return rules
}

// consentRule answers every consent a Takt plugin asks for with effect.
func consentRule(effect string) permissionRule {
	return permissionRule{confirmationPrefix + model.GlobAny, model.GlobAny, effect}
}

// vfsConsolidateTool moves verified staged work into the workspace; only the
// orchestrator holds it.
const vfsConsolidateTool = "vfs_consolidate"

// orchestratorToolNames are the orchestrator's own declarations to the
// harness (plan, consumed inputs, direct activity, recovery, abandonment, exceptions,
// contests); no other agent is offered them.
var orchestratorToolNames = []string{"dispatch_commit", "dispatch_status", "dispatch_inputs", "dispatch_activity_start", "dispatch_activity_finish", "dispatch_declare_recovery", "dispatch_close_recovery", "dispatch_restore", "dispatch_abandon", "dispatch_exception", "dispatch_contest"}

// automationTools are OpenCode's native tools that schedule a prompt, code or
// shell command to run later. Each firing of a shell action starts a shell with
// no tool call, hence no Takt token, so create.before lets a tokenless shell run
// as the user's own. The tool's shell action is permission-checked at creation
// as a plain "shell" action, with no resource that tells it from any other shell,
// so the whole tool is denied to every agent. OpenCode names a namespaced
// tool "<namespace>_<name>" and hides the tool its permission action denies.
var automationTools = []string{"automation_create", "automation_update"}

// vfsMutationSkill carries the conduct of agents that stage their own work.
const vfsMutationSkill = "takt-vfs-mutation"

// resultHandoffSkill gates the deliver_result tool: only the producers
// designed to use it may present a complete memory artifact as their result.
const resultHandoffSkill = "takt-result-handoff"

func agentEntry(spec AgentSpec, maintenance []string, archifyEnabled bool) agentConfig {
	entry := agentConfig{
		Description: spec.Description,
		Mode:        spec.Mode,
		System:      spec.System,
		Permissions: agentPermissionRules(spec, maintenance, archifyEnabled),
	}
	if spec.Model != model.Empty {
		entry.Model = modelRef(spec.Model, spec.Variant)
	}
	return entry
}

// agentPermissionRules builds ordered OpenCode permissions from the agent's role,
// skills, and explicit VFS grants, using maintenance to restrict delegation targets.
func agentPermissionRules(spec AgentSpec, maintenance []string, archifyEnabled bool) []permissionRule {
	var rules []permissionRule
	if spec.Role == model.RoleOrchestrator {
		// The orchestrator is the trusted coordinator (vfs.Identity's own
		// doc comment): it keeps full native permissions; its shell overrides
		// are only the confirmations and the Git classification below. The
		// VFS grant is projected independently below.
		rules = append(rules, permissionRule{model.OpenCodeToolEdit, model.GlobAny, effectAllow})
		// Sensitive data is the user's call: the orchestrator reads and edits
		// it once the user approves (PR-HAR-10, PR-HAR-39).
		rules = append(rules, sensitiveRules(model.OpenCodeToolEdit, effectAsk)...)
		rules = append(rules, sensitiveRules(model.OpenCodeToolRead, effectAsk)...)
		rules = append(rules, subagentRules(maintenance)...)
		for _, name := range orchestratorToolNames {
			rules = append(rules, permissionRule{name, model.GlobAny, effectAllow})
		}
		// The orchestrator can run crew dispatch itself, but the shell path skips
		// the plugin's own consent gates (repair approval, user exceptions,
		// interlocutor switches), so the user approves every such command. GC is
		// no part of the session.
		rules = append(rules, permissionRule{actionShell, shellAnyTaktDispatch, effectAsk}, permissionRule{actionShell, shellAnyTaktGC, effectDeny})
		// Git asks the user for the actions PR-VFS-GIT-5 gates; every other
		// Git command is the coordinator's conduct.
		rules = append(rules, gitRules(spec.Role)...)
	} else {
		// Verification and quality assurance never write the project; their
		// output goes outside it through the shell.
		if spec.Role.ReadOnly() {
			rules = append(rules, permissionRule{model.OpenCodeToolEdit, model.GlobAny, effectDeny})
		}
		rules = append(rules, shellRules(spec.Role, archifyEnabled && slices.Contains(spec.Skills, ArchifyBridgeSkill))...)
		// The workspace event store records every session's activity; only the
		// orchestrator reads it. The inspection sandbox keeps it private too; a
		// shell that runs natively (a result agent) does not.
		rules = append(rules, permissionRule{model.OpenCodeToolRead, eventStoreResource, effectDeny})
		rules = append(rules, permissionRule{actionSubagent, model.GlobAny, effectDeny})
		// OpenCode's native interrupt stops any session but the caller's own
		// ancestors, background commands and subagents included, without asking:
		// a specialist could halt a sibling lane.
		rules = append(rules, permissionRule{actionInterrupt, model.GlobAny, effectDeny})
		rules = append(rules, denyRules(orchestratorToolNames)...)
	}
	if spec.Role == model.RoleDirectInterlocutor || spec.Role == model.RolePlanningAuthor {
		// Native file writes let these roles deliver authored documents when the
		// user asks for it; this permission is independent of their VFS grant.
		// V2 folds write and patch into edit, so one rule covers both.
		rules = append(rules, permissionRule{model.OpenCodeToolEdit, model.GlobAny, effectAllow})
		rules = append(rules, sensitiveRules(model.OpenCodeToolEdit, effectDeny)...)
		rules = append(rules, permissionRule{model.OpenCodeToolEdit, eventStoreResource, effectDeny})
	}
	rules = append(rules, denyRules(automationTools)...)
	// Recording, reading, and listing sessions are open to every crew agent; the
	// session lifecycle belongs to the orchestrator and the roles holding the
	// user interface.
	for _, name := range []string{model.MemoryToolRecord, model.MemoryToolSearch, model.MemoryToolRead, model.MemoryToolSessions} {
		rules = append(rules, permissionRule{model.MemoryPrefixedToolName(name), model.GlobAny, effectAllow})
	}
	lifecycleEffect := effectDeny
	if spec.Role == model.RoleOrchestrator || spec.Role.HoldsInterface() {
		lifecycleEffect = effectAllow
	}
	for _, name := range []string{model.MemoryToolContinueSession, model.MemoryToolCloseSession} {
		rules = append(rules, permissionRule{model.MemoryPrefixedToolName(name), model.GlobAny, lifecycleEffect})
	}
	rules = append(rules, skillRules(spec.Skills, archifyEnabled)...)
	// VFS access is an explicit per-instance grant, not a role-derived default.
	rules = append(rules, vfsPermissionRules(spec.VFSCapabilities)...)
	// The mutation skill rule comes after skillRules so it decides alone: only
	// an execution instance that stages its own work reads it.
	skillEffect := effectDeny
	if spec.Role == model.RoleExecution && slices.Contains(spec.VFSCapabilities, model.VFSCapabilityWrite) {
		skillEffect = effectAllow
	}
	rules = append(rules, permissionRule{actionSkill, vfsMutationSkill, skillEffect})
	deliverResultEffect := effectDeny
	if slices.Contains(spec.Skills, resultHandoffSkill) {
		deliverResultEffect = effectAllow
	}
	rules = append(rules, permissionRule{model.ToolDeliverResult, model.GlobAny, deliverResultEffect})
	rules = append(rules, interlocutorRules(spec.Role)...)
	return append(rules, consentRule(effectAsk))
}

// modelRef renders the agent's model in V2's compact "provider/model#variant"
// form. Without a variant it returns the plain provider/model reference.
func modelRef(ref, variant string) string {
	if variant == model.Empty {
		return ref
	}
	return ref + opencodeapi.VariantSeparator + variant
}

// eventStoreResource is every workspace's event store, <state>/workspaces/<hash>/events.db
// (model.WorkspaceStateRoot), as a permission resource under any state root.
// The trailing glob covers SQLite's -wal, -shm and -journal siblings, which hold recent rows.
var eventStoreResource = globAnyDir + model.WorkspacesDirName + model.Slash + model.GlobAny + model.Slash + model.EventStoreFileName + model.GlobAny

// sensitiveRules follows a blanket allow for action and projects
// model.SensitivePathRules in their order, so the last match decides as the
// model's matcher does: an exempt template returns to allow, except inside a
// credential store.
func sensitiveRules(action, effect string) []permissionRule {
	canonical := model.SensitivePathRules()
	rules := make([]permissionRule, 0, len(canonical))
	for _, rule := range canonical {
		ruleEffect := effect
		if rule.Exempt {
			ruleEffect = effectAllow
		}
		rules = append(rules, permissionRule{action, globAnyDir + rule.Glob, ruleEffect})
		// OpenCode's "*" spans "/", so "**/*.env.*" also matches files under a
		// directory containing ".env." (e.g. docs/settings.env.d/readme.md).
		// Reopen descendants here; later rules and path-guard protect secrets inside.
		if !rule.Exempt && strings.HasSuffix(rule.Glob, model.GlobAny) && !strings.HasSuffix(rule.Glob, model.GlobDescendants) {
			rules = append(rules, permissionRule{action, globAnyDir + rule.Glob + model.GlobDescendants, effectAllow})
		}
	}
	return rules
}

// workspaceSensitiveRules projects model.WorkspaceSensitiveFileGlobs for the
// given action and effect. Credential stores are excluded.
func workspaceSensitiveRules(action, effect string) []permissionRule {
	globs := model.WorkspaceSensitiveFileGlobs()
	rules := make([]permissionRule, 0, len(globs))
	for _, glob := range globs {
		rules = append(rules, permissionRule{action, globAnyDir + glob, effect})
	}
	return rules
}

// credentialStoreRules re-applies credential store rules after workspace
// filename allows so store paths (including .env or .key inside them) keep
// their policy under last-match-wins.
func credentialStoreRules(action, effect string) []permissionRule {
	canonical := model.SensitivePathRules()
	var rules []permissionRule
	for _, rule := range canonical {
		if rule.Store {
			rules = append(rules, permissionRule{action, globAnyDir + rule.Glob, effect})
		}
	}
	return rules
}

// subagentRules allows every subagent except the harness-run maintenance
// cycles, which the orchestrator never dispatches as ordinary work. The
// denies follow the blanket allow so the last match wins.
func subagentRules(maintenance []string) []permissionRule {
	rules := []permissionRule{{actionSubagent, model.GlobAny, effectAllow}}
	ids := append([]string(nil), maintenance...)
	slices.Sort(ids)
	for _, id := range ids {
		rules = append(rules, permissionRule{actionSubagent, id, effectDeny})
	}
	return rules
}

// switchTools lend the chat interface; only the
// orchestrator, which owns the interface, may hand it out or reclaim it.
var switchTools = []string{"dispatch_switch"}

// interlocutorRules projects the interlocutor-stack tools by role: switching
// the interface is the orchestrator's alone, and handing a completed
// interlocution back is the direct_interlocutor's alone. No other role class
// ever holds chat (PIRS_ORCHESTRATION's IR-3/IR-17).
func interlocutorRules(role model.RoleClass) []permissionRule {
	switchEffect := effectDeny
	if role == model.RoleOrchestrator {
		switchEffect = effectAllow
	}
	handoffEffect := effectDeny
	if role == model.RoleDirectInterlocutor {
		handoffEffect = effectAllow
	}
	rules := make([]permissionRule, 0, len(switchTools)+1)
	for _, name := range switchTools {
		rules = append(rules, permissionRule{name, model.GlobAny, switchEffect})
	}
	return append(rules, permissionRule{model.ToolDispatchHandoff, model.GlobAny, handoffEffect})
}

// skillRules hides every Takt skill the agent is not designed to use, so its
// skill listing carries only its own.
func skillRules(designed []string, archifyEnabled bool) []permissionRule {
	var rules []permissionRule
	for _, id := range taktSkillIDs(archifyEnabled) {
		if !slices.Contains(designed, id) {
			rules = append(rules, permissionRule{actionSkill, id, effectDeny})
		}
	}
	return rules
}

// shellRules orders the Git rules, the VFS-CLI guard and the native-shell gate:
// model.GitPermissionRules projects the role's Git policy for its execution
// boundary, and no specialist drives the VFS CLI directly because its tools
// inject the harness identity.
func shellRules(role model.RoleClass, archifyReadOnly bool) []permissionRule {
	rules := append(gitRules(role), vfsShellRules()...)
	if role != model.RolePlanningAuthor && role != model.RoleDirectInterlocutor {
		return rules
	}
	// Their native shell runs unsandboxed and the VFS captures none of its
	// effects, so the user approves each command (PR-HAR-11). The last match
	// wins, so the narrower rules after the ask still decide alone: read-only
	// Git (and read-only Archify analysis when enabled) stay allowed, while
	// writing commands and harness CLIs remain gated or denied.
	gated := []permissionRule{{actionShell, model.GlobAny, effectAsk}}
	gated = append(gated, rules...)
	if archifyReadOnly {
		gated = append(gated, archifyReadOnlyShellRules()...)
	}
	return append(gated, harnessCLIShellDenies()...)
}

// archifyReadOnlyShellRules lets planning and direct interlocutors run Archify's
// read-only analysis and guide through the Takt launcher without approval, since
// the launcher owns its outputs and refuses baseline changes. These shells run
// natively, so any shell syntax after an allow asks again: only the launcher as
// written stays allowed, glob characters aside, and anchoring at the command
// start keeps an argument mention and the upstream CLI under the preceding ask.
func archifyReadOnlyShellRules() []permissionRule {
	launcher := archifyLauncherCommand
	rules := []permissionRule{{actionShell, launcher + model.Space + archifyGuideQuery, effectAllow}}
	for _, query := range archifyReadOnlyQueries {
		rules = append(rules, permissionRule{actionShell, launcher + model.Space + query + model.Space + model.GlobAny, effectAllow})
	}
	for _, shellSyntax := range archifyShellSyntax {
		rules = append(rules, permissionRule{actionShell, launcher + model.Space + model.GlobAny + shellSyntax + model.GlobAny, effectAsk})
	}
	return rules
}

// capabilityActions names the plugin tool each VFS capability grants.
var capabilityActions = []struct {
	capability model.VFSCapability
	action     string
}{
	{model.VFSCapabilityBind, vfsBindTool},
	{model.VFSCapabilityWrite, "vfs_write"},
	{model.VFSCapabilityRead, "vfs_read"},
	{model.VFSCapabilityDelete, "vfs_delete"},
	{model.VFSCapabilityDiscard, "vfs_discard"},
	{model.VFSCapabilityVerify, "vfs_verify"},
	{model.VFSCapabilityConsolidate, vfsConsolidateTool},
	{model.VFSCapabilityInspect, vfsInspectTool},
	{model.VFSCapabilityClaimList, "claim_list"},
	{model.VFSCapabilityClaimAssign, "claim_assign"},
	{model.VFSCapabilityClaimRelease, "claim_release"},
}

// vfsPermissionRules emits an explicit allow or deny for every plugin tool.
// OpenCode V2 has no per-agent tool map, so these action rules both hide denied
// tools and reject attempted calls. The grant is deliberately role-independent.
func vfsPermissionRules(capabilities []model.VFSCapability) []permissionRule {
	// Verifier adoption belongs to the harness, not to a model-facing tool.
	verifier := slices.Contains(capabilities, model.VFSCapabilityVerify)
	rules := make([]permissionRule, 0, len(capabilityActions))
	for _, a := range capabilityActions {
		effect := effectDeny
		if slices.Contains(capabilities, a.capability) && (a.action != vfsBindTool || !verifier) {
			effect = effectAllow
		}
		rules = append(rules, permissionRule{a.action, model.GlobAny, effect})
	}
	return rules
}

// gitRules projects model.GitPermissionRules into OpenCode's native rule shape
// without re-deriving the policy: an undeclared role keeps the deny, and effects
// and slice order are copied exactly because the last matching rule wins.
func gitRules(role model.RoleClass) []permissionRule {
	projected := model.GitPermissionRules(role)
	rules := make([]permissionRule, 0, len(projected))
	for _, canonical := range projected {
		rules = append(rules, permissionRule{actionShell, canonical.Pattern, canonical.Effect})
	}
	return rules
}

func vfsShellRules() []permissionRule {
	return []permissionRule{{actionShell, shellTaktVFS, effectDeny}, {actionShell, shellAnyTaktVFS, effectDeny}}
}
