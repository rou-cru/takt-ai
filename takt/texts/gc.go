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

// GC control-record triggering conditions written to the event store.
const (
	GCClosureRecordFmt          = "gc cycle %s (cycle=%s mandate=%s acceptance=%s)"
	GCTriggerRecordFmt          = "gc cycle %s (trigger=%s units=%d mutations=%d)"
	GCCycleRecordFmt            = "gc cycle %s (cycle=%s mandate=%s)"
	GCRecordReasonPrefix        = " reason="
	GCRecordRestoredFmt         = " restored=%d"
	GCBarrierRecordFmt          = "gc barrier stopped (trigger=%s units=%d mutations=%d deferrals=%d) reason=%s"
	GCBarrierBlockingUnitsFmt   = " blocking_units=%v"
	GCBarrierBlockingDeltasFmt  = " blocking_deltas=%v"
	GCMandateReversionRecordFmt = "gc mandate %s reversion rate %.2f (reversions=%d registered_work=%d) exceeds threshold %g (policy %s, min_registered_work=%d)"
)

// GC cycle acceptance, membership and timeout validation errors.
const (
	GCUnknownAcceptanceResultFmt = "gc: unknown acceptance result %q (valid: %s)"
	GCInvalidMemberFmt           = "gc: invalid %s %q"
	GCMemberPhase                = "phase"
	GCMemberInvestigationOutcome = "investigation outcome"
	GCInvalidTimeoutFmt          = "gc: invalid execution timeout %q; use a positive duration"
)

// GC analyzer output parsing errors.
const (
	GCUnsupportedAnalyzerFmt           = "unsupported analyzer %q"
	GCESLintParseFailureFmt            = "eslint parse failure: %s"
	GCPylintAnalysisFailureFmt         = "pylint analysis failure: %s"
	GCDeadcodeMissingIdentity          = "deadcode: missing function identity or position"
	GCUnrecognizedVultureDiagnosticFmt = "unrecognized vulture diagnostic: %s"
)

// GC analysis run errors.
const (
	GCNoPreparedAnalyzerFmt     = "gc: no prepared %s analyzer for %s"
	GCGoDeadCodeAnalyzerCount   = "gc: Go dead-code requires exactly one production deadcode analyzer"
	GCAnalysisFailedFmt         = "gc: %s analysis failed (exit %d): %s"
	GCInvalidAnalyzerOutputFmt  = "gc: invalid %s output: %w"
	GCFailedWithoutFindingsFmt  = "gc: %s failed without findings: %s"
	GCInvalidFindingLocationFmt = "gc: %s output has invalid finding location"
	GCOutputEscapesWorkspaceFmt = "gc: %s output escapes workspace: %q"
	GCFindingOutsideClosureFmt  = "gc: finding outside causal closure: %s"
	GCNotCycleParticipant       = "gc: caller is not the persisted cycle participant"
	GCCycleIdentifiersRequired  = "gc: session and cycle identifiers are required"
	GCUnknownMandateFmt         = "gc: unknown mandate class %q: a cycle declares exactly one"
	GCSnapshotTooLargeFmt       = "gc: snapshot file exceeds 2 MiB: %s"
	GCASTSnapshotFmt            = "gc: AST snapshot %s: %w"
	GCASTDependencyFailedFmt    = "project AST dependency absent or failed: %s"
	GCCodegraphCommandFmt       = "codegraph %s: %w"
	GCCodegraphImpactFmt        = "codegraph impact: %w"
	GCCodegraphQueryFmt         = "codegraph query: %w"
)

// GC investigation errors.
const (
	GCUnknownFinding              = "gc: investigation names a finding the cycle did not produce"
	GCNoEvidence                  = "gc: investigation needs evidence, an instance and a time"
	GCEvidenceClassFmt            = "gc: a refuted investigation names one evidence class (%s); confirmed and proposal name none"
	GCDuplicateInvestigation      = "gc: duplicate investigation"
	GCInvalidInvestigationOutcome = "gc: invalid investigation outcome"
)

// GC project preparation errors and evidence.
const (
	GCConfigRequiredFmt         = "gc preparation: reviewed .takt/gc.json required: %w"
	GCConfigParseFmt            = "gc preparation: parse .takt/gc.json: %w"
	GCConfigIncomplete          = "gc preparation: project locks, acceptance checks and analyzers required"
	GCProjectPathRelative       = "gc: project path must be relative"
	GCMissingCommand            = "missing command"
	GCAnalyzerVersionRequired   = "gc preparation: analyzer commands and exact version required"
	GCGoDeathRequiresDeadcode   = "gc: Go death requires go tool deadcode"
	GCProductionDeadcodeCommand = "gc: production deadcode command must use exactly -json ./... (no -test or filters)"
	GCAnalyzerIncompatibleFmt   = "gc preparation: %s absent or incompatible (want %s): %s"
	GCMissingAnalyzer           = "gc: missing analyzer"
	GCAnalyzerNotLocal          = "gc: analyzers must use project-local executables or go tool; global tools and package downloads are forbidden"
	GCNotPreparedFmt            = "gc: project not prepared: %w"
	GCPreparationChangedFmt     = "gc: prepared dependency/configuration changed: %s; ordinary preparation required"
	GCEmptyPreparation          = "gc: empty preparation evidence"
)

// GC trigger policy validation errors.
const (
	GCTriggerPolicyYAMLFmt   = "gc trigger policy YAML: %w"
	GCTriggerCadenceInvalid  = "gc trigger policy: cadence parameters must be positive"
	GCTriggerDemotionInvalid = "gc trigger policy: demotion needs a reversion rate in (0, 1) and a positive minimum registered work"
)

// GC CLI usage, flag help and invocation errors.
const (
	GCUsage                   = "usage: takt-ai gc plan|findings|refute|acceptance --workspace <dir> --state <private-dir> --session <id> --cycle <id> --mandate dead-code|complexity|duplication|documentation|analyzer-integrity; refute also takes --finding <id> --class <evidence-class> --evidence <text> --instance <id>; acceptance takes --cycle <id> --result pass|regress"
	GCStateHelp               = "existing private VFS state directory"
	GCSessionHelp             = "session whose delta the cycle covers"
	GCCycleHelp               = "identifier of the cycle being declared"
	GCMandateHelp             = "the single mandate class of the cycle"
	GCRootHelp                = "install root where setup placed codegraph (default: home)"
	GCFindingHelp             = "refute: ID of the finding the investigation refuted"
	GCClassHelp               = "refute: what the analysis could not see"
	GCEvidenceHelp            = "refute: where the missed use was found"
	GCInstanceHelp            = "refute: the refuting specialist instance"
	GCResultHelp              = "acceptance: how the checks stood, pass or regress"
	GCRequiredFlags           = "gc: --workspace and --state are required; no positional arguments"
	GCStoreRequiredFmt        = "gc: existing store required: %w"
	GCManagedFindings         = "gc: managed cycles record findings and investigations through the coordinator"
	GCManagedAcceptance       = "gc: managed cycles require independent coordinator acceptance evidence"
	GCPreparationOtherSession = "gc: preparation belongs to another session"
	GCAcceptanceCycleRequired = "gc acceptance: --cycle is required"
)

// GC coordinate CLI flag help, request errors and telemetry warnings.
const (
	GCCoordinateStateHelp     = "private state"
	GCCoordinateRequiredFlags = "gc coordinate: --workspace --state --request required"
	GCCoordinateNotCycleFmt   = "gc coordinate: %q is not a GC cycle action"
	GCTelemetryUnavailableFmt = "gc telemetry unavailable: %v; execution history and VFS remain authoritative\n"
	GCStaleLaneTermination    = "gc: stale lane termination; stop and observe the current cycle's exact sessions through host controls"
	GCActiveLanesFmt          = "gc: cycle %s still has active native lanes %v; stop these exact sessions through host controls and observe termination before abort or admission; resources remain held"
	GCNoActiveCycleOrRole     = "gc: no active cycle or valid child role"
	GCLaneOwnerRequired       = "gc: owner is required: a lane names the harness instance that attaches it"
	GCChildNotAttachedFmt     = "gc: child %s is not attached to current cycle"
)

// GC cycle close reasons recorded when a cycle aborts.
const (
	GCAbortedReasonPrefix   = "aborted: "
	GCVerifierRejectedDelta = "independent verifier rejected delta"
	GCPreparationChanged    = "preparation changed"
	GCAcceptanceRegression  = "acceptance regression or missing evidence"
	GCInterruptedPreserved  = "interrupted: current files preserved with explicit approval"
)
