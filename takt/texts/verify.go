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

package texts

// Verification check explanations and report summary copy.
const (
	VerifyInstallationUnknownFmt       = "Cannot identify managed installation: %v"
	VerifyOrchestratorRequiresOpenCode = "The selectable orchestrator requires an installed " + OpenCodeLabel + " target; no other native projection is provided yet."
	VerifyReloadFailedFmt              = OpenCodeLabel + " configuration reload failed: %v"
	VerifyReloadOK                     = OpenCodeLabel + " configuration reload completed after deployment."
	VerifyFinalNote                    = "LLM execution and " + Brand + " runtime enforcement were not tested."

	VerifyAgentInventoryQueryFailedFmt = "Cannot query native " + OpenCodeLabel + " agent inventory: %v"
	VerifyOrchestratorExposed          = "Native " + OpenCodeLabel + " API exposes the " + Brand + " orchestrator as a selectable primary agent."
	VerifyOrchestratorMissing          = "Native " + OpenCodeLabel + " API does not expose a selectable " + Brand + " orchestrator."
	VerifyAgentCatalogLoadFailedFmt    = "Cannot load " + Brand + " agent catalog: %v"
	VerifyAgentsMissingPrefix          = "Native " + OpenCodeLabel + " is missing delegatable " + Brand + " agents: "
	VerifyAgentsRegisteredFmt          = "Native " + OpenCodeLabel + " registered all %d " + Brand + " subagents."

	VerifyDefaultModelResolveFailedFmt = "Cannot resolve " + OpenCodeLabel + "'s default model: %v"
	VerifyDefaultModelUnresolved       = OpenCodeLabel + " did not resolve a default model for agents without an explicit model assignment."
	VerifyDefaultModelResolvedFmt      = OpenCodeLabel + " resolved the default model %s."

	VerifyInstalledSelectionReadFailedFmt = "Cannot read the installed component selection: %v"
	VerifySkillCatalogLoadFailedFmt       = "Cannot load " + Brand + " skill catalog: %v"
	VerifySkillsQueryFailedFmt            = "Cannot query native " + OpenCodeLabel + " skills: %v"
	VerifySkillsMissingPrefix             = "Native " + OpenCodeLabel + " is missing " + Brand + " skills: "
	VerifySkillsDiscoveredFmt             = "Native " + OpenCodeLabel + " discovered all %d " + Brand + " skills."

	VerifyPluginsQueryFailedFmt = "Cannot query native " + OpenCodeLabel + " plugins: %v"
	VerifyPluginFailedPrefix    = OpenCodeLabel + " reports a failed plugin: "
	VerifyPluginsMissingPrefix  = OpenCodeLabel + " did not load " + Brand + " plugins: "
	VerifyPluginsActiveFmt      = OpenCodeLabel + " reports %d active server plugins, including all " + Brand + " server plugins. TUI execution is not exposed by this API."

	VerifyMCPConfigReadFailedFmt  = "Cannot read installed MCP configuration: %v"
	VerifyMCPIntegrationAbsentFmt = "Required managed %s integration is absent from installed configuration."
	VerifyMCPStatusQueryFailedFmt = "Cannot query " + OpenCodeLabel + " MCP status: %v"
	VerifyMCPNotRegistered        = OpenCodeLabel + " did not report the managed MCP server as registered."
	VerifyMCPConnected            = OpenCodeLabel + " API reports the MCP server connected."
	VerifyMCPStateFmt             = OpenCodeLabel + " API reports MCP state %q."

	// Shared memory-service health descriptions used by both verify and doctor.
	MemoryDirResolveFailedFmt       = "Cannot resolve the memory directory: %v"
	MemoryServiceUnreachableFmt     = "No memory service answers in %s."
	MemoryServiceMalformedFmt       = "Memory service in %s answered with a malformed response: %v"
	MemoryServiceNotReadyFmt        = "Memory service %s is not ready (%s): %s"
	MemoryServiceUncoveredFmt       = "Memory service %s is ready, but %d of %d entries have no semantic vector."
	MemoryServiceEmbeddingFailedFmt = "Memory service %s cannot embed entries: %s"
	MemoryServiceReadyFmt           = "Memory service %s is ready: %d entries, all with semantic vectors."
)

// Installed OpenCode MCP configuration validation errors.
const (
	VerifyUnsupportedMCPTargetFmt = "unsupported MCP target %s"
	VerifyMCPNotObjectFmt         = OpenCodeLabel + " mcp must be an object containing servers: %w"
	VerifyMCPServersNullFmt       = OpenCodeLabel + " mcp.%s must be an object"
	VerifyMCPServersNotObjectFmt  = OpenCodeLabel + " mcp.%s must be an object: %w"
	VerifyMCPServerMissingTypeFmt = OpenCodeLabel + " MCP server %q is missing required type"
	VerifyMCPCommandMissingFmt    = OpenCodeLabel + " local MCP server %q is missing required command array"
	VerifyMCPCommandNotArrayFmt   = OpenCodeLabel + " local MCP server %q command must be an array: %w"
	VerifyMCPCommandEmptyFmt      = OpenCodeLabel + " local MCP server %q command array must not be empty"
	VerifyMCPCommandPartEmptyFmt  = OpenCodeLabel + " local MCP server %q command[%d] must not be empty"
)
