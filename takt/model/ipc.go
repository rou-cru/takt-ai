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

package model

import "maps"

// The takt-ai commands the OpenCode plugins run.
const (
	IPCCommandVFS       = "vfs"
	IPCCommandDispatch  = "dispatch"
	IPCCommandDag       = "dag"
	IPCCommandObs       = "obs"
	IPCCommandCodegraph = "codegraph"
)

// Subcommands of `takt-ai vfs`: the offline readers, the confined shell re-exec
// and the request-driven commands.
const (
	IPCVFSJournal         = "journal"
	IPCVFSHistory         = "history"
	IPCVFSRecover         = "recover"
	IPCVFSExec            = "exec"
	IPCVFSClaims          = "claims"
	IPCVFSAssign          = "assign"
	IPCVFSRelease         = "release"
	IPCVFSBind            = "bind"
	IPCVFSAdoptGates      = "adopt-gates"
	IPCVFSOp              = "op"
	IPCVFSVerify          = "verify"
	IPCVFSConsolidate     = "consolidate"
	IPCVFSDiscard         = "discard"
	IPCVFSShellPrepare    = "shell-prepare"
	IPCVFSShellComplete   = "shell-complete"
	IPCVFSShellContinue   = "shell-continue"
	IPCVFSShellRelease    = "shell-release"
	IPCVFSPathGuard       = "path-guard"
	IPCVFSInspectionStart = "native-inspection-start"
	IPCVFSInspectionEnd   = "native-inspection-end"
	IPCVFSInspections     = "native-inspections"
)

// Subcommands of `takt-ai dag`, `takt-ai obs` and `takt-ai codegraph`.
const (
	IPCDagStatus            = "status"
	IPCObsIngest            = "ingest"
	IPCCodegraphEnsureIndex = "ensure-index"
)

// Flags of the plugin-run commands besides FlagWorkspace, named without
// IPCFlagPrefix as the flag package declares them, and the one dag format.
const (
	IPCFlagPrefix  = "--"
	IPCFlagState   = "state"
	IPCFlagSession = "session"
	IPCFlagRequest = "request"
	IPCFlagSpec    = "spec"
	IPCFlagUnit    = "unit"
	IPCFlagAfter   = "after"
	IPCFlagLimit   = "limit"
	IPCFlagFormat  = "format"
	IPCFormatJSON  = "json"
)

// Dispatch actions: those `takt-ai dispatch` runs and the history queries it
// answers. Untyped, so a handler that passes its action on as a plain string
// names the same constant.
const (
	IPCActionTick                = "tick"
	IPCActionFinish              = "finish"
	IPCActionPrepare             = "prepare"
	IPCActionInputs              = "inputs"
	IPCActionLease               = "lease"
	IPCActionAttachChild         = "attach_child"
	IPCActionDeliver             = "deliver"
	IPCActionLaunch              = "launch"
	IPCActionUncertain           = "uncertain"
	IPCActionUnmonitored         = "unmonitored"
	IPCActionReconcile           = "reconcile"
	IPCActionSuspend             = "suspend"
	IPCActionCancel              = "cancel"
	IPCActionInterrupt           = "interrupt"
	IPCActionStop                = "stop"
	IPCActionEscalate            = "escalate"
	IPCActionAbandon             = "abandon"
	IPCActionCommit              = "commit"
	IPCActionSwitch              = "switch"
	IPCActionValidateResults     = "validate_results"
	IPCActionHandoff             = "handoff"
	IPCActionAbortSwitch         = "abort_switch"
	IPCActionSessionDeleted      = "session_deleted"
	IPCActionContest             = "contest"
	IPCActionRecovery            = "recovery"
	IPCActionRecovered           = "recovered"
	IPCActionRestore             = "restore"
	IPCActionException           = "exception"
	IPCActionActivityStart       = "activity_start"
	IPCActionActivityFinish      = "activity_finish"
	IPCActionActivityUnmonitored = "activity_unmonitored"
	IPCActionResolve             = "resolve"
	IPCActionExecution           = "execution"
	IPCActionExecutions          = "executions"
	IPCActionPlanStatus          = "plan_status"
	IPCActionInterlocutor        = "interlocutor"
	IPCActionValidateHandoff     = "validate_handoff"
	IPCActionValidateSwitch      = "validate_switch"
	IPCActionValidateException   = "validate_exception"
)

// Native child outcomes a dispatch control request reports: the launch never
// started, the child went idle, or it is gone.
const (
	IPCOutcomeNonstart = "nonstart"
	IPCOutcomeIdle     = "idle"
	IPCOutcomeAbsent   = "absent"
)

// IR-23 handoff results: the one that delivers the holder's work, the
// early-closing ones, and the result an abort synthesizes (IR-24).
const (
	IPCHandoffStandard     = "Standard"
	IPCHandoffEarlyHandoff = "EarlyHandoff"
	IPCHandoffTechFault    = "TechFault"
	IPCHandoffOutraged     = "Outraged"
	IPCHandoffAborted      = "Aborted"
)

// Actions of a `takt-ai vfs op` request.
const (
	IPCOpRead   = "read"
	IPCOpCreate = "create"
	IPCOpDelete = "delete"
)

// Phases a prepared shell call continues through in `takt-ai vfs shell-continue`.
const (
	IPCShellPhaseStart    = "start"
	IPCShellPhaseEvaluate = "evaluate"
)

// ipcVocabulary keys each IPC word by the name the plugins read it under;
// flags carry IPCFlagPrefix, as a command line spells them.
var ipcVocabulary = map[string]string{
	"cmd_vfs":       IPCCommandVFS,
	"cmd_dispatch":  IPCCommandDispatch,
	"cmd_dag":       IPCCommandDag,
	"cmd_obs":       IPCCommandObs,
	"cmd_codegraph": IPCCommandCodegraph,

	"vfs_cmd_journal":                 IPCVFSJournal,
	"vfs_cmd_history":                 IPCVFSHistory,
	"vfs_cmd_recover":                 IPCVFSRecover,
	"vfs_cmd_exec":                    IPCVFSExec,
	"vfs_cmd_claims":                  IPCVFSClaims,
	"vfs_cmd_assign":                  IPCVFSAssign,
	"vfs_cmd_release":                 IPCVFSRelease,
	"vfs_cmd_bind":                    IPCVFSBind,
	"vfs_cmd_adopt_gates":             IPCVFSAdoptGates,
	"vfs_cmd_op":                      IPCVFSOp,
	"vfs_cmd_verify":                  IPCVFSVerify,
	"vfs_cmd_consolidate":             IPCVFSConsolidate,
	"vfs_cmd_discard":                 IPCVFSDiscard,
	"vfs_cmd_shell_prepare":           IPCVFSShellPrepare,
	"vfs_cmd_shell_complete":          IPCVFSShellComplete,
	"vfs_cmd_shell_continue":          IPCVFSShellContinue,
	"vfs_cmd_shell_release":           IPCVFSShellRelease,
	"vfs_cmd_path_guard":              IPCVFSPathGuard,
	"vfs_cmd_native_inspection_start": IPCVFSInspectionStart,
	"vfs_cmd_native_inspection_end":   IPCVFSInspectionEnd,
	"vfs_cmd_native_inspections":      IPCVFSInspections,

	"dag_cmd_status":             IPCDagStatus,
	"obs_cmd_ingest":             IPCObsIngest,
	"codegraph_cmd_ensure_index": IPCCodegraphEnsureIndex,

	"flag_workspace": IPCFlagPrefix + FlagWorkspace,
	"flag_state":     IPCFlagPrefix + IPCFlagState,
	"flag_session":   IPCFlagPrefix + IPCFlagSession,
	"flag_request":   IPCFlagPrefix + IPCFlagRequest,
	"flag_spec":      IPCFlagPrefix + IPCFlagSpec,
	"flag_unit":      IPCFlagPrefix + IPCFlagUnit,
	"flag_after":     IPCFlagPrefix + IPCFlagAfter,
	"flag_limit":     IPCFlagPrefix + IPCFlagLimit,
	"flag_format":    IPCFlagPrefix + IPCFlagFormat,
	"format_json":    IPCFormatJSON,

	"action_tick":                 IPCActionTick,
	"action_finish":               IPCActionFinish,
	"action_prepare":              IPCActionPrepare,
	"action_inputs":               IPCActionInputs,
	"action_lease":                IPCActionLease,
	"action_attach_child":         IPCActionAttachChild,
	"action_deliver":              IPCActionDeliver,
	"action_launch":               IPCActionLaunch,
	"action_uncertain":            IPCActionUncertain,
	"action_unmonitored":          IPCActionUnmonitored,
	"action_reconcile":            IPCActionReconcile,
	"action_suspend":              IPCActionSuspend,
	"action_cancel":               IPCActionCancel,
	"action_interrupt":            IPCActionInterrupt,
	"action_stop":                 IPCActionStop,
	"action_escalate":             IPCActionEscalate,
	"action_abandon":              IPCActionAbandon,
	"action_commit":               IPCActionCommit,
	"action_switch":               IPCActionSwitch,
	"action_validate_results":     IPCActionValidateResults,
	"action_handoff":              IPCActionHandoff,
	"action_abort_switch":         IPCActionAbortSwitch,
	"action_session_deleted":      IPCActionSessionDeleted,
	"action_contest":              IPCActionContest,
	"action_recovery":             IPCActionRecovery,
	"action_recovered":            IPCActionRecovered,
	"action_restore":              IPCActionRestore,
	"action_exception":            IPCActionException,
	"action_activity_start":       IPCActionActivityStart,
	"action_activity_finish":      IPCActionActivityFinish,
	"action_activity_unmonitored": IPCActionActivityUnmonitored,
	"action_resolve":              IPCActionResolve,
	"action_execution":            IPCActionExecution,
	"action_executions":           IPCActionExecutions,
	"action_plan_status":          IPCActionPlanStatus,
	"action_interlocutor":         IPCActionInterlocutor,
	"action_validate_handoff":     IPCActionValidateHandoff,
	"action_validate_switch":      IPCActionValidateSwitch,
	"action_validate_exception":   IPCActionValidateException,

	"outcome_nonstart": IPCOutcomeNonstart,
	"outcome_idle":     IPCOutcomeIdle,
	"outcome_absent":   IPCOutcomeAbsent,

	"handoff_standard":      IPCHandoffStandard,
	"handoff_early_handoff": IPCHandoffEarlyHandoff,
	"handoff_tech_fault":    IPCHandoffTechFault,
	"handoff_outraged":      IPCHandoffOutraged,
	"handoff_aborted":       IPCHandoffAborted,

	"op_read":   IPCOpRead,
	"op_create": IPCOpCreate,
	"op_delete": IPCOpDelete,

	"phase_start":    IPCShellPhaseStart,
	"phase_evaluate": IPCShellPhaseEvaluate,
}

// IPCVocabulary returns the takt-ai IPC vocabulary injected into the plugins
// at deploy time: commands, subcommands, flags, request actions and the
// outcomes and results a request carries.
func IPCVocabulary() map[string]string {
	return maps.Clone(ipcVocabulary)
}
