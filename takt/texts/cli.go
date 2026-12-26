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

// Public CLI help, notices, errors, and linear output formatting copy.
const (
	CLIUsage = Brand + ` — meta harness for agent teams, on top of ` + OpenCodeLabel + ` v2.

Usage:
  takt-ai                  open the interactive setup
  takt-ai <command> [flags]

Commands:
  setup install|sync|uninstall   apply ` + Brand + ` to ` + OpenCodeLabel + ` without the TUI
      --plan-only                show what would change; change nothing
      --yes                      apply the change (required unless --plan-only)
      --input FILE               setup request JSON, or - for stdin
                                 (default on a terminal: the recorded installation, else the recommended setup)
      --root DIR                 home directory to act on (default: $HOME)
      --json                     machine-readable output
  setup default-request          print the recommended setup request
  restore [--root DIR]           put back the files ` + Brand + ` replaced
  memory start [--init]          start ` + Brand + ` Memory and confirm readiness
  memory mcp [--workspace DIR]   expose the memory MCP tools over stdio
  doctor                         check tools, configuration and capabilities
  version                        print the version
  help                           show this help`

	CLINonInteractiveNotice       = CLIUsage + "\ninteractive TUI requires a terminal; use `takt-ai setup ...` for non-interactive use"
	CLIVersionFmt                 = "takt-ai %s\n"
	CLIInvalidUsageFmt            = "invalid usage: %w"
	CLIUnexpectedArgFmt           = "invalid usage: unexpected argument %q"
	CLIUnknownCommandFmt          = "unknown command %q; run `takt-ai help` to see the commands\n"
	CLIInvalidSetupRequestFmt     = "invalid setup request: %w (pass --input FILE, or omit it on a terminal to use the recorded installation or the recommended setup)"
	CLIRefuseWithoutYesFmt        = "setup %s: refusing to change the environment without --yes (use --plan-only to preview first)"
	CLILeftAsIsNoticeFmt          = "Left as is (not affected by this operation, or kept earlier in the TUI): %s\n"
	CLIWarningPrefix              = "Warning: "
	CLIUninstallMemoryDecisionFmt = "setup uninstall: the memory in %s needs a retain or discard decision the CLI cannot make; open the TUI to decide"

	// Public memory and default-request subcommand usage/errors.
	CLIMemoryUsage         = "usage: takt-ai memory serve|mcp|start"
	CLIMemoryUnknownCmdFmt = "unknown memory command %q (valid: serve, mcp, start)"
	CLIMemoryMCPUsage      = "usage: takt-ai memory mcp [--crew] [--workspace <dir>]"
	CLIMemoryStartUsage    = "usage: takt-ai memory start [--init]"
	CLIDefaultRequestUsage = "usage: takt-ai setup default-request"

	// User-facing CodeGraph availability error.
	CLICodeGraphUnavailableFmt = CodeGraphLabel + " %s is unavailable; reinstall " + Brand + " before opening this workspace"

	// Plan, result, verification, cancellation, and conflict output copy.
	CLILabeledLineFmt         = "  [%s] %s — %s\n"
	CLIIndent                 = "  "
	CLIIndentLineFmt          = "  %s\n"
	CLIPathTagFmt             = "  [%s] %s\n"
	CLIPlanHeaderFmt          = "Plan for %s (nothing changes without --yes)\n"
	CLIPlanRowAgents          = "Agents"
	CLIPlanRowSkills          = "Skills"
	CLIPlanRowMCPServers      = "MCP servers"
	CLIPlanRowIntegrations    = "Integrations"
	CLIPlanRowFiles           = "Files"
	CLIPlanManagedFilesFmt    = "%d managed"
	CLIPlanRowFmt             = "  %-13s %s\n"
	CLIConflictsHeading       = "\nConflicts that require a decision (only available in the TUI):"
	CLIUninstallPlanHeaderFmt = "Plan for uninstall: %d file(s) to remove, %d file(s) preserved.\n"
	CLIUninstallPreserveFmt   = "  [preserve] %s — %s (%s)\n"
	CLIUninstallRestoreFmt    = "  [restore] %s — content from before " + Brand + " was installed\n"
	CLIUninstallCompleteFmt   = "Uninstall complete: %d removed, %d preserved.\n"
	CLIUninstallIncompleteFmt = "Uninstall incomplete: %d removed, %d preserved, %d not finished.\n"
	CLIPartialFailedFmt       = "%s failed after applying partial work: %v\n"
	CLIDeploymentSummaryFmt   = "%s %s: %d changed, %d unchanged.\n"

	CLIStatusComplete   = "complete"
	CLIStatusIncomplete = "incomplete"
	CLIStatusPartial    = "partial"

	CLITagRemove     = "remove"
	CLITagRemoved    = "removed"
	CLITagPreserved  = "preserved"
	CLITagRestored   = "restored"
	CLITagChanged    = "changed"
	CLITagIncomplete = "incomplete"
	CLITagRetained   = "retained"
	CLITagApplied    = "applied"
	CLITagModified   = "modified"

	CLIVerificationHeading = "Verification:"
	CLIVerifyReadyLine     = "  Ready: yes"

	CLICancelledNoneFmt    = "%s cancelled before any change was applied. " + OutcomeNothing + "\n"
	CLICancelledPartialFmt = "%s cancelled after applying %d of %d changes.\n"
	CLINotAppliedStaysFmt  = "Not applied: %d. The applied changes stay in place.\n"
	CLICancelledRetryFmt   = "Run takt-ai setup %s again to finish the remaining changes; it checks the actual files first.\n"

	CLIBlockOnConflictsFmt = "setup %s: %d file(s) require a decision the CLI cannot make; open the TUI to resolve them:\n"
	CLIBlockOnModifiedFmt  = "setup uninstall: %d modified file(s) need a keep or remove decision the CLI cannot make; open the TUI to decide:\n"
)

// Setup command errors and the wraps around its I/O.
const (
	CLISetupCancelled                 = "setup cancelled"
	CLIOpenInputFmt                   = "open input: %w"
	CLIWriteNoticeFmt                 = "write notice: %w"
	CLIWriteWarningFmt                = "write warning: %w"
	CLIWriteOutputFmt                 = "write output: %w"
	CLIPlanFailedFmt                  = "plan %s: %w"
	CLISetupFailedFmt                 = "setup %s: %w"
	CLIRestoreFailedFmt               = "restore: %w"
	CLIUninstallInspectMemoryDirsFmt  = "setup uninstall: inspect memory directories beside %s: %w"
	CLIUninstallInspectMemoryStoreFmt = "setup uninstall: inspect memory store %s: %w"
	CLIMultipleJSONValues             = "multiple JSON values"
	CLIRenderPlanUnsupportedFmt       = "render plan: unsupported plan type %T"
	CLIRenderResultUnsupportedFmt     = "render result: unsupported result type %T"
)

// Flag help shared by takt-ai commands.
const (
	FlagWorkspaceUsage      = "workspace"
	FlagWorkspaceStoreUsage = "workspace governed by the store"
	FlagRequestUsage        = "harness JSON request"
)
