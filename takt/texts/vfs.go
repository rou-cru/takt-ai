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

// Generic wraps that join a VFS sentinel with its detail, guidance or cause.
const (
	VFSWrapGuidanceFmt    = "%w; %s"
	VFSWrapPathFmt        = "%w on %s"
	VFSWrapDetailCauseFmt = "%w: %s: %w"
	VFSCollisionFmt       = "%v: %s"
)

// Operation, identity and storage sentinels.
const (
	VFSStaleRevision               = "vfs: revision changed"
	VFSInvalidIdentity             = "vfs: invalid operation identity"
	VFSCallConsumed                = "vfs: call already consumed"
	VFSNothingStaged               = "vfs: nothing is staged for that author key"
	VFSInvalidPath                 = "vfs: non-canonical, aliased or unsupported path"
	VFSScopeDenied                 = "vfs: mutation outside declared ownership"
	VFSMissingClaim                = "missing pending claim"
	VFSInvalidVerdict              = "vfs: invalid or stale verification verdict"
	VFSBaseChanged                 = "vfs: physical base changed; manual reconciliation required"
	VFSRecoveryRequired            = "vfs: incomplete consolidation; recovery required"
	VFSStoreFailed                 = "vfs: durable persistence failed; reopen required"
	VFSNoAdmission                 = "vfs: no admitted delegation"
	VFSCollision                   = "vfs: another agent is working on this file"
	VFSVerificationRequired        = "vfs: consolidation requires a passing verification verdict"
	VFSFailingVerdict              = "vfs: a current verification verdict failed; consolidating needs the user's explicit acceptance"
	VFSSelfVerification            = "vfs: an agent cannot verify its own delta"
	VFSFlushPartial                = "vfs: consolidation flush failed — staged state preserved for recovery"
	VFSUnknownCycle                = "vfs: no consolidated state retained for this cycle"
	VFSCycleDiverged               = "vfs: workspace diverged from what the cycle consolidated — not restored"
	VFSWorkspaceBusy               = "workspace busy"
	VFSSandboxUnavailable          = "vfs: kernel confinement backend unavailable"
	VFSShellDescendantsUnconfirmed = "vfs: shell descendants not confirmed terminated; delta retained unimported"
	VFSShellNotLaunched            = "vfs: shell command was not launched"
	VFSVerifierInvariantsMismatch  = "verifier invariants mismatch"
	VFSUnsupportedOperation        = "vfs: unsupported operation"
)

// Bindings, claims and verifier gates.
const (
	VFSIncompleteIdentityFmt       = "%w: a binding names its session, work unit and agent"
	VFSVerifierPreassignmentFmt    = "%w: verifier %q must adopt an orchestrator preassignment linked to author_key"
	VFSAgentHoldsAttemptFmt        = "%w: agent %q already holds a binding for attempt %q of unit %q"
	VFSVerifierGateIncompleteFmt   = "%w: a verifier gate names its session, unit, agent and specialist, and the author_key it judges"
	VFSVerifierAuthorUnknownFmt    = "%w: verifier author_key %q does not name another binding in the target session"
	VFSVerifierInvariantsDifferFmt = "%w: %w: verifier author_key %q is not judged against the same invariant set"
	VFSNotSpecialistInstanceFmt    = "%w: %q is not a catalog specialist instance"
	VFSNoCapabilityDeclarationFmt  = "%w: instance %q has no explicit VFS capability declaration"
	VFSCapabilityMissingFmt        = "%w: instance %q lacks VFS capability %q"
	VFSAgentHoldsThisAttemptFmt    = "%w: agent %q already holds a binding for this attempt of unit %q"
	VFSUnsupportedOperationFmt     = "%w: unsupported operation %q"
	VFSAssignmentIncompleteFmt     = "%w: an assignment names the specialist and at least one path"
	VFSVerifierGateScopeFmt        = "%w: verifier %q requires an empty-scope author_key gate assignment"
	VFSUnknownBindingKeyFmt        = "%w: %q is not a known binding key"
	VFSNotAuthorKeyFmt             = "%w: %q is not an author key"
	VFSReassignScopeEmptyFmt       = "%w: the new scope names at least one path"
	VFSAgentHoldsUnitFmt           = "%w: agent %q already holds a binding for unit %q"
)

// Maintenance (GC) cycle guard.
const (
	VFSGCMaintenanceMalformed   = "gc: malformed maintenance state refused; retry the same coordination call"
	VFSGCCycleInactive          = "gc: cycle no longer active"
	VFSGCCloseThroughCoordinate = `gc: GC cycle changes close through gc coordinate --request with action "verdict", "acceptance" or "no-change", not ordinary VFS closure`
	VFSGCMutationOutsideCollect = `gc: mutation refused outside collector phase; call gc coordinate --request with action "authorize" before vfs_write or vfs_delete`
	VFSGCPathOutsideScope       = "gc: path outside authorized scope; mutate only files the authorization returned"
	VFSGCLaneNoAttemptFmt       = "%w: a GC lane has no attempt in the execution history; attach both lanes, then authorize again"
	VFSPendingIdentityFmt       = "session=%s unit=%s agent=%s"
)

// Native inspection and path guards.
const (
	VFSUnsupportedInspectionToolFmt  = "%w: unsupported native inspection tool"
	VFSUnsupportedPathGuardActionFmt = "%w: unsupported path-guard action %q (want \"read\" or \"edit\")"
	VFSSensitivityUnresolvedFmt      = "%s refused: cannot resolve %s to check sensitivity: %w; %s"
	VFSEditClaimUnresolvedFmt        = "edit refused: cannot resolve %s to check whether a claim holds it: %w; %s"
	VFSEditHeldByClaimFmt            = "edit refused: %s is held by claim_key %s (root session %s, work unit %s, agent %s); %s"
	VFSClaimGateExitFmt              = "it is a verifier gate over author_key %s; it is freed with that author's work"
	VFSClaimIdleExitFmt              = "it holds no staged work: claim_release claim_key %s once its unit has ended; while its unit runs, %s"
)

// Operations and revisions.
const (
	VFSOperationNoCallFmt     = "%w: an operation names its call"
	VFSViewNotAuthorFmt       = "%w: view %q is not an author binding"
	VFSForeignViewReadOnlyFmt = "%w: another author's staged view is read-only"
	VFSGateNotAssignedViewFmt = "%w: this gate is not assigned to the author whose view %q it reads"
	VFSCurrentRevisionFmt     = "%w: current revision %d; re-read and issue a fresh call, or bind again to learn the current revision"
	VFSUnknownAuthorKeyFmt    = "%w: %q is not a known author key"
)

// Workspace paths, outbox and projected views.
const (
	VFSPathOutsideOutboxFmt      = "%w: %q is outside %s/"
	VFSDuplicateOutboxPathFmt    = "%w: duplicate outbox path %q"
	VFSNotRealDirectoryFmt       = "%w: %q is not a real directory"
	VFSNotRegularFileFmt         = "%w: %q is not a regular file"
	VFSClaimedAncestorSymlinkFmt = "%w: claimed path ancestor %q is a symlink"
	VFSProjectedNotRegularFmt    = "%w: projected path %q is not a regular file"
	VFSClaimedPathViaSymlinkFmt  = "%w: claimed path %q is reached through the symbolic link %q"
	VFSProjectedOutboxSymlinkFmt = "%w: projected outbox path %q cannot be a symlink"
	VFSStagedViewUnavailableFmt  = "vfs: staged view unavailable: %w"
	VFSStagedViewNotDirFmt       = "%w: staged view %q is not a directory"
	VFSResolveRootFmt            = "vfs: resolve workspace root: %w"
	VFSRootMissingFmt            = "vfs: workspace root does not exist: %w"
)

// Declared reads.
const (
	VFSReadSelectorNotExtensionFmt = "%w: read selector %q is not an extension pattern"
	VFSReadSelectorFmt             = "%w: read selector %q"
	VFSReadHeldItemFmt             = "%s (unit %s)"
)

// Repair requests and approvals.
const (
	VFSRepairInspectFailedFmt        = "repair cannot inspect %s: %w; retain the evidence and restore access to that file before requesting repair"
	VFSRepairIncompleteConsolidation = "incomplete consolidation; approve restoring its pre-flush snapshot, then evaluate the original operation again"
	VFSRepairConsolidationDiverged   = "incomplete consolidation diverged; approve keeping the current physical files and closing this effect as interrupted; manifest and staged evidence are retained"
	VFSRepairManifestStale           = "manifest repair approval is stale; no files changed; request approval for the current manifest and physical state"
	VFSRepairCycleDiverged           = "GC cycle rollback diverged; approve keeping current files and closing this exact cycle as interrupted, retaining snapshots and deltas without acceptance"
	VFSRepairCycleStale              = "cycle repair approval is stale; request approval for the current cycle and physical state"
	VFSRepairCycleNotDivergent       = "cycle is no longer divergent; use its normal safe abort"
)

// Verdicts and invariants.
const (
	VFSInvariantRefInvalidFmt  = "%w: invariant %q is not a valid Takt memory entry reference"
	VFSInvariantDocumentFmt    = "%w: invariant document %q: %w"
	VFSVerdictNothingStagedFmt = "%w: the author has no staged work to judge; verify once it stages work"
	VFSVerdictRevisionFmt      = "%w: the verdict names revision %d but the staged work is at revision %d; re-verify at revision %d"
	VFSVerdictHashFmt          = "%w: the verdict names a delta hash the staged work no longer has; re-verify with the current hash"
	VFSVerdictNoFindingFmt     = "%w: a failing verdict states its finding; attach it again with the finding"
	VFSVerdictIncompleteFmt    = "%w: a verdict names a bound verifier, a bound author and a call"
	VFSVerifierNotAssignedFmt  = "%w: verifier %q is not assigned to judge author %q"
	VFSGateReplacedFmt         = "%w: a later delegation of %q replaced gate %q over author %q; only that delegation attaches its verdict"
	VFSFailingFindingFmt       = "%w: finding: %s"
)

// Store and journal.
const (
	VFSLockHeldTooLongFmt      = "%w: another harness command held the lock for longer than %s s; retry the same call"
	VFSStateDirNotPrivate      = "vfs: state directory must be private (0700)"
	VFSStateDirInsideWorkspace = "vfs: state directory must be outside workspace"
	VFSStoreOtherWorkspace     = "vfs: store of another workspace"
	VFSJournalSequenceCorrupt  = "vfs: journal sequence corrupt"
	VFSJournalIncomplete       = "vfs: journal incomplete"
)

// Confined shell calls and their journal outcomes.
const (
	VFSScratchLocateFailedFmt      = "session ended but cannot locate scratch: %w"
	VFSScratchCleanupFailedFmt     = "session ended but scratch cleanup failed: %w"
	VFSShellCommandIncompleteFmt   = "%w: a shell command names its call and its command text"
	VFSShellUnknownContinuationFmt = "%w: unknown shell continuation"
	VFSShellPublishedOutcomeFmt    = "status %s, published %d %s files"
	VFSShellRevisionOutcomeFmt     = "status %s from revision %d"
	VFSShellRevertedOutcomeFmt     = ", reverted %s"
	VFSShellGuidanceFmt            = "\nTakt: %s\n"
)

// Kernel sandbox policy, backends and smoke check.
const (
	VFSSandboxSpecPathMissingFmt     = "%w: missing sandbox spec path"
	VFSSandboxSpecInvalidFmt         = "vfs: invalid sandbox spec: %w"
	VFSSandboxStagedNeedsStageDirFmt = "%w: staged sandbox policy requires stage_dir"
	VFSSandboxModeUnsupportedFmt     = "%w: unsupported sandbox mode %q"
	VFSSandboxPolicyIncompleteFmt    = "%w: incomplete sandbox policy"
	VFSSmokeExitFmt                  = "smoke command exited %d"
	VFSSmokeOutsideWrite             = "write outside allowed path succeeded"
	VFSSmokeReadonlyModified         = "readonly file was modified or truncated"
	VFSSmokeScratchWriteFailedFmt    = "allowed scratch write failed: %w"
	VFSUnsupportedOSFmt              = "%w: unsupported operating system"
	VFSSecretGlobUnsupportedFmt      = "vfs: unsupported secret glob %q"
	VFSSecretRootInexpressibleFmt    = "vfs: secret name root %q cannot be expressed in a Seatbelt profile"
	VFSCwdNotDirectoryFmt            = "%w: cwd %q is not a directory"
	VFSSubreaperFmt                  = "subreaper: %w"
	VFSLandlockRestrictFmt           = "landlock restrict: %w"
	VFSLandlockABITooOldFmt          = "ABI v%d < required v%d (Linux kernel >= 6.2 required for truncate confinement)"
	VFSLandlockUnavailableFmt        = "%w: Linux Landlock LSM unavailable: %w"
)

// vfs CLI usage, flags and request validation.
const (
	VFSUsagePrefix           = "usage: takt-ai vfs exec --spec <file> | journal|history|recover --workspace <dir> [--state <private-dir>] [--restore] | "
	VFSUsageSuffix           = " --workspace <dir> [--state <private-dir>] < request.json"
	VFSStateFlagUsage        = "private state directory (default: the workspace's, outside its tree)"
	VFSSpecFlagUsage         = "sandbox policy spec file path"
	VFSSessionFlagUsage      = "journal session filter"
	VFSUnitFlagUsage         = "journal work-unit filter"
	VFSAfterFlagUsage        = "exclusive journal cursor"
	VFSLimitFlagUsageFmt     = "page size (1..%d)"
	VFSRestoreFlagUsage      = "explicitly restore the incomplete flush's pre-flush state"
	VFSExecSpecRequired      = "vfs exec: specify --spec <file>"
	VFSWorkspaceRequired     = "vfs: --workspace is required; no positional arguments"
	VFSOfflinePagingFmt      = "vfs: --after must be at least -1 and --limit between 1 and %d"
	VFSRecoverNeedsRestore   = "vfs: recovery requires explicit --restore; incompatible external changes will not be overwritten"
	VFSRestoreOnlyRecover    = "vfs: --restore applies only to recover"
	VFSStoreRequiredFmt      = "vfs: existing store required: %w"
	VFSUnknownCommandFmt     = "unknown vfs command %q; %s"
	VFSInvalidRequestFmt     = "vfs: invalid request: %w"
	VFSHeaderIncomplete      = "vfs: session_id, caller_session and caller_agent are required; run takt-ai setup sync to re-deploy the plugin"
	VFSUnsupportedCommandFmt = "vfs: unsupported command %q"
	VFSUnsupportedActionFmt  = "vfs: unsupported action %q"
)
