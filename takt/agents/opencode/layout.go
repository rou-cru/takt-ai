// Package opencode renders native OpenCode configuration from catalog
// references.
package opencode

import (
	"path"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/shared"
	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

const (
	configDir           = model.OpenCodeConfigDir
	packageName         = "takt"
	architectID         = "architect"
	ArchifyBridgeSkill  = "takt-archify"
	contextPathCapacity = 11 // Context files plus role/mode clauses, memory clause, role memory skill, and optional Archify clause.
)

// Context prompt entries.
const (
	promptModePrimary           = "context.mode_primary"
	promptModeInterlocutor      = "context.mode_interlocutor"
	promptModeSubagent          = "context.mode_subagent"
	promptEngineeringGuidelines = "context.engineering_guidelines"
	promptRepoCopyClause        = "context.repo_copy_clause"
	promptMemoryDialogueClause  = "context.memory_dialogue_clause"
	promptMemoryClause          = "context.memory_clause"
	promptArchifyAuthoring      = "context.archify_authoring"
	promptArchifyClause         = "context.archify_clause"
)

// ConfigDir is OpenCode's config root, relative to the install root.
func ConfigDir() string { return configDir }

// ConfigPath returns the OpenCode config file path relative to the install root.
func ConfigPath() string { return model.OpenCodeConfigRelativePath }

// AutonomousConfigPath returns the path of the config layer that grants the
// crew's consents, relative to the install root.
func AutonomousConfigPath() string { return DeployPath(autonomousConfigFile) }

// SandboxConfigPath returns the path of the config layer that allows
// workspace secret file names inside a sandbox, relative to the install root.
func SandboxConfigPath() string { return DeployPath(sandboxConfigFile) }

// AutonomousSandboxConfigPath returns the path of the config layer that
// combines autonomous approvals with sandbox workspace secret file rules,
// relative to the install root.
func AutonomousSandboxConfigPath() string { return DeployPath(autonomousSandboxConfigFile) }

// CLIConfigPath returns the terminal client configuration's home-relative path.
func CLIConfigPath() string { return model.OpenCodeCLIConfigRelativePath }

// DeployPath returns the deployed location of a package file at rel.
func DeployPath(rel string) string { return path.Join(configDir, packageName, rel) }

// FileRef returns the {file:...} reference OpenCode resolves relative to the config root.
func FileRef(rel string) string { return fileRefOpen + packageName + model.Slash + rel + fileRefClose }

// AgentMode is primary for the orchestrator, all for interlocutors, subagent otherwise.
func AgentMode(role model.RoleClass) string {
	switch {
	case role == model.RoleOrchestrator:
		return opencodeapi.AgentModePrimary
	case role.HoldsInterface():
		return opencodeapi.AgentModeAll
	default:
		return opencodeapi.AgentModeSubagent
	}
}

// ComposePrompt chains BASELINE, PERSONA, SOUL and OPERATIONS by file
// reference, then the memory clause and the role's memory skill (RET-4), and
// Archify guidance when Archify is selected and the agent declares the Takt
// Archify skill.
func ComposePrompt(def catalog.AgentDefinition, instanceID string, components ...model.ComponentID) string {
	parts := make([]string, 0, contextPathCapacity)
	for _, p := range def.ContextPaths() {
		parts = append(parts, FileRef(p))
	}
	switch AgentMode(def.Role) {
	case opencodeapi.AgentModePrimary:
		parts = append(parts, prompts.Default().MustRender(promptModePrimary, nil))
	case opencodeapi.AgentModeAll:
		parts = append(parts, prompts.Default().MustRender(promptModeInterlocutor, nil))
	default:
		parts = append(parts, prompts.Default().MustRender(promptModeSubagent, nil))
	}
	if def.Role == model.RoleOrchestrator || def.Role == model.RoleExecution || instanceID == architectID {
		parts = append(parts, prompts.Default().MustRender(promptEngineeringGuidelines, nil))
	}
	if def.Role == model.RoleDirectInterlocutor || def.Role == model.RolePlanningAuthor {
		parts = append(parts, prompts.Default().MustRender(promptRepoCopyClause, nil))
	}
	if def.Role == model.RoleOrchestrator || def.Role.HoldsInterface() {
		parts = append(parts, prompts.Default().MustRender(promptMemoryDialogueClause, nil))
	}
	memorySkill := shared.MemorySkillID(instanceID)
	parts = append(parts, MemoryClause(memorySkill), skillFileRef(memorySkill))
	if slices.Contains(components, model.ComponentArchify) && slices.Contains(def.Skills, ArchifyBridgeSkill) {
		parts = append(parts, ArchifyClause(def.Role))
	}
	return strings.Join(parts, promptPartSeparator)
}

// MemoryClause states how consumed entries are read (CTX-11), names the
// contract skill, and gives the deployed directory the role's memory skill,
// injected after it, resolves its relative paths under.
func MemoryClause(memorySkill string) string {
	return prompts.Default().MustRender(promptMemoryClause, map[string]string{
		prompts.VarContractSkill:  shared.ContractSkillID,
		prompts.VarMemorySkillDir: homeEnvRef + model.Slash + model.OpenCodeSkillsDir + model.Slash + memorySkill + model.Slash,
	})
}

// skillFileRef returns the {file:...} reference to a deployed skill's
// descriptor, relative to the config root.
func skillFileRef(skill string) string {
	return fileRefOpen + model.OpenCodeSkillsSubdir + model.Slash + skill + model.Slash + catalog.SkillFileName + fileRefClose
}

// ArchifyClause names the Archify launcher and the bridge skill. Roles granted
// the upstream archify skill also learn when to author with it, and carry the
// upstream rules line that limits explainer pages to requests.
func ArchifyClause(role model.RoleClass) string {
	authoring := model.Empty
	if !role.ReadOnly() {
		authoring = prompts.Default().MustRender(promptArchifyAuthoring, nil)
	}
	return prompts.Default().MustRender(promptArchifyClause, map[string]string{
		prompts.VarLauncher:  model.ArchifyLauncherRelPath,
		prompts.VarSkill:     ArchifyBridgeSkill,
		prompts.VarAuthoring: authoring,
	})
}
