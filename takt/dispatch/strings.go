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

package dispatch

import "github.com/rou-cru/takt-ai/takt/history"

// Prompt registry IDs of the refusals the dispatch protocol returns to the orchestrator.
const (
	refusalActivityAlreadyFinished             = "refusal.dispatch.activity_already_finished"
	refusalActivityAlreadyRecorded             = "refusal.dispatch.activity_already_recorded"
	refusalActivityFinishIdentityRequired      = "refusal.dispatch.activity_finish_identity_required"
	refusalActivityNotActive                   = "refusal.dispatch.activity_not_active"
	refusalActivityOrchestratorNotActive       = "refusal.dispatch.activity_orchestrator_not_active"
	refusalActivityStartIdentityRequired       = "refusal.dispatch.activity_start_identity_required"
	refusalActivityUnmonitoredIdentityRequired = "refusal.dispatch.activity_unmonitored_identity_required"
	refusalConcurrencyCeiling                  = "refusal.dispatch.concurrency_ceiling"
	refusalContestAllowanceExhausted           = "refusal.dispatch.contest_allowance_exhausted"
	refusalContestNoFailure                    = "refusal.dispatch.contest_no_failure"
	refusalDeliveryEmpty                       = "refusal.dispatch.delivery_empty"
	refusalDeliveryRetry                       = "refusal.dispatch.delivery_retry"
	refusalExceptionMissingObjective           = "refusal.dispatch.exception_missing_objective"
	refusalExceptionWrongBound                 = "refusal.dispatch.exception_wrong_bound"
	refusalHandoffInvalidArtifact              = "refusal.dispatch.handoff_invalid_artifact"
	refusalHandoffInvalidResult                = "refusal.dispatch.handoff_invalid_result"
	refusalInterlocutorAbortNoneActive         = "refusal.dispatch.interlocutor_abort_none_active"
	refusalInterlocutorAbortOrigin             = "refusal.dispatch.interlocutor_abort_origin"
	refusalInterlocutorAbortWrongHolder        = "refusal.dispatch.interlocutor_abort_wrong_holder"
	refusalInterlocutorAlreadyHeld             = "refusal.dispatch.interlocutor_already_held"
	refusalInterlocutorNotHolder               = "refusal.dispatch.interlocutor_not_holder"
	refusalInterlocutorWrongRole               = "refusal.dispatch.interlocutor_wrong_role"
	refusalPlanAdmittedUnitChanged             = "refusal.dispatch.plan_admitted_unit_changed"
	refusalPlanBaseVersionRequired             = "refusal.dispatch.plan_base_version_required"
	refusalPlanNotCommitted                    = "refusal.dispatch.plan_not_committed"
	refusalQaRoundAlreadyDeclared              = "refusal.dispatch.qa_round_already_declared"
	refusalQaRoundMultiple                     = "refusal.dispatch.qa_round_multiple"
	refusalQaRoundUnitAbsent                   = "refusal.dispatch.qa_round_unit_absent"
	refusalQaRoundUnitStarted                  = "refusal.dispatch.qa_round_unit_started"
	refusalQaRoundsExhausted                   = "refusal.dispatch.qa_rounds_exhausted"
	refusalRecoveryAbandoned                   = "refusal.dispatch.recovery_abandoned"
	refusalRecoveryActionsExhausted            = "refusal.dispatch.recovery_actions_exhausted"
	refusalRecoveryAttemptsExhausted           = "refusal.dispatch.recovery_attempts_exhausted"
	refusalRecoveryBudgetCeiling               = "refusal.dispatch.recovery_budget_ceiling"
	refusalRecoveryCloseAbandoned              = "refusal.dispatch.recovery_close_abandoned"
	refusalRecoveryEscalationRequired          = "refusal.dispatch.recovery_escalation_required"
	refusalRecoveryIncomplete                  = "refusal.dispatch.recovery_incomplete"
	refusalRecoveryMissingEvidence             = "refusal.dispatch.recovery_missing_evidence"
	refusalRecoveryNotOpen                     = "refusal.dispatch.recovery_not_open"
	refusalRecoveryOverlapAbandoned            = "refusal.dispatch.recovery_overlap_abandoned"
	refusalRecoveryOverlapOpen                 = "refusal.dispatch.recovery_overlap_open"
	refusalRecoveryScopeExit                   = "refusal.dispatch.recovery_scope_exit"
	refusalRecoveryUnreconciled                = "refusal.dispatch.recovery_unreconciled"
	refusalRestoreAlreadyRestored              = "refusal.dispatch.restore_already_restored"
	refusalRestoreInFlight                     = "refusal.dispatch.restore_in_flight"
	refusalRestoreNotAbandoned                 = "refusal.dispatch.restore_not_abandoned"
	refusalRestoreReleaseFailed                = "refusal.dispatch.restore_release_failed"
	refusalRestoreRollbackFailed               = "refusal.dispatch.restore_rollback_failed"
	refusalRestoreStillOpen                    = "refusal.dispatch.restore_still_open"
	refusalSeatMissingReasonOrModel            = "refusal.dispatch.seat_missing_reason_or_model"
	refusalSeatOrchestrator                    = "refusal.dispatch.seat_orchestrator"
	refusalSeatSubstituteBeforeReassignment    = "refusal.dispatch.seat_substitute_before_reassignment"
	refusalSeatUnchangedModel                  = "refusal.dispatch.seat_unchanged_model"
	refusalSeatUnprovenModel                   = "refusal.dispatch.seat_unproven_model"
	refusalUncertainLaunch                     = "refusal.dispatch.uncertain_launch"
	refusalUnitInFlight                        = "refusal.dispatch.unit_in_flight"
	refusalUnitWithdrawn                       = "refusal.dispatch.unit_withdrawn"
	refusalUnknownCrewMember                   = "refusal.dispatch.unknown_crew_member"
	refusalUnplannedBound                      = "refusal.dispatch.unplanned_bound"
)

// Origins an interlocutor abort or a plan revision may declare: the user's
// order, which carries user authority, or the harness's own (IR-24, PR-DAG-MUT-5).
const (
	OriginUser    = string(history.AuthorityUser)
	OriginHarness = string(history.AuthorHarness)
)

// Recovery restoration identities and evidence: each rollback's call names its
// objective under restoreCallPrefix, and the restoration's evidence lists every
// rolled-back key at its revision.
const (
	restoreCallPrefix         = "recovery-restore/"
	restoredEvidencePrefix    = "restored/"
	restoredEvidenceSeparator = ","
	restoredRevisionFmt       = "%s@%d"
	cycleArrow                = " -> "
)
