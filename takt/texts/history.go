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

// Execution history store replay errors and the build check of every kind's fold.
const (
	HistorySequenceCorrupt = "history: sequence corrupt"
	HistoryEntryFmt        = "history: entry %d: %w"
	HistoryLaneRecordedFmt = "history: lane %s is already recorded; resume its session"
	HistoryKindNoFoldFmt   = "history: kind %q has no projection fold"
)

// Entry identity, provenance and outcome validation errors.
const (
	HistoryUnknownOutcomeFmt         = "history: unknown outcome %q"
	HistoryUnknownKindFmt            = "history: unknown entry kind %q"
	HistoryWrongAuthorFmt            = "history: %q is authored by the %s, not by %q"
	HistorySessionRequired           = "history: session identity required"
	HistoryCauseRequired             = "history: causal status required"
	HistoryActivityScope             = "history: activity records require activity_id and must not carry work_unit_id or attempt_id"
	HistorySessionScope              = "history: session records name their session alone: no work_unit_id, attempt_id or activity_id"
	HistoryWorkScope                 = "history: work entries require work-unit and attempt identity, not activity_id"
	HistoryCauseRefMismatch          = "history: a referenced cause names its entry, and only a referenced cause does"
	HistoryCauseRefNotEarlierFmt     = "history: cause_ref %d does not name an earlier entry"
	HistoryUnknownAuthorityFmt       = "history: unknown authority %q"
	HistoryRationaleMisplaced        = "history: a rationale belongs only to a dispatch or a revision"
	HistoryRationaleTooLongFmt       = "history: a rationale is short: at most %d characters"
	HistoryOutcomeMisplaced          = "history: only terminal and activity-finished entries carry an outcome"
	HistoryActivityOutcomeInvalidFmt = "history: activity finish has invalid outcome %q"
	HistoryAttemptInvalidFmt         = "history: attempt %q is not a positive decimal number"
)

// Kind-specific field validation errors.
const (
	HistoryHolderRequired            = "history: an interlocutor record names its holder session"
	HistoryInvalidRevisionReason     = "history: an invalid revision records its reason"
	HistoryRecoveryObjective         = "history: recovery requires an objective identity"
	HistoryAbandonBoundRequired      = "history: an abandoning closure names the recovery budget it spent"
	HistoryExceptionInvalidFmt       = "history: a user exception names a known bound (%s) and a finite allowance above zero"
	HistoryHolderMisplaced           = "history: holder_session belongs only to an interlocutor record"
	HistoryQARoundMisplaced          = "history: qa_round belongs only to a round declaration"
	HistoryResultFieldsMisplaced     = "history: status and revision belong only to a result"
	HistoryResultStatusUnknown       = "history: a result names a known status: verified, failed, blocked, impossible or unverified"
	HistoryResultEvidenceRequired    = "history: an evaluated result names its revision and evidence reference"
	HistoryQARoundIncomplete         = "history: a QA round names its plan version, acceptance objective and authoring units"
	HistoryQARoundUnitsInvalid       = "history: QA round units must be distinct and nonempty"
	HistoryRevisionVersions          = "history: a revision names its expected base version and its resulting version"
	HistoryUnknownClassificationFmt  = "history: unknown revision classification %q"
	HistorySeatRestorationIncomplete = "history: a seat restoration names the instance, the model it runs and the reason"
)

// Execution fact validation and child attachment errors.
const (
	HistoryExecutionRootRequired  = "history: execution root required"
	HistoryLeaseIncomplete        = "history: a lease names its harness instance and renewal time"
	HistoryDispatchFactIncomplete = "history: exact dispatch and attempt required"
	HistoryDispatchChildHeld      = "dispatch: another child already holds this dispatch"
)

// Maintenance lane attachment errors.
const (
	HistoryLaneChildElsewhere   = "gc: child already belongs to another dispatch; use the current lane session"
	HistoryLaneAlreadyAttached  = "gc: child already attached; resume the existing session"
	HistoryLaneSessionsDistinct = "gc: independent child sessions required"
)

// Unit name contract refusals (PR-DAG-REP-8).
const (
	HistoryUnitNameBreakFmt = "unit name %q has a control character or line break; a unit name is one line of at most %d cells: rename it as a short label of the work"
	HistoryUnitNameWideFmt  = "unit name %q is %d cells wide; a unit name is one line of at most %d cells: rename it as a short label of the work"
)

// DAG snapshot command usage, flags and errors of `takt-ai dag status`.
const (
	DagUsage                = "usage: takt-ai dag status --workspace <dir> [--state <private-dir>] [--session <root-session>] --format json"
	DagFlagWorkspaceUsage   = "workspace governed by the execution history"
	DagFlagSessionUsage     = "root session whose plan to project, with the sessions it continued (default: every session in the history)"
	DagFlagFormatUsage      = "output format; only json is supported"
	DagWorkspaceRequired    = "dag: --workspace is required; no positional arguments"
	DagUnsupportedFormatFmt = "dag: unsupported --format %q (only json)"
	DagWorkspaceNotDirFmt   = "dag: workspace %q is not an existing directory"
	DagHistoryRequiredFmt   = "dag: existing execution history required: %w"
)
