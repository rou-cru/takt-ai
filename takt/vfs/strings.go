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

package vfs

import "github.com/rou-cru/takt-ai/takt/model"

// Refusal guidance the VFS renders from the prompts registry.
const (
	promptNoHeldBinding                  = "refusal.vfs.no_held_binding"
	promptSeveralHeldBindings            = "refusal.vfs.several_held_bindings"
	promptVerdictReadAgain               = "refusal.vfs.verdict_read_again"
	promptUnknownAuthorKey               = "refusal.vfs.unknown_author_key"
	promptOrchestratorOnly               = "refusal.vfs.orchestrator_only"
	promptStaleAcceptance                = "refusal.vfs.stale_acceptance"
	promptGateKeyNotAuthor               = "refusal.vfs.gate_key_not_author"
	promptOtherRootSession               = "refusal.vfs.other_root_session"
	promptKeyNotHeld                     = "refusal.vfs.key_not_held"
	promptForeignAuthorWithInputs        = "refusal.vfs.foreign_author_with_inputs"
	promptForeignAuthorNoInputs          = "refusal.vfs.foreign_author_no_inputs"
	promptStagedReadUseVFS               = "refusal.vfs.staged_read_use_vfs"
	promptNotYourGate                    = "refusal.vfs.not_your_gate"
	promptUnadmittedDelegation           = "refusal.vfs.unadmitted_delegation"
	promptHeldWithOtherScope             = "refusal.vfs.held_with_other_scope"
	promptReleaseStillRunning            = "refusal.vfs.release_still_running"
	promptCallerDelegationMismatch       = "refusal.vfs.caller_delegation_mismatch"
	promptLaunchPreparationIncomplete    = "refusal.vfs.launch_preparation_incomplete"
	promptLaunchAmbiguousRetainedClaim   = "refusal.vfs.launch_ambiguous_retained_claim"
	promptLaunchNoPendingClaim           = "refusal.vfs.launch_no_pending_claim"
	promptVerifierAuthorKeysEmpty        = "refusal.vfs.verifier_author_keys_empty"
	promptVerifierAuthorKeysInvalid      = "refusal.vfs.verifier_author_keys_invalid"
	promptVerifierInvariantsMismatch     = "refusal.vfs.verifier_invariants_mismatch"
	promptVerifierAuthorContinue         = "refusal.vfs.verifier_author_continue"
	promptVerifierGCCycleAuthor          = "refusal.vfs.verifier_gc_cycle_author"
	promptPathSensitive                  = "refusal.vfs.path_sensitive"
	promptRunningUnitExitOwn             = "refusal.vfs.running_unit_exit_own"
	promptRunningUnitExitForeign         = "refusal.vfs.running_unit_exit_foreign"
	promptPrivateState                   = "refusal.vfs.private_state"
	promptPathInOutbox                   = "refusal.vfs.path_in_outbox"
	promptPathProtected                  = "refusal.vfs.path_protected"
	promptPathOutsideScope               = "refusal.vfs.path_outside_scope"
	promptShellWorkspaceIsCwd            = "refusal.vfs.shell_workspace_is_cwd"
	promptShellWorkdirUnavailable        = "refusal.vfs.shell_workdir_unavailable"
	promptShellGitCredentials            = "refusal.vfs.shell_git_credentials"
	promptShellKernelBlockedStaged       = "refusal.vfs.shell_kernel_blocked_staged"
	promptShellKernelBlockedReadonly     = "refusal.vfs.shell_kernel_blocked_readonly"
	promptShellKernelBlockedReadonlyNoOB = "refusal.vfs.shell_kernel_blocked_readonly_no_outbox"
	promptVerifierNoGates                = "refusal.vfs.verifier_no_gates"
	promptEditHeldByClaimSpecialist      = "refusal.vfs.edit_held_by_claim_specialist"
	promptShellSandboxUnavailable        = "refusal.vfs.shell_sandbox_unavailable"
	promptCollision                      = "refusal.vfs.collision"
	promptStaleVerdict                   = "refusal.vfs.stale_verdict"
	promptStagedWork                     = "refusal.vfs.staged_work"
	promptNoActiveBinding                = "refusal.vfs.no_active_binding"
	promptUnitHoldsOtherSpecialist       = "refusal.vfs.unit_holds_other_specialist"
	promptUnitHoldsOtherSpecialistAuthor = "refusal.vfs.unit_holds_other_specialist_author"
	promptUnitHoldsOtherScope            = "refusal.vfs.unit_holds_other_scope"
	promptUnitHoldsOtherScopeAuthor      = "refusal.vfs.unit_holds_other_scope_author"
	promptRevokeStagedWork               = "refusal.vfs.revoke_staged_work"
	promptSensitiveInspection            = "refusal.vfs.sensitive_inspection"
	promptClaimExposesInspection         = "refusal.vfs.claim_exposes_inspection"
	promptClaimExposesInspectionAuthor   = "refusal.vfs.claim_exposes_inspection_author"
	promptNativeEditRefused              = "refusal.vfs.native_edit_refused"
	promptClaimStagedExit                = "refusal.vfs.claim_staged_exit"
	promptCallConsumed                   = "refusal.vfs.call_consumed"
	promptStagedRevisionMoved            = "refusal.vfs.staged_revision_moved"
	promptReadsCollide                   = "refusal.vfs.reads_collide"
	promptPathReadInFlight               = "refusal.vfs.path_read_in_flight"
	promptShellAlreadyPrepared           = "refusal.vfs.shell_already_prepared"
	promptShellMoved                     = "refusal.vfs.shell_moved"
	promptShellNotPrepared               = "refusal.vfs.shell_not_prepared"
	promptShellEarlierExecution          = "refusal.vfs.shell_earlier_execution"
	promptShellNoLongerOwned             = "refusal.vfs.shell_no_longer_owned"
	promptShellAlreadyStarted            = "refusal.vfs.shell_already_started"
	promptShellNotArmed                  = "refusal.vfs.shell_not_armed"
	promptCodeQueryUnscoped              = "refusal.vfs.code_query_unscoped"
	promptSensitivityUnresolved          = "refusal.vfs.sensitivity_unresolved"
	promptEditClaimUnresolved            = "refusal.vfs.edit_claim_unresolved"
)

// Journal outcomes and the references telemetry correlates journal work by.
const (
	outcomeDenied      = "denied"
	outcomeFailed      = "failed"
	outcomeNotFound    = "not_found"
	outcomeRestored    = "restored"
	outcomeInterrupted = "interrupted"
	outcomeRejected    = "rejected"
	outcomePassed      = "passed"

	journalRefPrefix    = "journal/"
	checkpointRefPrefix = "checkpoint/"
	// checkpointNameFmt names a consolidation checkpoint the caller left unnamed: author key @ revision.
	checkpointNameFmt = "%s@%d"
)

// Flush checkpoint labels, by the step of a flush, restore or discard they record.
const (
	flushPreparedLabel  = "prepared"
	flushVerifiedLabel  = "verified"
	discardLabelPrefix  = "discard/"
	checkpointBefore    = "before/"
	checkpointAfter     = "after/"
	checkpointRestored  = "restored/"
	checkpointRestoring = "restore-before/"
)

// Tokens composing keys, identifiers and listings.
const (
	// keySeparator joins the parts of a composite map key or hashed record.
	keySeparator = "\x00"
	// hexIDFmt renders a random identifier.
	hexIDFmt = "%x"
	// tempNameFmt names a temp sibling: its prefix, then a random identifier.
	tempNameFmt = "%s%x"
	// emptyDeltaJSON is the encoding of a delta that stages nothing.
	emptyDeltaJSON = "{}"
)

// Workspace names the VFS protects or reads.
const (
	gitDirName       = ".git"
	venvDirName      = ".venv"
	gitIgnoreFile    = ".gitignore"
	gitDirPrefix     = gitDirName + model.Slash
	homeAlias        = "~"
	homeAliasPrefix  = homeAlias + model.Slash
	extSelectorStart = "*."
	// selectorMetaChars may not follow the "*" of an extension selector.
	selectorMetaChars = "/*?["
	recursiveGlob     = "**"
	// pathSeparators are both slash forms a host path may use.
	pathSeparators = `/\`
	// forbiddenPathChars never appear in a canonical workspace path.
	forbiddenPathChars = "\\\x00\r\n"
)
