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

package opencode

import "github.com/rou-cru/takt-ai/takt/model"

// OpenCode native permission actions.
const (
	actionShell     = "shell"
	actionSubagent  = "subagent"
	actionInterrupt = "interrupt"
	actionSkill     = "skill"
)

// Permission effects, the canonical values model owns.
const (
	effectAllow = model.GitEffectAllow
	effectAsk   = model.GitEffectAsk
	effectDeny  = model.GitEffectDeny
)

// Plugin tool actions the renderer grants or denies by name.
const (
	vfsBindTool = "vfs_bind"
)

// Glob fragments of permission resources.
const (
	globAnyDir = "**/"
)

// Shell patterns of the Git commands every agent asks the user before running.
const (
	shellGitPush      = "git push"
	shellGitPushAny   = "git push *"
	shellGitPushForce = "git push --force *"
	shellGitRebase    = "git rebase *"
	shellGitResetHard = "git reset --hard *"
	shellGitClean     = "git clean"
	shellGitCleanAny  = "git clean *"
	shellGitRestore   = "git restore *"
)

// Shell patterns of the harness CLIs agents never drive directly.
const (
	shellTaktMemory      = "takt-ai memory*"
	shellAnyTaktMemory   = "*takt-ai memory*"
	shellTaktGC          = "takt-ai gc*"
	shellAnyTaktGC       = "*takt-ai gc*"
	shellTaktDispatch    = "takt-ai dispatch*"
	shellAnyTaktDispatch = "*takt-ai dispatch*"
	shellTaktVFS         = "takt-ai vfs*"
	shellAnyTaktVFS      = "*takt-ai vfs*"
)

// Archify launcher shell rules for read-only roles.
const (
	archifyLauncherCommand = "node " + model.HomePrefix + model.ArchifyLauncherRelPath
	archifyGuideQuery      = "guide"
)

// archifyReadOnlyQueries are the launcher queries read-only roles run without approval.
var archifyReadOnlyQueries = []string{"code-analysis check", "code-analysis task", "code-analysis drift", archifyGuideQuery}

// archifyShellSyntax are the characters that make a launcher command ask again.
var archifyShellSyntax = []string{"'", `"`, `\`, "`", "$", "~", ">", "<", "|", ";", "&", "(", ")", "{", "}", "["}

// OpenCode's built-in agents Takt disables.
const (
	builtinAgentBuild   = "build"
	builtinAgentPlan    = "plan"
	builtinAgentGeneral = "general"
	builtinAgentExplore = "explore"
)

// Config documents and references.
const (
	cliSchemaURL                = "https://opencode.ai/v2/cli.json"
	autonomousConfigFile        = "autonomous.json"
	sandboxConfigFile           = "sandbox.json"
	autonomousSandboxConfigFile = "autonomous-sandbox.json"
	mcpTypeRemote               = "remote"
	fileRefOpen                 = "{file:./"
	fileRefClose                = "}"
	homeEnvRef                  = "{env:HOME}"
	promptPartSeparator         = model.Newline + model.Newline
)

// Deployed plugin files, relative to the plugins directory.
const (
	pluginsSubdir    = model.Slash + model.OpenCodePluginsDir + model.Slash
	MemoryPluginFile = "takt-memory.ts"
	DagPluginFile    = "takt-dag/tui.tsx"
	SharedPluginFile = "takt-lib/shared.ts"
)

// Prompt and UI text owners of each plugin.
const (
	ownerMemoryPlugin = "plugin/takt-memory"
	ownerVFSPlugin    = "plugin/takt-vfs"
	ownerDagPlugin    = "plugin/takt-dag"
)

// Server plugin IDs OpenCode reports in /api/plugin.
const (
	pluginIDMemory = "takt.memory"
	pluginIDVFS    = "takt.vfs"
)

// Plugin source placeholders, each quoted once in its plugin.
const (
	placeholderQuote           = `"`
	placeholderAIBinary        = "__TAKT_AI_BINARY__"
	placeholderConfirmationPfx = "__TAKT_CONFIRMATION_PREFIX__"
	placeholderCrewRoster      = "__TAKT_CREW_ROSTER__"
	placeholderMemoryWire      = "__TAKT_MEMORY_WIRE__"
	placeholderPrompts         = "__TAKT_PROMPTS__"
	placeholderUITexts         = "__TAKT_UI_TEXTS__"
	placeholderOrchestratorID  = "__TAKT_ORCHESTRATOR_ID__"
	placeholderVFSAuthors      = "__TAKT_VFS_AUTHORS__"
	placeholderMemoryTools     = "__TAKT_MEMORY_TOOLS__"
	placeholderResultAgents    = "__TAKT_RESULT_AGENTS__"
	placeholderVFSTools        = "__TAKT_VFS_TOOLS__"
	placeholderVFSErrorCodes   = "__TAKT_VFS_ERROR_CODES__"
	placeholderMaxRationale    = "__TAKT_MAX_RATIONALE__"
	placeholderMemoryCommand   = "__TAKT_MEMORY_COMMAND__"
	placeholderIPC             = "__TAKT_IPC__"
	placeholderToolNames       = "__TAKT_TOOL_NAMES__"
	placeholderHistory         = "__TAKT_HISTORY__"
	placeholderObs             = "__TAKT_OBS__"
	placeholderMemoryScopes    = "__TAKT_MEMORY_SCOPES__"
	placeholderMemoryRPC       = "__TAKT_MEMORY_RPC__"
	placeholderExecutionMode   = "__TAKT_EXECUTION_MODE__"
)

// Keys of the memory wire, memory command and memory tool maps the plugins read.
const (
	wireKeyToolPrefix          = "tool_prefix"
	wireKeyRecord              = "record"
	wireKeyBind                = "bind"
	wireKeyAdminPath           = "admin_path"
	wireKeyRead                = "read"
	wireKeyCommand             = "command"
	wireKeyStart               = "start"
	wireKeyEnvApprovals        = "env_approvals"
	wireKeyApprovalsAutonomous = "approvals_autonomous"
)
