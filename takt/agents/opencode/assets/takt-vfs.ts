// Takt VFS — managed by takt-ai; edits are overwritten on sync.
// The harness, not the model, supplies author, session and directory. Every
// write goes through the durable VFS core: staging first, consolidation only
// after an independent verifier's verdict. One private store per workspace.
import { randomUUID } from "node:crypto"
import { mkdtemp, realpath, rm, writeFile } from "node:fs/promises"
import { homedir, tmpdir } from "node:os"
import type { OpenCodeEvent } from "@opencode/client"
import { join, resolve } from "node:path"
import { Plugin } from "@opencode/plugin"
import type { PermissionEvaluation } from "@opencode/plugin/promise/permission"
import type { SessionContext } from "@opencode/plugin/promise/session"
import { Error as ToolError } from "@opencode/plugin/promise/tool"
import { Option, Schema } from "effect"
import {
  ANSWER_ERROR, drainProcess, ERROR_TAG, EVENT, FORMAT, HOOK, IPC_TIMEOUT_MS, isNumber, isRecord, isString, LOG, NATIVE_INPUT, observeEvent, PART, PERMISSION,
  PLATFORM, PROCESS_ERROR, PROCESS_LABEL, recordRefusal, renderTemplate, requireStringRecord, requireStrings, ROLE, RUNTIME, SESSION_ERROR, SHAPE_ERROR, STATUS,
  TEMPLATE, TOOL_ERROR, TYPE,
} from "./takt-lib/shared.ts"

// IDs of the prompts and UI texts this plugin renders, by prefix. tool holds the fixed parts of
// tool.<name>.description and tool.<name>.param.<param>; param, the parameter names that end the latter.
const TEXT_ID = {
  refusal: {
    already_prepared: "refusal.vfs.already_prepared", consolidate_base_changed: "refusal.vfs.consolidate_base_changed",
    deliver_result_no_delegation: "refusal.vfs.deliver_result_no_delegation", inputs_missing_unit: "refusal.vfs.inputs_missing_unit",
    ipc_timeout: "refusal.vfs.ipc_timeout", ipc_timeout_specialist: "refusal.vfs.ipc_timeout_specialist",
    missing_specialist: "refusal.vfs.missing_specialist", missing_unit: "refusal.vfs.missing_unit",
    native_read_no_call_id: "refusal.vfs.native_read_no_call_id", no_running_delegation: "refusal.vfs.no_running_delegation",
    permission_denied: "refusal.vfs.permission_denied", prepare_no_disposition: "refusal.vfs.prepare_no_disposition",
    repair_diagnostic: "refusal.vfs.repair_diagnostic", repair_non_interlocutor: "refusal.vfs.repair_non_interlocutor",
    repair_retry_interlocutor: "refusal.vfs.repair_retry_interlocutor", repair_retry_orchestrator: "refusal.vfs.repair_retry_orchestrator",
    root_orchestrator_only: "refusal.vfs.root_orchestrator_only", shell_eval_error: "refusal.vfs.shell_eval_error",
    shell_not_admitted_command: "refusal.vfs.shell_not_admitted_command", shell_not_admitted_permission: "refusal.vfs.shell_not_admitted_permission",
    shell_plan_unavailable: "refusal.vfs.shell_plan_unavailable", unsettled_delegations: "refusal.vfs.unsettled_delegations",
    unsettled_foreign_delegations: "refusal.vfs.unsettled_foreign_delegations", unsettled_foreign_item: "refusal.vfs.unsettled_foreign_item",
    unsettled_item: "refusal.vfs.unsettled_item", vfs_bind_verifier: "refusal.vfs.vfs_bind_verifier",
  },
  context: {
    author_bind_failed: "context.author_bind_failed", author_conduct_delete: "context.author_conduct_delete",
    author_conduct_read: "context.author_conduct_read", author_conduct_write: "context.author_conduct_write", author_notice: "context.author_notice",
    author_reads: "context.author_reads", author_reads_all: "context.author_reads_all", author_reads_free: "context.author_reads_free",
    deliver_result_reminder: "context.deliver_result_reminder", execution_mode_autonomous: "context.execution_mode_autonomous",
    gate_line: "context.gate_line", gate_notice: "context.gate_notice",
    gate_read_clause: "context.gate_read_clause", gate_refusal_suffix: "context.gate_refusal_suffix",
    gate_verify_clause: "context.gate_verify_clause", invariants_consumed: "context.invariants_consumed", invariants_none: "context.invariants_none",
    invariants_undelivered: "context.invariants_undelivered", prior_claims: "context.prior_claims",
  },
  directive: {
    declared_inputs_absent: "directive.declared_inputs_absent", declared_inputs_from: "directive.declared_inputs_from",
    declared_inputs_none: "directive.declared_inputs_none", declared_inputs_some: "directive.declared_inputs_some",
    deliver_result_lent_interface: "directive.deliver_result_lent_interface", deliver_result_ok: "directive.deliver_result_ok",
    dispatch_abandon_already_returned: "directive.dispatch_abandon_already_returned",
    dispatch_abandon_no_session: "directive.dispatch_abandon_no_session", dispatch_abandon_ok: "directive.dispatch_abandon_ok",
    dispatch_abandon_pending: "directive.dispatch_abandon_pending", dispatch_abandon_reason_no_child: "directive.dispatch_abandon_reason_no_child",
    dispatch_abandon_reason_running: "directive.dispatch_abandon_reason_running", shell_reverted: "directive.shell_reverted",
    vfs_bind_invariants_none: "directive.vfs_bind_invariants_none", vfs_bind_ok: "directive.vfs_bind_ok",
    vfs_consolidate_ok: "directive.vfs_consolidate_ok", vfs_delete_ok: "directive.vfs_delete_ok", vfs_discard_ok: "directive.vfs_discard_ok",
    vfs_read_outdated: "directive.vfs_read_outdated", vfs_verify_passed: "directive.vfs_verify_passed",
    vfs_verify_rejected: "directive.vfs_verify_rejected", vfs_write_ok: "directive.vfs_write_ok",
  },
  interlocutor: {
    abort_evidence_prompt_failed: "interlocutor.abort_evidence_prompt_failed", switch_opening: "interlocutor.switch_opening",
    switch_requirements_none: "interlocutor.switch_requirements_none", switch_requirements_some: "interlocutor.switch_requirements_some",
  },
  tool: { prefix: "tool.", description: ".description", param: ".param." },
  param: {
    actions: "actions", activity_id: "activity_id", additional_context: "additional_context", after: "after", agent: "agent", allowance: "allowance",
    attempt: "attempt", attempts: "attempts", author_key: "author_key", author_keys: "author_keys", base_version: "base_version", blocker: "blocker",
    bound: "bound", checkpoint: "checkpoint", client: "client", content: "content", demonstrated: "demonstrated",
    event: "event", evidence: "evidence", extra_artifacts: "extra_artifacts", finding: "finding", key: "key", limit: "limit", objective: "objective",
    origin: "origin", outcome: "outcome", pass: "pass", path: "path", plan: "plan", plan_contract: "plan_contract",
    plan_prerequisites: "plan_prerequisites", plan_unit: "plan_unit", qa_round_objective: "qa_round_objective", qa_round_units: "qa_round_units",
    rationale: "rationale", reads: "reads", requirements: "requirements", result: "result", result_ids: "result_ids", scope: "scope",
    seat_reason: "seat_reason", seat_substitute: "seat_substitute", session: "session", source: "source", target_agent: "target_agent", unit: "unit",
    units: "units", version: "version", withdraw: "withdraw", work_unit_id: "work_unit_id",
  },
  vfs: { codegraph_home_dir_warning: "vfs.codegraph.home_dir_warning", switch_session_title: "vfs.switch.session_title" },
} as const
// The supervised shell: its wrapper's directory prefix, file name, interpreter line and exec,
// the command that replaces a refused one, and the quote shellQuote wraps a word in.
const SHELL_WRAPPER = {
  dirPrefix: "takt-shell-", file: "sh", shebang: "#!/bin/sh", exec: "exec ", echo: "echo ", exitAfterStderr: " >&2; exit ", quote: "'",
} as const
// Reason codes this plugin observes on its own; refusedSuffix follows the VFS command whose refusal carries no code.
const REASON = {
  dispatch_refused: "dispatch_refused", dispatch_completed: "dispatch_completed", missing_unit: "missing_unit", missing_specialist: "missing_specialist",
  admission_denied: "admission_denied", permission_denied: "permission_denied", path_guard_unavailable: "path_guard_unavailable", refusedSuffix: "_refused",
} as const
// Confirmations asked of the user, after CONFIRMATION_PREFIX; vfsRepair precedes the repair's kind.
const CONFIRM = {
  seat_restore: "seat_restore", interlocutor_switch: "interlocutor_switch", interlocutor_handoff: "interlocutor_handoff",
  vfs_consolidate_failing: "vfs_consolidate_failing", vfsRepair: "vfs_repair_",
} as const
// Claim states a delegated context is granted under, by OwnershipClaim's field names.
const CLAIM_STATE = { pending: "pending", active: "active" } as const
// States of a native subagent launch; error and completed are the host's own tool statuses.
const LAUNCH = { gone: "gone", open: "open", error: STATUS.error, completed: STATUS.completed } as const
// Values only this plugin writes: the caller a native inspection reconciliation runs as, and the phase of an after hook's tool activity.
const PLUGIN_VALUE = { reconcileCaller: "reconcile", afterPhase: "after" } as const
// Decode options that refuse any property beside the schema's own.
const EXACT_DECODE = { onExcessProperty: "error" } as const

// Short IPC has a transport deadline, never a deadline on a human decision.
// Both pipes are drained together and only the process this call created is terminated.
export function ipcOutput(proc: ReturnType<typeof Bun.spawn>, label: string, timeout = IPC_TIMEOUT_MS, timeoutPromptID: string = TEXT_ID.refusal.ipc_timeout): Promise<[string, string, number]> {
 return drainProcess(proc, PROCESS_LABEL.ipc, timeout ? { ms: timeout, message: () => renderPrompt(timeoutPromptID, { label, seconds: String(timeout / 1000) }) } : undefined)
}

const TAKT_AI = "__TAKT_AI_BINARY__"
const ORCHESTRATOR_ID = "__TAKT_ORCHESTRATOR_ID__"
// Prompt templates owned by this plugin, rendered from takt/prompts/assets/*.yaml.
const PROMPTS: Record<string, string> = requireStringRecord("__TAKT_PROMPTS__", "prompts")
// Human-facing UI texts owned by this plugin, rendered from plugin_ui.yaml.
const UI_TEXTS: Record<string, string> = requireStringRecord("__TAKT_UI_TEXTS__", "UI texts")
// Structured IPC error codes emitted by `takt-ai vfs` and `takt-ai dispatch`.
// The set is closed: a code this plugin does not branch on is a compile error, never undefined.
const ERROR_CODES = Schema.decodeUnknownSync(Schema.Struct({
  failing_verdict: Schema.String, base_changed: Schema.String, recovery_required: Schema.String,
  seat_unproven_model: Schema.String, missing_claim: Schema.String, sensitive_path: Schema.String,
}))("__TAKT_VFS_ERROR_CODES__")
// takt-ai IPC words (commands, flags, request actions and answers), rendered from model.IPCVocabulary.
const IPC: Record<string, string> = requireStringRecord("__TAKT_IPC__", "IPC vocabulary")
// Tool names this plugin registers or matches, rendered from the Go constants that define them.
const TOOL_NAMES: Record<string, string> = requireStringRecord("__TAKT_TOOL_NAMES__", "tool names")
// History wire names this plugin compares, rendered from history.WireNames.
const HISTORY: Record<string, string> = requireStringRecord("__TAKT_HISTORY__", "history names")
// Observability planes, event classes, stream states and the harness authority, rendered from obs.WireNames.
const OBS: Record<string, string> = requireStringRecord("__TAKT_OBS__", "observability names")
// Execution mode environment variable and value, rendered from model.
const EXECUTION_MODE: Record<string, string> = requireStringRecord("__TAKT_EXECUTION_MODE__", "execution mode")
const isAutonomousApprovals = () => process.env[EXECUTION_MODE.env_approvals] === EXECUTION_MODE.approvals_autonomous
function renderPrompt(id: string, vars?: Record<string, string>): string {
  return renderTemplate(PROMPTS, TEMPLATE.prompt, id, vars)
}
function renderUIText(id: string, vars?: Record<string, string>): string {
  return renderTemplate(UI_TEXTS, TEMPLATE.uiText, id, vars)
}
const toolDesc = (name: string, vars?: Record<string, string>) => renderPrompt(`${TEXT_ID.tool.prefix}${name}${TEXT_ID.tool.description}`, vars)
const paramDesc = (name: string, param: string, vars?: Record<string, string>) => renderPrompt(`${TEXT_ID.tool.prefix}${name}${TEXT_ID.tool.param}${param}`, vars)
// HOST_EVENT_STREAM names the sensor stream whose loss leaves executions unmonitored.
const HOST_EVENT_STREAM = "host_events"
// STREAM_INACTIVITY_MS is the silence of the open host event stream after which
// one "inactive" observation is made. It is an observation, never an enforcement
// window or budget: silence proves neither closure nor failure of any agent.
export const STREAM_INACTIVITY_MS = 120_000
// INSPECT_PAGE_LIMIT is the largest page takt-ai vfs journal and history serve.
const INSPECT_PAGE_LIMIT = 500
// MAX_RATIONALE is the longest rationale, in characters, the history records.
const MAX_RATIONALE = "__TAKT_MAX_RATIONALE__"

async function sameDirectory(left: string, right: string): Promise<boolean> {
  // canonical resolves symlinks, falling back to the plain path when it cannot.
  const canonical = (path: string) => realpath(path).catch(() => resolve(path))
  const [leftPath, rightPath] = await Promise.all([canonical(left), canonical(right)])
  return leftPath === rightPath
}

type ToolInput = Record<string, unknown>
function requireMemoryTools(value: unknown): { record: string; read: string } {
  if (!isRecord(value) || !isString(value.record) || !isString(value.read)) throw new Error(SHAPE_ERROR.memoryToolNames)
  return { record: value.record, read: value.read }
}
export function toolInput(value: unknown): ToolInput {
  if (!isRecord(value)) throw new Error(SHAPE_ERROR.toolInput)
  return value
}

const Strings = Schema.mutable(Schema.Array(Schema.String))
// The answer of each `takt-ai vfs` command, by the family that shares its shape: what a
// family guarantees is required, and only what its command answers on some calls is optional.
const AdoptedGate = Schema.Struct({ key: Schema.String, author_key: Schema.String, scope: Strings, error: Schema.optionalKey(Schema.String) })
type AdoptedGate = typeof AdoptedGate.Type
const OwnershipClaim = Schema.Struct({
  key: Schema.String, root_session_id: Schema.String, work_unit_id: Schema.String, agent_id: Schema.String, target_instance: Schema.String,
  active: Schema.Boolean, pending: Schema.Boolean, scope: Strings,
  staged: Schema.optionalKey(Schema.Boolean), author_key: Schema.optionalKey(Schema.String), reads: Schema.optionalKey(Strings),
})
type OwnershipClaim = typeof OwnershipClaim.Type
const Inspection = Schema.Struct({
  call_id: Schema.String, session_id: Schema.String, caller_session: Schema.String, caller_agent: Schema.String, tool_call_id: Schema.optionalKey(Schema.String),
})
type Inspection = typeof Inspection.Type
const Shell = Schema.Struct({
  spec_path: Schema.NonEmptyString, capture: Schema.Boolean,
  mode: Schema.optionalKey(Schema.String), cwd: Schema.optionalKey(Schema.String), scratch: Schema.optionalKey(Schema.String),
  confirm: Schema.optionalKey(Schema.String), outbox: Schema.optionalKey(Schema.Boolean),
})
const Repair = Schema.Struct({
  kind: Schema.Literal("manifest"), id: Schema.String, author: Schema.String, paths: Strings, state: Schema.String, preserve: Schema.Boolean, reason: Schema.String,
})
const Ok = Schema.Literal(true)
const Ack = Schema.Struct({ ok: Ok })
const Bind = Schema.Struct({
  ok: Ok, key: Schema.String, attempt_id: Schema.String, invariants_version: Schema.String,
  revision: Schema.optionalKey(Schema.Number), delta_hash: Schema.optionalKey(Schema.String),
})
const Operation = Schema.Struct({
  ok: Ok, content: Schema.String, revision: Schema.Number, delta_hash: Schema.String, outdated_paths: Strings,
})
const ShellCompletion = Schema.Struct({ ok: Ok, revision: Schema.Number, reverted: Strings, delta_hash: Schema.optionalKey(Schema.String) })
export const VFS_ANSWERS = {
  claims: Schema.Struct({ ok: Ok, claims: Schema.mutable(Schema.Array(OwnershipClaim)) }),
  assign: Schema.Struct({ ok: Ok, key: Schema.String }),
  release: Ack,
  bind: Bind,
  "adopt-gates": Schema.Struct({ ok: Ok, gates: Schema.mutable(Schema.Array(AdoptedGate)) }),
  op: Operation,
  verify: Ack,
  consolidate: Schema.Struct({ ok: Ok, seq: Schema.Number }),
  discard: Ack,
  "shell-prepare": Schema.Struct({ ok: Ok, shell: Shell }),
  "shell-continue": Schema.Struct({ ok: Ok, shell: Shell }),
  "shell-complete": ShellCompletion,
  "shell-release": Ack,
  "path-guard": Ack,
  "native-inspection-start": Ack,
  "native-inspection-end": Ack,
  "native-inspections": Schema.Struct({ ok: Ok, inspections: Schema.mutable(Schema.Array(Inspection)) }),
}
// VFS_COMMANDS pairs each `takt-ai vfs` command, by its IPC word, with the answer it is decoded by.
const VFS_COMMANDS = {
  claims: { word: IPC.vfs_cmd_claims, answer: VFS_ANSWERS.claims }, assign: { word: IPC.vfs_cmd_assign, answer: VFS_ANSWERS.assign },
  release: { word: IPC.vfs_cmd_release, answer: VFS_ANSWERS.release }, bind: { word: IPC.vfs_cmd_bind, answer: VFS_ANSWERS.bind },
  adoptGates: { word: IPC.vfs_cmd_adopt_gates, answer: VFS_ANSWERS["adopt-gates"] }, op: { word: IPC.vfs_cmd_op, answer: VFS_ANSWERS.op },
  verify: { word: IPC.vfs_cmd_verify, answer: VFS_ANSWERS.verify }, consolidate: { word: IPC.vfs_cmd_consolidate, answer: VFS_ANSWERS.consolidate },
  discard: { word: IPC.vfs_cmd_discard, answer: VFS_ANSWERS.discard },
  shellPrepare: { word: IPC.vfs_cmd_shell_prepare, answer: VFS_ANSWERS["shell-prepare"] },
  shellContinue: { word: IPC.vfs_cmd_shell_continue, answer: VFS_ANSWERS["shell-continue"] },
  shellComplete: { word: IPC.vfs_cmd_shell_complete, answer: VFS_ANSWERS["shell-complete"] },
  shellRelease: { word: IPC.vfs_cmd_shell_release, answer: VFS_ANSWERS["shell-release"] },
  pathGuard: { word: IPC.vfs_cmd_path_guard, answer: VFS_ANSWERS["path-guard"] },
  inspectionStart: { word: IPC.vfs_cmd_native_inspection_start, answer: VFS_ANSWERS["native-inspection-start"] },
  inspectionEnd: { word: IPC.vfs_cmd_native_inspection_end, answer: VFS_ANSWERS["native-inspection-end"] },
  inspections: { word: IPC.vfs_cmd_native_inspections, answer: VFS_ANSWERS["native-inspections"] },
}
// VFSCall is one entry of VFS_COMMANDS.
type VFSCall<S> = { word: string; answer: S }
// Refusal answers any command, and the dispatch ones, that declines.
export const Refusal = Schema.Struct({
  ok: Schema.Literal(false), error: Schema.String,
  error_code: Schema.optionalKey(Schema.String), repair: Schema.optionalKey(Repair),
  revision: Schema.optionalKey(Schema.Number), delta_hash: Schema.optionalKey(Schema.String),
})
type Refusal = typeof Refusal.Type
// decodeAnswer rejects a whole answer that breaks its schema, filling nothing in.
function decodeAnswer<S extends Schema.Decoder<unknown>>(schema: S, value: unknown, command: string): S["Type"] {
  try { return Schema.decodeUnknownSync(schema)(value) }
  catch (error) { throw new Error(`${ANSWER_ERROR.binary}${command}${ANSWER_ERROR.malformedResponse}${error instanceof Error ? error.message : String(error)}`, { cause: error }) }
}
const Numbers = Schema.mutable(Schema.Array(Schema.Number))
// The inputs a declaration consumed, and the producer units not yet delivered.
const DeclaredInputs = Schema.Struct({
  inputs: Schema.mutable(Schema.Array(Schema.Struct({ id: Schema.Number, title: Schema.String, unit: Schema.optionalKey(Schema.String) }))),
  undelivered: Schema.optionalKey(Strings),
})
// The IR-22 envelope: exactly these four fields.
const HandoffEnvelope = Schema.Struct({ result: Schema.String, additional_context: Schema.String, extra_artifacts: Strings, memory: Numbers })
type HandoffEnvelope = typeof HandoffEnvelope.Type
// What the core delivers when the interface comes back: the envelope, with the
// declared document's check and the ended session beside it, never inside.
const InterlocutorReturn = Schema.Struct({
  envelope: HandoffEnvelope, notice: Schema.String, child: Schema.optionalKey(Schema.String), root: Schema.optionalKey(Schema.String),
})
type InterlocutorReturn = typeof InterlocutorReturn.Type
// The in-flight direct orchestrator activities `dispatch executions` lists, and those whose capturing instance's lease lapsed.
const ActivityList = Schema.Struct({
  activities: Schema.Record(Schema.String, Schema.Struct({ session_id: Schema.String, owner: Schema.optionalKey(Schema.String), flight: Schema.optionalKey(Schema.String) })),
  orphaned_activities: Strings,
})
type NotHeld = { aborted: false }
const Delegation = Schema.Struct({
  dispatch: Schema.String, unit: Schema.String, root: Schema.String, attempt: Schema.String, agent: Schema.String, caller: Schema.String,
  admitted_at: Schema.Number, inputs: Numbers,
  child: Schema.optionalKey(Schema.String), undelivered: Schema.optionalKey(Strings), delivery: Schema.optionalKey(Numbers),
  terminated: Schema.optionalKey(Schema.Boolean), cancelling: Schema.optionalKey(Schema.Boolean), pending_launch: Schema.optionalKey(Schema.Boolean),
  ready: Schema.optionalKey(Schema.Boolean), settled: Schema.optionalKey(Schema.Boolean),
  owner: Schema.optionalKey(Schema.String), model: Schema.optionalKey(Schema.String), substitute: Schema.optionalKey(Schema.Boolean),
  identity: Schema.optionalKey(Strings),
})
type Delegation = typeof Delegation.Type
// BlockedDenial is what OpenCode fails a call with when a permission rule denies it:
// the rule's permission and resources, and a reason only when a hook gave one.
const BlockedDenial = Schema.Struct({
  _tag: Schema.Literal("Permission.BlockedError"), permission: Schema.String, resources: Schema.Array(Schema.String), reason: Schema.optional(Schema.String),
})
const blockedBy = (error: unknown) => Option.getOrUndefined(Schema.decodeUnknownOption(BlockedDenial)(error))
// modelName is the native model reference, including a selected variant.
export function modelName(value: unknown): string | undefined {
  if (isString(value) && value) return value
  if (!isRecord(value) || !isString(value.providerID) || !isString(value.id)) return undefined
  const variant = isString(value.variant) && value.variant ? `${FORMAT.hash}${value.variant}` : FORMAT.empty
  return `${value.providerID}${FORMAT.slash}${value.id}${variant}`
}
// withoutIdentity removes a substitute's PERSONA and SOUL texts from its
// composed system prompt: it holds the seat without its identity or voice.
export function withoutIdentity<Part extends { type: string; text: string }>(system: Part[], identity: string[]): Part[] {
  return system.map(part => ({ ...part, text: identity.reduce((text, block) => text.split(block).join(FORMAT.empty), part.text) }))
}
type DispatchResponse = InterlocutorReturn | NotHeld | Record<string, unknown> | null
// delegationOf reads an execution the core answered; undefined when it breaks the contract.
const delegationOf = (value: unknown): Delegation | undefined => Option.getOrUndefined(Schema.decodeUnknownOption(Delegation)(value))
// isHandoffEnvelope holds only for the four fields, none beside them.
export const isHandoffEnvelope = (value: unknown): value is HandoffEnvelope =>
  Option.isSome(Schema.decodeUnknownOption(HandoffEnvelope, EXACT_DECODE)(value))
export const isInterlocutorReturn = (value: unknown): value is InterlocutorReturn => Schema.is(InterlocutorReturn)(value) && isHandoffEnvelope(value.envelope)
// stringsOrNone reads a list of strings the core may leave out; anything else is none.
const stringsOrNone = (value: unknown): string[] => Option.getOrElse(Schema.decodeUnknownOption(Strings)(value), () => [])
export function responseObject(value: unknown, command: string): Record<string, unknown> {
  if (!isRecord(value)) throw new Error(`${ANSWER_ERROR.binary}${command}${ANSWER_ERROR.nonObject}`)
  return value
}
// malformed refuses a whole answer one of whose items breaks the contract, so a
// drift never reads as an absent claim, gate or execution.
const malformed = (command: string, item: string): never => { throw new Error(`${ANSWER_ERROR.binary}${command}${ANSWER_ERROR.malformedItem}${item}`) }
// VFSRefusal is a refusal from `takt-ai vfs`, keeping the fields it answered with.
export class VFSRefusal extends Error {
  readonly response: Refusal
  constructor(message: string, response: Refusal) {
    super(message)
    this.response = response
  }
}
const DISPATCH_ANSWERS = new Set(["prepare", "execution", "executions", "attach_child", "resolve", "inputs", "deliver", "interlocutor", "plan_status"])
// dispatchResponse returns result when it is the shape `dispatch` answers action with; null acknowledges a switch or result validation.
function dispatchResponse(result: Record<string, unknown>, action: unknown): DispatchResponse | undefined {
  if (DISPATCH_ANSWERS.has(String(action))) return result
  if (action === IPC.action_switch || action === IPC.action_validate_results) return Object.keys(result).length === 0 || result.ok === true ? null : undefined
  return result.ok === true ? result : undefined
}
function verbResponse(verb: string[], result: Record<string, unknown>, action: unknown): DispatchResponse | undefined {
  if (verb[0] === IPC.cmd_dispatch) return dispatchResponse(result, action)
  return undefined
}
export function parseCoordinationResponse(value: unknown, verb: string[], action: unknown): DispatchResponse {
  if (value === null) return null
  const result = responseObject(value, verb.join(FORMAT.space))
  if (isInterlocutorReturn(result)) return result
  if (action === IPC.action_session_deleted && result.aborted === false) return { aborted: false }
  const shaped = verbResponse(verb, result, action)
  if (shaped !== undefined) return shaped
  throw new Error(`${verb.join(FORMAT.space)}${FORMAT.space}${asString(action, ANSWER_ERROR.unknown)}${ANSWER_ERROR.unexpectedShape}`)
}

// sequentially awaits step for each item in order. Steps are not concurrent:
// each reads what the previous one wrote, and an error ends the rest.
export async function sequentially<T>(items: readonly T[], step: (item: T) => Promise<unknown>): Promise<void> {
  await items.reduce<Promise<unknown>>((previous, item) => previous.then(() => step(item)), Promise.resolve())
}

// nativeReadPath is the first of filePath, path or directory a native reader was given as text.
export function nativeReadPath(args: Record<string, unknown>): string {
  for (const key of [NATIVE_INPUT.filePath, NATIVE_INPUT.path, NATIVE_INPUT.directory]) {
    const value = args[key]
    if (isString(value)) return value
  }
  return FORMAT.empty
}
// allowsExplicitly reports whether the last permission rule naming toolName, or every tool, allows it.
function allowsExplicitly(rules: unknown, toolName: string): boolean {
  if (!Array.isArray(rules)) return false
  let decision: unknown
  for (const rule of rules) {
    if (isRecord(rule) && (rule.resource === toolName || rule.resource === PERMISSION.any) && (rule.action === PERMISSION.any || rule.action === toolName)) decision = rule.effect
  }
  return decision === PERMISSION.allow
}
// invariantsNotice tells a delegated unit which recorded invariants it consumes.
const invariantsNotice = (unit: string, consumed: number[], undelivered: string[] = []) => (consumed.length > 0
  ? renderPrompt(TEXT_ID.context.invariants_consumed, { unit, entries: entryRefs(consumed), read_tool: MEMORY_TOOLS.read })
  : renderPrompt(TEXT_ID.context.invariants_none, { unit }))
  + (undelivered.length ? renderPrompt(TEXT_ID.context.invariants_undelivered, { undelivered: undelivered.join(FORMAT.commaSpace) }) : FORMAT.empty)
// declaredInputs reports what a unit will consume, as dispatch_inputs recorded it.
const fromUnit = (unit?: string) => unit ? renderPrompt(TEXT_ID.directive.declared_inputs_from, { unit }) : FORMAT.empty
const declaredInputs = (unit: string, inputs: { id: number; title: string; unit?: string }[], undelivered: string[]) => {
  const lines = inputs.map(i => `${FORMAT.hash}${i.id}${FORMAT.space}${i.title}${fromUnit(i.unit)}`)
  const absent = undelivered.length ? renderPrompt(TEXT_ID.directive.declared_inputs_absent, { undelivered: undelivered.join(FORMAT.commaSpace) }) : FORMAT.empty
  return lines.length
    ? renderPrompt(TEXT_ID.directive.declared_inputs_some, { unit, lines: lines.join(FORMAT.semicolonSpace), absent })
    : renderPrompt(TEXT_ID.directive.declared_inputs_none, { unit, absent })
}
// gateLine reports one adopted gate of a verifier's assignment.
const gateLine = (gate: AdoptedGate) => {
  const refusal = gate.error ? renderPrompt(TEXT_ID.context.gate_refusal_suffix, { error: gate.error }) : FORMAT.empty
  return renderPrompt(TEXT_ID.context.gate_line, { author_key: gate.author_key, scope: gate.scope.join(FORMAT.commaSpace), refusal })
}
// gateNotice is the assignment of a verifier whose gates already arrived bound.
const gateNotice = (unit: string, allowed: string[], gates: AdoptedGate[]) => {
  const reading = allowed.includes(TOOL_NAMES.vfs_read) ? renderPrompt(TEXT_ID.context.gate_read_clause) : FORMAT.empty
  const verdict = allowed.includes(TOOL_NAMES.vfs_verify) ? renderPrompt(TEXT_ID.context.gate_verify_clause) : FORMAT.empty
  return renderPrompt(TEXT_ID.context.gate_notice, { unit, reading, verdict, gates: gates.map(gateLine).join(FORMAT.newline) })
}
// readsLabel names a reads selector the way its reader understands it.
const readsLabels = new Map([
  ["all", renderPrompt(TEXT_ID.context.author_reads_all)],
  ["free", renderPrompt(TEXT_ID.context.author_reads_free)],
])
const readsLabel = (selector: string) => readsLabels.get(selector) ?? selector
// authorNotice is the assignment of an author: the paths it owns, what else its
// unit reads, and the VFS conduct it may use.
const authorNotice = (unit: string, scope: string[], reads: string[], allowed: string[], unbound: string) => {
  const conduct = [
    allowed.includes(TOOL_NAMES.vfs_write) ? renderPrompt(TEXT_ID.context.author_conduct_write) : FORMAT.empty,
    allowed.includes(TOOL_NAMES.vfs_delete) ? renderPrompt(TEXT_ID.context.author_conduct_delete) : FORMAT.empty,
    allowed.includes(TOOL_NAMES.vfs_read) ? renderPrompt(TEXT_ID.context.author_conduct_read) : FORMAT.empty,
    allowed.includes(TOOL_NAMES.vfs_read) && reads.length > 0 ? renderPrompt(TEXT_ID.context.author_reads, { reads: reads.map(readsLabel).join(FORMAT.commaSpace) }) : FORMAT.empty,
  ].filter(Boolean).join(FORMAT.space)
  return renderPrompt(TEXT_ID.context.author_notice, { unit, scope: scope.join(FORMAT.commaSpace), unbound, conduct })
}

const SUBAGENT_SESSION_DESCRIPTION = paramDesc(TOOL_NAMES.subagent, NATIVE_INPUT.sessionID)
type ToolContent = string | ReadonlyArray<{ readonly type: "text"; readonly text: string } | { readonly type: "file"; readonly uri: string; readonly mime: string; readonly name?: string }> | undefined
// appendText adds a directive after a tool's own output.
const appendText = (content: ToolContent, text: string): ToolContent =>
  isString(content) || content === undefined ? `${content ?? FORMAT.empty}${text}` : [...content, { type: PART.text, text }]

// QUOTED_QUOTE closes a single-quoted shell word, emits a literal quote and reopens it.
const QUOTED_QUOTE = String.raw`'\''`
const shellQuote = (s: string) => `${SHELL_WRAPPER.quote}${s.replaceAll(SHELL_WRAPPER.quote, QUOTED_QUOTE)}${SHELL_WRAPPER.quote}`

// SHELL_ACTION is the permission action shell execution resolves under; the
// command itself is the resource the rules and the approval match.
const SHELL_ACTION = "shell"
// SCRIPT_TOOL is the host tool whose script calls other tools (Code Mode).
const SCRIPT_TOOL = "execute"
// completedCalls counts the calls a script completed, from the list the host
// keeps in that script's own result. A call refused before it ran records no
// activity of its own, and the host lists it as failed.
const completedCalls = (metadata: unknown): number => {
  const calls = isRecord(metadata) && Array.isArray(metadata.toolCalls) ? metadata.toolCalls : []
  return calls.filter((call) => isRecord(call) && call.status === STATUS.completed).length
}

// SHELL_NOT_ADMITTED is the status a command exits with when no admitted plan
// covers it. create.before cannot abort, so the command is replaced by its own
// refusal instead of reaching the workspace unwrapped.
const SHELL_NOT_ADMITTED = 122

// SHELL_MARKER_PREFIX opens the trailing shell comment that carries a shell
// call's token from execute.before to create.before; a comment leaves the
// command's meaning unchanged and create.before strips it before anything runs.
const SHELL_MARKER_PREFIX = "\n#takt-call:"
// SHELL_TOKEN_LENGTH is the hex length of a call token: 128 bits, unguessable.
const SHELL_TOKEN_LENGTH = 32
// LEASE_RENEW_INTERVAL_MS is how often this instance renews its lease on the
// executions it owns: a third of the core's lease TTL (90 s).
const LEASE_RENEW_INTERVAL_MS = 30_000
const SHELL_MARKER_PATTERN = new RegExp(`${SHELL_MARKER_PREFIX}([0-9a-f]{${SHELL_TOKEN_LENGTH}})$`)


// RESULT_AGENTS are the catalog instances that carry the takt-result-handoff
// skill. Those that stage no work deliver a memory artifact, so their
// delegation must call deliver_result before it ends; a VFS author calls it
// only to deliver a blocker.
const RESULT_AGENTS: string[] = requireStrings("__TAKT_RESULT_AGENTS__", "result agents")

// CONFIRMATION_PREFIX starts the permission action of every consent this plugin
// asks; every agent's rules ask the user for it.
const CONFIRMATION_PREFIX = "__TAKT_CONFIRMATION_PREFIX__"
// VFS_AUTHORS are the catalog instances granted VFS writes; only their native
// inspections reserve a read scope, so no other agent's read needs the core.
const VFS_AUTHORS: string[] = requireStrings("__TAKT_VFS_AUTHORS__", "VFS authors")

// deliversArtifact holds for an instance that delivers a memory artifact and
// stages no work: its shell runs natively, and its delegation is reminded to deliver.
const deliversArtifact = (agent?: string) => RESULT_AGENTS.includes(agent ?? FORMAT.empty) && !VFS_AUTHORS.includes(agent ?? FORMAT.empty)

// EXCEPTION_BOUNDS are the limits a user exception may raise, by the names the
// execution history records them under.
const EXCEPTION_BOUNDS = [
  "ceiling/concurrent-specialists", "budget/unplanned-units", "budget/contests",
  "budget/recovery-failures", "budget/recovery-actions", "budget/recovery-attempts", "budget/qa-strengthening-rounds",
] as const

const VFS_TOOL_NAMES: string[] = requireStrings("__TAKT_VFS_TOOLS__", "VFS tools")

// entryRefs renders memory entry IDs the way agents cite them.
const entryRefs = (ids: number[]) => ids.map(id => `${FORMAT.hash}${id}`).join(FORMAT.commaSpace)
// The plugin tools declare their inputs as effect Schemas: the host decodes each call once into
// the typed value execute receives and derives the advertised JSON Schema from the same declaration.
const str = (description?: string) => description ? Schema.String.annotate({ description }) : Schema.String
const bool = (description: string) => Schema.Boolean.annotate({ description })
const num = (description: string) => Schema.Number.annotate({ description })
const strings = (description: string) => Strings.annotate({ description })
const ints = (description: string) => Schema.mutable(Schema.Array(Schema.Int)).annotate({ description })
// authorKey passes a model-named author_key through when it was given.
const authorKey = (key?: string) => key === undefined ? {} : { author_key: key }

// asString narrows an unknown protocol field to a string, falling back
// instead of letting a non-string value stringify to the useless
// "[object Object]" (dispatch/shell fields are caller-supplied and only
// typed unknown because they pass through a Record<string, unknown>).
export const asString = (v: unknown, fallback: string): string => (isString(v) ? v : fallback)

// Prefixed names of the memory tools this plugin names, rendered from the Go constants that define them.
const MEMORY_TOOLS: { record: string; read: string } = requireMemoryTools("__TAKT_MEMORY_TOOLS__")

export default Plugin.define({
  id: "takt.vfs",
  async setup(ctx) {
    const workspace = ctx.location.directory
    const abort = new AbortController()
    let hostWaits = new AbortController()
    const home = homedir()
    if (await sameDirectory(workspace, home)) {
      console.warn(renderUIText(TEXT_ID.vfs.codegraph_home_dir_warning, { home }))
    } else {
      // MCP tools are catalogued during OpenCode startup. Prepare the index
      // synchronously here rather than from a later session event, so CodeGraph
      // is active by the time OpenCode asks its MCP server for tools.
      try {
        const codegraph = Bun.spawn([TAKT_AI, IPC.cmd_codegraph, IPC.codegraph_cmd_ensure_index], { detached: true, cwd: workspace, stdin: RUNTIME.ignore, stdout: RUNTIME.pipe, stderr: RUNTIME.pipe })
        const [out, err, code] = await ipcOutput(codegraph, PROCESS_LABEL.codegraph)
        if (code !== 0) throw new Error(err.trim() || out.trim() || `${PROCESS_ERROR.exit}${code}`)
      } catch (error) {
        console.error(LOG.codegraph, error)
      }
    }

    // Execution facts live in history. The plugin retains only outstanding host
    // wait promises: transport correlation with no power to authorize a call.
    const watching = new Map<string, number>()
    const watchFailures = new Map<string, string>()
    // INSTANCE names this harness instance in the execution history, which
    // records the executions it owns; the lease it renews keeps them its own.
    const INSTANCE = randomUUID()

    // Exact host invocation correlation only. Every owner checks these IDs
    // against its live state; this map cannot grant or extend an execution.
    const invocations = new Map<string,Pick<Delegation,"dispatch"|"root"|"attempt"|"unit">>()
    const execution = async (dispatch: string) => delegationOf(await dispatchAction({ action: IPC.action_execution, dispatch }))
    const executionFor = async (child: string, agent?: string) => delegationOf(await dispatchAction({ action: IPC.action_resolve, child, agent }))
    type Activity = { id: string; root: string; own: boolean; orphaned: boolean; unmonitored: boolean }
    // inFlight reads what is in flight once: the unsettled executions, each
    // marked mine when this instance may act on it (its own, or one the core
    // reports orphaned because its owner's lease lapsed), and the direct
    // orchestrator activities, each with whether this instance captures it and
    // whether the core reports it orphaned.
    async function inFlight(): Promise<{ executions: Array<Delegation & { mine: boolean }>; activities: Activity[] }> {
      const answer = await dispatchAction({ action: IPC.action_executions })
      const result = responseObject(answer, PROCESS_LABEL.dispatchExecutions)
      const orphaned = stringsOrNone(result.orphaned)
      const all = isRecord(result.executions) ? Object.values(result.executions).map(d => delegationOf(d) ?? malformed(PROCESS_LABEL.dispatchExecutions, ANSWER_ERROR.malformedExecution)) : []
      const executions = all.flatMap(d => !d.settled ? [{ ...d, mine: d.owner === INSTANCE || orphaned.includes(d.dispatch) }] : [])
      const { activities, orphaned_activities: orphanedActivities } = decodeAnswer(ActivityList, answer, PROCESS_LABEL.dispatchExecutions)
      return {
        executions,
        activities: Object.entries(activities).map(([id, a]) => ({ id, root: a.session_id, own: a.owner === INSTANCE, orphaned: orphanedActivities.includes(id), unmonitored: a.flight === HISTORY.unmonitored })),
      }
    }
    const unsettledExecutions = async () => (await inFlight()).executions
    // markActivitiesUnmonitored records lost capture for each listed activity.
    // The core keeps the activity in flight and ignores a repeat.
    async function markActivitiesUnmonitored(activities: Array<{ id: string; root: string }>) {
      await Promise.all(activities.map(a =>
        dispatchAction({ action: IPC.action_activity_unmonitored, session: a.root, activity_id: a.id })
          .catch(error => console.error(LOG.unmonitoredActivity, a.id, error))))
    }
    // A terminal host record of the exact native call settles any execution,
    // whoever owns it; only the owner, or any instance once the owner's lease
    // lapsed, starts a host wait on a child.
    async function nativeCall(d: Delegation) {
      const messages = await ctx.session.context({ sessionID:d.caller }, { signal:AbortSignal.any([abort.signal,AbortSignal.timeout(IPC_TIMEOUT_MS)]) })
      const callID = d.dispatch.startsWith(`${d.caller}${FORMAT.colon}`) ? d.dispatch.slice(d.caller.length + 1) : undefined
      return messages.flatMap(message => message.type === ROLE.assistant ? message.content : [])
        .find(part => part.type === PART.tool && part.name === TOOL_NAMES.subagent && part.id === callID)
    }
    const notFound = (error: unknown) => isRecord(error) && error._tag === ERROR_TAG.sessionNotFound
    type Launch = { state: "gone" | "error" | "completed" | "open"; child?: string }
    async function observedLaunch(d: Delegation): Promise<Launch> {
      try {
        const call = await nativeCall(d)
        // A compacted launch is no longer in the caller's context.
        if (!call && d.child && !d.pending_launch) return { state: LAUNCH.completed }
        if (call?.type !== PART.tool || call.state.status === STATUS.streaming) return { state: LAUNCH.open }
        const child = call.state.metadata?.sessionID
        return {
          state: call.state.status === STATUS.running ? LAUNCH.open : call.state.status,
          ...(isString(child) && child ? { child } : {}),
        }
      } catch (error) {
        if (notFound(error)) return { state: LAUNCH.gone }
        throw error
      }
    }
    const reconcileNativeInspection = async (call: Inspection) => {
      try {
        // A deleted caller session can never complete the call: it is terminal.
        let gone = false
        const messages = await ctx.session.context({sessionID:call.caller_session},{signal:AbortSignal.any([abort.signal,AbortSignal.timeout(IPC_TIMEOUT_MS)])})
          .catch((error: unknown) => { if (notFound(error)) { gone = true; return [] } throw error })
        const observed = messages.flatMap(message => message.type === ROLE.assistant ? message.content : [])
          .find(part => part.type === PART.tool && part.id === (call.tool_call_id || call.call_id))
        if (!gone && (observed?.type !== PART.tool || (observed.state.status !== STATUS.completed && observed.state.status !== STATUS.error))) return
        await taktUnlocked(VFS_COMMANDS.inspectionEnd, {
          session_id: call.session_id, caller_session: call.caller_session,
          caller_agent: call.caller_agent, caller_dispatch: FORMAT.empty, work_unit_id: FORMAT.empty, call_id: call.call_id,
        })
      } catch (error) { console.error(LOG.inspectionReconciliation,call.call_id,error) }
    }
    // Inspections are reconciled one at a time: each one ends a call the host reports on.
    const reconcileNativeInspections = async () => {
      const response = await taktUnlocked(VFS_COMMANDS.inspections, { session_id:PLUGIN_VALUE.reconcileCaller, caller_session:PLUGIN_VALUE.reconcileCaller, caller_agent:OBS.harness })
      await sequentially(response.inspections, reconcileNativeInspection)
    }
    const target = (d: Delegation) => ({ session: d.root, event: d.unit, dispatch: d.dispatch, attempt: d.attempt })
    const ABANDON_SETTLE_WAIT_MS = 150
    const ABANDON_PASSES = 3
    const settleWakeups = new Set<() => void>()
    const notifyDelegationActivity = () => {
      for (const wake of settleWakeups) wake()
      settleWakeups.clear()
    }
    function waitDelegationActivity(ms: number, signal?: AbortSignal): Promise<boolean> {
      const combined = signal ? AbortSignal.any([abort.signal, signal]) : abort.signal
      if (combined.aborted) return Promise.resolve(false)
      return new Promise<boolean>(resolve => {
        const done = (woke: boolean) => {
          clearTimeout(timer)
          settleWakeups.delete(onActivity)
          combined.removeEventListener(RUNTIME.abort, onAbort)
          resolve(woke)
        }
        const onActivity = () => done(true)
        const onAbort = () => done(false)
        const timer = setTimeout(() => done(false), ms)
        timer.unref?.()
        settleWakeups.add(onActivity)
        combined.addEventListener(RUNTIME.abort, onAbort, { once: true })
      })
    }

    async function requestCancellation(d: Delegation, caller?: Caller) {
      const request = { action: IPC.action_cancel, ...target(d) }
      if (caller) await governed(caller, request)
      else await dispatchAction(request)
      return execution(d.dispatch)
    }

    // The core serializes native stops with child reuse. Idle alone is not
    // termination: an idle session can still own running background jobs.
    async function confirmTermination(d: Delegation, outcome: string): Promise<boolean> {
      await dispatchAction({ action: d.cancelling ? IPC.action_abandon : IPC.action_finish, ...target(d), outcome, ...(d.child ? { child: d.child } : {}) })
      return d.cancelling ? Boolean((await execution(d.dispatch))?.settled) : true
    }

    async function waitChild(d: Delegation, child: string): Promise<boolean> {
      const signals = [abort.signal, hostWaits.signal]
      if (d.cancelling) signals.push(AbortSignal.timeout(IPC_TIMEOUT_MS))
      try {
        await ctx.session.wait({ sessionID: child }, { signal: AbortSignal.any(signals) })
      } catch (error) {
        if (!notFound(error)) throw error
        return confirmTermination(d, IPC.outcome_absent)
      }
      return confirmTermination(d, IPC.outcome_idle)
    }

    // watchKey tells a cancelled delegation's wait from the one that preceded
    // it: an ordinary wait has no deadline and must not hold back the stop.
    function watchKey(d: Delegation): string {
      return d.cancelling ? `${d.dispatch}${FORMAT.colon}${IPC.action_cancel}` : d.dispatch
    }

    function watchChild(d: Delegation, child: string, force = false) {
      const key = watchKey(d)
      const count = watching.get(key) ?? 0
      if (!force && count > 0) return
      watching.set(key, count + 1)
      void waitChild(d, child)
        .then(settled => {
          watchFailures.delete(d.dispatch)
          return settled
        })
        .catch(error => {
          watchFailures.set(d.dispatch, error instanceof Error ? error.message : String(error))
          console.error(LOG.delegationReconciliation, d.dispatch, error)
          return true
        })
        .finally(() => {
          const left = (watching.get(key) ?? 1) - 1
          if (left <= 0) watching.delete(key)
          else watching.set(key, left)
        })
        .then(wake => { if (wake) notifyDelegationActivity() })
    }

    async function childAbsent(child: string): Promise<boolean> {
      try {
        await ctx.session.get({ sessionID: child }, { signal: AbortSignal.any([abort.signal, AbortSignal.timeout(IPC_TIMEOUT_MS)]) })
        return false
      } catch (error) {
        if (notFound(error)) return true
        throw error
      }
    }

    function needsAutoCancel(d: Delegation, launch: Launch): boolean {
      return !d.cancelling && (launch.state === LAUNCH.gone || (launch.state === LAUNCH.error && Boolean(d.child)))
    }

    async function syncLaunchChild(d: Delegation & { mine?: boolean }, launch: Launch): Promise<(Delegation & { mine?: boolean }) | undefined> {
      let next = d
      if (launch.child && (launch.child !== next.child || next.pending_launch)) {
        const linked = await adoptChild(launch.child, next.agent, next)
        if (!linked) return undefined
        next = { ...next, ...linked }
      }
      if (needsAutoCancel(next, launch)) {
        const pending = await requestCancellation(next)
        if (!pending || pending.settled) return undefined
        next = { ...pending, mine: next.mine }
      }
      return next
    }

    function canSettleNonstart(d: Delegation, state: Launch["state"]): boolean {
      return state === LAUNCH.error || (!d.ready && (Boolean(d.cancelling) || state === LAUNCH.gone))
    }

    async function reconcileAttachedChild(d: Delegation & { mine?: boolean }, child: string, launch: Launch, observed?: Launch, forceWatch = false) {
      if (!d.cancelling && (launch.state === LAUNCH.open || Boolean(observed))) return
      if (!forceWatch && (watching.get(watchKey(d)) ?? 0) > 0) return
      const absent = await childAbsent(child)
      if (d.cancelling) {
        const interrupt = absent ? { action: IPC.action_interrupt, ...target(d), child, outcome: IPC.outcome_absent } : { action: IPC.action_interrupt, ...target(d), child }
        await dispatchAction(interrupt)
        if (launch.state === LAUNCH.open) return
      }
      if (absent) {
        watchFailures.delete(d.dispatch)
        await confirmTermination(d, IPC.outcome_absent)
        return
      }
      if (!d.mine && !d.cancelling) return
      watchChild(d, child, forceWatch)
    }

    // A launch callback, host progress, lost caller and lease pass all refer
    // to the same attempt. A running launch can still create work after an
    // interrupt, so stop known jobs early but keep the reservation.
    async function reconcileDelegation(d: Delegation & { mine?: boolean }, observed?: Launch, forceWatch = false) {
      if (d.settled) return
      const launch = observed ?? await observedLaunch(d)
      const synced = await syncLaunchChild(d, launch)
      if (!synced || synced.settled) return
      if (!synced.child) {
        if (canSettleNonstart(synced, launch.state)) await confirmTermination(synced, IPC.outcome_nonstart)
        else if (synced.cancelling) console.error(LOG.cancellationAwaitsLaunch, synced.dispatch, launch.state)
        return
      }
      await reconcileAttachedChild(synced, synced.child, launch, observed, forceWatch)
    }

    function pendingAbandonReason(d: Delegation | undefined, failure: string): string {
      if (failure) return failure
      if (!d?.child) return renderPrompt(TEXT_ID.directive.dispatch_abandon_reason_no_child)
      return renderPrompt(TEXT_ID.directive.dispatch_abandon_reason_running)
    }

    async function awaitAbandonWakeup(dispatch: string, deadline: number, signal?: AbortSignal): Promise<Delegation | undefined> {
      const remaining = deadline - Date.now()
      if (remaining <= 0) return undefined
      if (!(await waitDelegationActivity(remaining, signal))) return undefined
      return execution(dispatch)
    }

    async function runAbandonPass(d: Delegation, forceWatch: boolean): Promise<string> {
      watchFailures.delete(d.dispatch)
      try {
        await reconcileDelegation(d, undefined, forceWatch)
        return watchFailures.get(d.dispatch) ?? FORMAT.empty
      } catch (error) {
        console.error(LOG.delegationReconciliation, d.dispatch, error)
        return error instanceof Error ? error.message : String(error)
      }
    }

    async function completeAbandonment(pending: Delegation, signal?: AbortSignal): Promise<{ ended?: Delegation; reason: string }> {
      const deadline = Date.now() + ABANDON_SETTLE_WAIT_MS * ABANDON_PASSES
      let current: Delegation | undefined = pending
      let failure = await runAbandonPass(current, true)
      current = await execution(pending.dispatch)
      failure = failure || (watchFailures.get(pending.dispatch) ?? FORMAT.empty)
      for (let pass = 1; pass <= ABANDON_PASSES && !failure && current && !current.settled; pass++) {
        current = await awaitAbandonWakeup(pending.dispatch, deadline, signal)
        failure = watchFailures.get(pending.dispatch) ?? FORMAT.empty
        if (!current || current.settled || failure) break
        failure = await runAbandonPass(current, false)
        current = await execution(pending.dispatch)
        failure = failure || (watchFailures.get(pending.dispatch) ?? FORMAT.empty)
      }
      if (!current) current = await execution(pending.dispatch)
      return { ended: current, reason: pendingAbandonReason(current, failure) }
    }

    async function reconcileSafely(d: Delegation & { mine?: boolean }) {
      try { await reconcileDelegation(d) }
      catch (error) { console.error(LOG.delegationReconciliation, d.dispatch, error) }
    }
    const reconcileStoredDelegations = async () => {
      await reconcileNativeInspections().catch(error => console.error(LOG.inspectionReconciliation,error))
      // While the host stream is down, the lost capture of what this instance
      // watches is recorded again, so a write that failed is retried. Otherwise
      // only an instance that stopped renewing its lease lost the capture of the
      // activities it ran; whichever instance notices records that gap.
      const current = await inFlight()
      if (!eventsRunning && !disposed) {
        await recordLostCapture(current).catch(error => console.error(LOG.lostCapture, error))
      } else {
        await markActivitiesUnmonitored(current.activities.filter(a => a.orphaned && !a.own && !a.unmonitored))
          .catch(error => console.error(LOG.orphanedActivity, error))
      }
      await sequentially(current.executions, reconcileSafely)
    }
    async function delegatedUnit(sessionID: string): Promise<string> {
      const d = await executionFor(sessionID)
      if (!d) throw denial(TEXT_ID.refusal.no_running_delegation, { sessionID }, { session_id: sessionID })
      return d.unit
    }

    async function rootSession(id: string): Promise<string> {
      const seen = new Set<string>()
      let current = id
      while (!seen.has(current)) {
        seen.add(current)
        const link:unknown = await dispatchAction({ action: IPC.action_resolve, child: current })
        if (link && isRecord(link) && isString(link.root)) return link.root
        const info = await ctx.session.get({ sessionID: current })
        if (!info.parentID) return current
        current = info.parentID
      }
      throw new Error(`${SESSION_ERROR.session}${id}${SESSION_ERROR.parentCycle}`)
    }

    // Caller is the host-delivered context of whoever runs a VFS command.
    type Caller = { sessionID: string; agent?: string; id?: string; messageID?: string }
    type Request = Record<string, unknown>
    // callerBlock is the caller's identity as the harness delivers it, derived
    // per call and never stored: the core resolves what the caller holds.
    async function callerBlock(c: Caller): Promise<Request> {
      const call = c.id ? invocations.get(`${c.sessionID}${FORMAT.colon}${c.id}`) : undefined
      const root = call?.root ?? await rootSession(c.sessionID)
      return { session_id: root, caller_session: c.sessionID, caller_agent: c.agent ?? FORMAT.empty, ...(call ? {caller_dispatch:call.dispatch,caller_attempt:call.attempt} : {}) }
    }
    // The core workspace lock, not a process-global queue, serializes effects.
    // takt runs one VFS command for c; fields may name a claim's target unit.
    const takt = async <S extends Schema.Decoder<unknown>>(command: VFSCall<S>, c: Caller, fields: Request = {}) => {
      const unit = command.word === IPC.vfs_cmd_bind || command.word === IPC.vfs_cmd_adopt_gates
        ? { work_unit_id: await delegatedUnit(c.sessionID) } : {}
      const request = { ...await callerBlock(c), ...unit, ...fields }
      return repairOperation(() => taktUnlocked(command, request), approval => taktUnlocked(command, { ...request, repair: approval, accept_failing: false }), c)
    }
    // holdsInterface reports whether session is the temporary interlocutor its
    // root lent the interface to, as the history records it.
    async function holdsInterface(session: string): Promise<boolean> {
      const root = await rootSession(session)
      if (root === session) return false
      const holder: unknown = await dispatchAction({ action: IPC.action_interlocutor, session: root })
      return isRecord(holder) && holder.holder === session
    }
    async function repairOperation<T>(run: () => Promise<T>, resume: (approval: Request) => Promise<T>, c: Caller): Promise<T> {
      try { return await run() }
      catch (error) {
        if (!(error instanceof VFSRefusal)) throw error
        const repair = error.response.repair
        if (!repair) throw error
        const diagnostic = renderPrompt(TEXT_ID.refusal.repair_diagnostic, {
          reason: repair.reason, kind: repair.kind, id: repair.id, author: repair.author, paths: repair.paths.join(FORMAT.commaSpace), state: repair.state,
        })
        // The user approves a repair; whoever speaks with the user asks.
        const interlocutor = c.agent === ORCHESTRATOR_ID || await holdsInterface(c.sessionID)
        if (!interlocutor) throw new VFSRefusal(renderPrompt(TEXT_ID.refusal.repair_non_interlocutor, { diagnostic }), error.response)
        if (!c.agent || !c.id || !c.messageID) {
          throw new VFSRefusal(renderPrompt(c.agent === ORCHESTRATOR_ID ? TEXT_ID.refusal.repair_retry_orchestrator : TEXT_ID.refusal.repair_retry_interlocutor, { diagnostic }), error.response)
        }
        const approval = { kind: repair.kind, id: repair.id, state: repair.state, preserve: repair.preserve }
        await confirmWithUser(`${CONFIRM.vfsRepair}${repair.kind}`, repair.id, { reason: repair.reason, author: repair.author, files: repair.paths.join(FORMAT.commaSpace), state: repair.state, preserve_current_files: String(repair.preserve) }, { sessionID:c.sessionID, agent:c.agent, id:c.id, messageID:c.messageID })
        // Re-entry evaluates the original operation; this consent covers no
        // ownership, verification, failing-verdict or native shell decision.
        return resume(approval)
      }
    }
    // governed runs an interlocutor's coordination request; a pending repair is
    // asked of the user exactly as for every VFS command.
    const governed = (c: Caller, request: Request, run: (request: Request) => Promise<DispatchResponse> = dispatchAction) =>
      repairOperation(() => run(request), approval => run({ ...request, repair: approval }), c)
    // findClaims returns the claims held for exactly this root session, work unit and
    // agent instance while they are in one of the given states.
    const findClaims = async (c: Caller, root: string, unit: string, agent: string, states: ("pending" | "active")[]): Promise<OwnershipClaim[]> =>
      (await takt(VFS_COMMANDS.claims, c)).claims.filter((x: OwnershipClaim) =>
        x.root_session_id === root && x.work_unit_id === unit && x.agent_id === agent && x.target_instance === agent && states.some(state => x[state] === true))

    // Observability is deliberately a side channel: telemetry failure must never
    // change the outcome of the governed operation. The Go CLI validates the
    // envelope and persists it in the workspace-local event store.
    const observe = (eventClass: string, source: string, agent: string, sessionID: string, attributes: Record<string, unknown>, workUnitID: string = FORMAT.empty, attemptID: string = FORMAT.empty) =>
      observeEvent(TAKT_AI, IPC, workspace, eventClass, source, agent, sessionID, attributes, workUnitID, attemptID)

    // refused records a governed refusal before it reaches the caller: the
    // denials are the signal of whether conduct and controls agree, so they are
    // observed like any other dispatch decision, then thrown unchanged. It is the
    // one path every refusal takes.
    const refused = <E extends Error>(reasonCode: string, agent: string, sessionID: string, error: E, workUnitID: string = FORMAT.empty): E =>
      recordRefusal(TAKT_AI, IPC, OBS, workspace, reasonCode, agent, sessionID, error, workUnitID)
    // denial renders a registry refusal as the error a call fails with, and records it.
    const denial = (id: string, c: { sessionID: string; agent?: string }, vars?: Record<string, string>, workUnitID: string = FORMAT.empty) =>
      refused(id.replace(/^refusal\.vfs\./, FORMAT.empty), c.agent ?? FORMAT.empty, c.sessionID, new Error(renderPrompt(id, vars)), workUnitID)

    async function taktUnlocked<S extends Schema.Decoder<unknown>>(command: VFSCall<S>, request: Record<string, unknown>): Promise<S["Type"]> {
      const label = `${IPC.cmd_vfs}${FORMAT.space}${command.word}`
      const proc = Bun.spawn([TAKT_AI, IPC.cmd_vfs, command.word, IPC.flag_workspace, workspace], {
        detached:true, stdin: RUNTIME.pipe, stdout: RUNTIME.pipe, stderr: RUNTIME.pipe, cwd: workspace,
      })
      proc.stdin.write(JSON.stringify(request))
      proc.stdin.end()
      // takt-ai reports its failures on stderr, so a refusal is read from there.
      const timeoutPromptID = asString(request.caller_agent, FORMAT.empty) === ORCHESTRATOR_ID
        ? TEXT_ID.refusal.ipc_timeout
        : TEXT_ID.refusal.ipc_timeout_specialist
      const [out, err, code] = await ipcOutput(proc, label, IPC_TIMEOUT_MS, timeoutPromptID)
      let output: unknown
      try { output = JSON.parse(out) }
      catch (e) {
        // A failed command reports on stderr and leaves stdout empty; only
        // unparseable output from a successful exit is a parse failure.
        throw new Error(`${ANSWER_ERROR.binary}${label}${PROCESS_ERROR.exited}${code}${FORMAT.colonSpace}${err || out}`, code === 0 ? { cause: e } : undefined)
      }
      if (code !== 0 || isRecord(output) && output.ok === false) {
        const refusal = decodeAnswer(Refusal, output, label)
        const error = new VFSRefusal(refusal.error, refusal)
        // A repair or a failing verdict goes to the user for approval: it is gated, not denied.
        const gated = refusal.repair !== undefined || refusal.error_code === ERROR_CODES.failing_verdict
        throw gated ? error : refused(refusal.error_code ?? `${command.word}${REASON.refusedSuffix}`, asString(request.caller_agent, FORMAT.empty), asString(request.session_id, FORMAT.empty), error)
      }
      return decodeAnswer(command.answer, output, label)
    }

    // releaseShellSession is armed with the shell hooks below.
    let releaseShellSession: (sessionID: string, importDelta: boolean) => Promise<void> = () => Promise.resolve()

    // ─── shell capture ────────────────────────────────────────────────────────
    // Specialist shell execution is governed by VFS: the harness resolves a
    // shell plan from the binding's own scope, then imports workspace mutations
    // as a staged delta. The orchestrator instead uses OpenCode's native shell
    // permissions and is never required to bind or route through VFS.
    //
    // OpenCode runs a shell tool call as: tool execute.before (session and
    // agent known, input rewritable) → shell create.before (command only) →
    // permission evaluate (carries the tool call it belongs to). execute.before
    // admits the call and appends an unguessable per-call token to the command as
    // a trailing shell comment; create.before finds the call by that token,
    // strips it and swaps the shell executable for a supervised one without
    // touching the command text; evaluate finds the call by its tool call id and
    // only applies the decision admission already took.
    type ShellPlan = { spec_path: string; capture: boolean; outbox: boolean }
    const createShellWrapper = async (specPath: string): Promise<{ dir: string; wrapper: string }> => {
      const dir = await mkdtemp(join(tmpdir(), SHELL_WRAPPER.dirPrefix))
      const wrapper = join(dir, SHELL_WRAPPER.file)
      try {
        await writeFile(wrapper, [
          SHELL_WRAPPER.shebang,
          `${SHELL_WRAPPER.exec}${shellQuote(TAKT_AI)}${FORMAT.space}${IPC.cmd_vfs}${FORMAT.space}${IPC.vfs_cmd_exec}${FORMAT.space}${IPC.flag_spec}${FORMAT.space}${shellQuote(specPath)}`,
          FORMAT.empty,
        ].join(FORMAT.newline), { mode: 0o700 })
        return { dir, wrapper }
      } catch (e) {
        await rm(dir, { recursive: true, force: true })
        throw e
      }
    }
    // ready is false while the transport request is still running.
    // started claims the call for create.before; wrapped says the confined shell is armed.
    type AdmittedShell = {
      ready?: boolean; callID: string; session: string; agent?: string; toolKey: string
      started: boolean; wrapped: boolean; evaluation?: Promise<string | undefined>; capture: boolean; outbox: boolean; wrapper?: string
    }
    type DirectShell = { toolKey: string; started: boolean }
    // Admission is one synchronous critical section per call token: the entry is
    // reserved before any await and released on failure, and create.before claims
    // it before its first await, so no check spans an await (STR-16).
    const admittedShell = new Map<string, AdmittedShell>()
    // The orchestrator's native-permission admission, by call token, until create.
    // Each reservation is bound to its tool call and expires with it.
    const directShell = new Map<string, DirectShell>()
    const toolKeyOf = (event: { sessionID: string; id?: string }) => `${event.sessionID}${FORMAT.colon}${event.id}`
    const markShell = (command: string, token: string) => `${command}${SHELL_MARKER_PREFIX}${token}`
    // tokenOf splits an executed command into its text and the token it carries.
    const tokenOf = (command: string): { text: string; token?: string } => {
      const found = SHELL_MARKER_PATTERN.exec(command)
      return found ? { text: command.slice(0, found.index), token: found[1] } : { text: command }
    }
    // admitDirect lets the orchestrator run on the native shell, reserving it for create.before.
    const admitDirect = (toolKey: string, token: string) => {
      directShell.set(token, { toolKey, started: false })
    }
    // shellPlanOf reads the plan shell-prepare admitted.
    const shellPlanOf = (shell: typeof Shell.Type): ShellPlan => ({ spec_path: shell.spec_path, capture: shell.capture, outbox: shell.outbox === true })

    // The first execute.before pins the tool call to the execution its session
    // runs, before any other hook (the shell's included) acts for that call.
    const toolStartedAt = new Map<string, number>()
    await ctx.tool.hook(HOOK.executeBefore, async (event) => {
      toolStartedAt.set(toolKeyOf(event), Date.now())
      if (event.agent === ORCHESTRATOR_ID) return
      const d = await executionFor(event.sessionID, event.agent)
      if (!d) return
      invocations.set(toolKeyOf(event), { dispatch: d.dispatch, root: d.root, attempt: d.attempt, unit: d.unit })
    })

    await ctx.tool.hook(HOOK.executeBefore, async (event) => {
      if (event.tool !== SHELL_ACTION) return
      const input = isRecord(event.input) ? event.input : {}
      const command = asString(input.command, FORMAT.empty)
      // The call is correlated into create.before by its token, so every
      // reservation is made before the first await.
      const toolKey = toolKeyOf(event)
      const token = randomUUID().replaceAll(FORMAT.dash, FORMAT.empty).slice(0, SHELL_TOKEN_LENGTH)
      event.input = { ...input, command: markShell(command, token) }
      if (event.agent === ORCHESTRATOR_ID) {
        admitDirect(toolKey, token)
        return
      }
      const callID = randomUUID()
      const entry: AdmittedShell = { callID, session: event.sessionID, agent: event.agent, toolKey, started: false, wrapped: false, capture: false, outbox: false }
      admittedShell.set(token, entry)
      try {
        // The core resolves kernel confinement policy and staged view from the caller's role and binding.
        const res = await takt(VFS_COMMANDS.shellPrepare, event, { call_id: callID, command, tool_call_id: event.id, ...(isString(input.workdir) ? { workdir: input.workdir } : {}) })
        const plan = shellPlanOf(res.shell)
        entry.capture = plan.capture
        entry.outbox = plan.outbox
        entry.ready = true
      } catch (e) {
        admittedShell.delete(token)
        throw e
      }
    })

    await ctx.shell.hook(HOOK.createBefore, async (input) => {
      // create.before cannot abort, so a refused command is replaced by its own refusal.
      const refuse = (id: string, c: { sessionID: string; agent?: string }, vars?: Record<string, string>) => {
        input.command = `${SHELL_WRAPPER.echo}${JSON.stringify(denial(id, c, vars).message)}${SHELL_WRAPPER.exitAfterStderr}${SHELL_NOT_ADMITTED}`
      }
      const { text, token } = tokenOf(input.command)
      // A shell tool call carries a token, which execute.before appends. A command
      // without one is the user's own (`!cmd`): the renderer denies every agent
      // the automation tools, the only other path to a tokenless shell, so it runs as written.
      if (!token) return
      const direct = directShell.get(token)
      if (direct) {
        if (direct.started) return refuse(TEXT_ID.refusal.shell_not_admitted_command, { sessionID: FORMAT.empty })
        direct.started = true
        input.command = text
        directShell.delete(token)
        return // The orchestrator uses OpenCode's native shell permission, not VFS.
      }
      // create.before cannot abort, so an unadmitted token is replaced by its own refusal.
      const admitted = admittedShell.get(token)
      if (!admitted?.ready || admitted.started) return refuse(TEXT_ID.refusal.shell_not_admitted_command, { sessionID: admitted?.session ?? FORMAT.empty, agent: admitted?.agent })
      // Claim the call before the first await: a second create.before for the
      // same token finds it started.
      admitted.started = true
      input.command = text
      const { callID } = admitted
      try {
        const plan = shellPlanOf((await takt(VFS_COMMANDS.shellContinue,{sessionID:admitted.session,agent:admitted.agent},{call_id:callID,phase:IPC.phase_start})).shell)
        admitted.capture = plan.capture
        admitted.outbox = plan.outbox
        // The command text stays as admitted: OpenCode parses it for its own
        // permission check after this hook. The wrapper delegates execution,
        // environment scrubbing, kernel confinement, and process-group supervision
        // to `takt-ai vfs exec --spec`.
        const { dir, wrapper } = await createShellWrapper(plan.spec_path)
        admitted.wrapper = dir
        input.shell = wrapper
        admitted.wrapped = true
      } catch (e) {
        refuse(TEXT_ID.refusal.shell_plan_unavailable, { sessionID: admitted.session, agent: admitted.agent }, { reason: e instanceof Error ? e.message : String(e) })
      }
    })

    // evaluateShell returns the refusal for a call the core could not evaluate.
    const evaluateShell = async (mine: AdmittedShell): Promise<string | undefined> => {
      try {
        await takt(VFS_COMMANDS.shellContinue, { sessionID: mine.session, agent: mine.agent }, { call_id: mine.callID, phase: IPC.phase_evaluate })
        return undefined
      } catch (error) {
        return denial(TEXT_ID.refusal.shell_eval_error, { sessionID: mine.session, agent: mine.agent }, { reason: error instanceof Error ? error.message : String(error) }).message
      }
    }

    await ctx.permission.hook(HOOK.evaluate, async (event) => {
      if (event.action !== SHELL_ACTION || event.agent === ORCHESTRATOR_ID) return
      // OpenCode asks over each sub-command it parsed out of the call, so the
      // admission is found by the tool call the request names and evaluated
      // once per call: repeated sub-commands of a compound command reuse the
      // same decision without re-entering shell-continue.
      const key = event.source ? toolKeyOf({ sessionID: event.sessionID, id: event.source.id }) : undefined
      const mine = key ? [...admittedShell.values()].find((a) => a.wrapped && a.toolKey === key && a.ready) : undefined
      if (!mine) {
        event.effect = PERMISSION.deny
        event.message = denial(TEXT_ID.refusal.shell_not_admitted_permission, event).message
        return
      }
      mine.evaluation ??= evaluateShell(mine)
      const refusal = await mine.evaluation
      if (refusal !== undefined && event.effect !== PERMISSION.deny) {
        event.effect = PERMISSION.deny
        event.message = refusal
      }
    })

    // The entry of an ended call is always released; armed staged or outbox calls
    // settle through shell-complete (which also retires setup-failed and
    // never-invoked runs cleanly), while read-only calls release without importing.
    // It answers what the command's output must add: the changes it reverted.
    async function finishShell(token: string, admitted: AdmittedShell, sessionID: string, importDelta: boolean): Promise<string> {
      admittedShell.delete(token)
      if (admitted.wrapper) await rm(admitted.wrapper, { recursive: true, force: true })
      if (!importDelta || !admitted.wrapped || (!admitted.capture && !admitted.outbox)) {
        await takt(VFS_COMMANDS.shellRelease,{sessionID:admitted.session,agent:admitted.agent},{call_id:admitted.callID})
        return FORMAT.empty
      }
      // A failing command keeps its delta: it is imported, retained, and left
      // unverified for the gate to judge. An unbound caller has no staged
      // state, so its answer carries no delta hash.
      const res = await takt(VFS_COMMANDS.shellComplete, { sessionID, agent: admitted.agent }, { call_id: admitted.callID })
      return res.reverted.length > 0 ? renderPrompt(TEXT_ID.directive.shell_reverted, { paths: res.reverted.join(FORMAT.commaSpace) }) : FORMAT.empty
    }

    // The command's result is admitted as one VFS transaction once it has ended,
    // completed or in error. A direct reservation that never reached
    // create.before expires with its call.
    // Entries finish sequentially: each import can advance the binding's
    // revision, and an error must leave later admissions untouched.
    await ctx.tool.hook(HOOK.executeAfter, async (event) => {
      const toolKey = toolKeyOf(event)
      for (const [token, d] of directShell) {
        if (d.toolKey === toolKey) directShell.delete(token)
      }
      const ended = [...admittedShell].filter(([, a]) => a.session === event.sessionID && a.toolKey === toolKey)
      let note: string = FORMAT.empty
      await sequentially(ended, async ([token, admitted]) => { note += await finishShell(token, admitted, event.sessionID, true) })
      if (note && event.status === STATUS.completed) event.result = { ...event.result, content: appendText(event.result.content, note) }
    })

    // A call whose execute.after never arrives ends with its session: an idle
    // session has no call in flight (its delta is still imported), a deleted one
    // has no binding left to import into. With no tool output left to carry
    // it, what the import reverted reaches the session as a notice.
    releaseShellSession = async (sessionID, importDelta) => {
      for (const [token, d] of directShell) {
        if (d.toolKey.startsWith(`${sessionID}${FORMAT.colon}`)) directShell.delete(token)
      }
      const ended = [...admittedShell].filter(([, admitted]) => admitted.session === sessionID)
      let note: string = FORMAT.empty
      await sequentially(ended, async ([token, admitted]) => { note += await finishShell(token, admitted, sessionID, importDelta) })
      if (note) await ctx.session.synthetic({ sessionID, text: note.trim() })
    }

    async function spawnCoordination(verb: string[], request: Record<string, unknown>): Promise<DispatchResponse> {
      const proc = Bun.spawn([TAKT_AI, ...verb, IPC.flag_workspace, workspace, IPC.flag_request, JSON.stringify(request)], {
        detached:true, stdin: RUNTIME.ignore, stdout: RUNTIME.pipe, stderr: RUNTIME.pipe, cwd: workspace,
      })
      const [out, err, code] = await ipcOutput(proc, verb.join(FORMAT.space))
      if (code !== 0) throw new Error(`${verb.join(FORMAT.space)}${FORMAT.space}${asString(request.action, ANSWER_ERROR.unknown)}${FORMAT.colonSpace}${err || out}`)
      if (err.trim()) console.error(`${LOG.prefix}${verb.join(FORMAT.space)}${FORMAT.space}${asString(request.action, ANSWER_ERROR.unknown)}`, err.trim())
      const parsed: unknown = JSON.parse(out)
      if (isRecord(parsed) && parsed.ok === false) {
        const refusal = decodeAnswer(Refusal, parsed, verb.join(FORMAT.space))
        throw new VFSRefusal(refusal.error, refusal)
      }
      return parseCoordinationResponse(parsed, verb, request.action)
    }
    // dispatchAction admits and drives ordinary crew work through the execution history.
    // A declaration, so the hooks registered earlier in setup can reach it.
    async function dispatchAction(request: Record<string, unknown>): Promise<DispatchResponse> {
      const action = asString(request.action, ANSWER_ERROR.unknown)
      const session = asString(request.session, FORMAT.empty)
      const event = asString(request.event, FORMAT.empty)
      const agent = asString(request.agent, OBS.harness)
      let result: DispatchResponse
      try {
        result = await spawnCoordination([IPC.cmd_dispatch], request)
      } catch (e) {
        throw refused(REASON.dispatch_refused, agent, session, e instanceof Error ? e : new Error(String(e)), event)
      }
      // Only a unit transition carries the slots held and the states it moved
      // between; other actions report none rather than an invented value.
      const transition: Record<string, unknown> = result !== null && isRecord(result) ? result : {}
      observe(OBS.event_dispatch, OBS.plane_orchestration, agent, session, {
        decision: action, dispatch_id: event, reason_code: REASON.dispatch_completed,
        ...(isNumber(transition.in_flight) ? { parallelism: transition.in_flight } : {}),
      }, event)
      const noTransition = isString(transition.from_state) && transition.from_state === transition.to_state
      if ([IPC.action_launch, IPC.action_finish].includes(action) && !noTransition) {
        observe(OBS.event_unit_lifecycle, OBS.plane_orchestration, agent, session, {
          transition: action, from_state: asString(transition.from_state, FORMAT.empty), to_state: asString(transition.to_state, FORMAT.empty), specialist: agent, reason_code: REASON.dispatch_completed,
        }, event)
      }
      return result
    }
    // stopChild interrupts a child and reports whether it still exists, so a
    // session removed behind the plugin's back is not mistaken for a live turn.
    async function stopChild(id: string): Promise<boolean> {
      const signal = AbortSignal.any([abort.signal, hostWaits.signal, AbortSignal.timeout(IPC_TIMEOUT_MS)])
      try {
        await ctx.session.get({ sessionID: id }, { signal })
        await ctx.session.interrupt({ sessionID: id }, { signal })
        // An interrupt request is not proof that a lane stopped.
        await ctx.session.wait({ sessionID: id }, { signal })
        return true
      } catch (error) {
        if (notFound(error)) return false
        throw error
      }
    }
    // createChildSession and promptChild spin up and seed the interlocutor
    // switch's lent session.
    async function createChildSession(opts: Parameters<typeof ctx.session.create>[0]): Promise<string> {
      const created = await ctx.session.create(opts)
      return created.id
    }
    async function promptChild(sessionID: string, text: string): Promise<void> {
      await ctx.session.prompt({ sessionID, text }, { signal:AbortSignal.any([abort.signal,AbortSignal.timeout(IPC_TIMEOUT_MS)]) })
    }
    // returnInterface hands the core's notice of the returned interface to the
    // root orchestrator, which holds the interface again; the lent session gets
    // nothing back.
    async function returnInterface(root: string, ret: InterlocutorReturn): Promise<void> {
      await ctx.session.synthetic({ sessionID: root, text: ret.notice })
    }
    await ctx.tool.hook(HOOK.executeAfter, async (event) => {
      const key = `${event.sessionID}${FORMAT.colon}${event.id}`
      const started = toolStartedAt.get(key)
      toolStartedAt.delete(key)
      const invocation = invocations.get(key)
      const root = invocation?.root ?? event.sessionID
      invocations.delete(key)
      const innerCalls = event.tool === SCRIPT_TOOL && event.status === STATUS.completed ? completedCalls(event.result.metadata) : 0
      // The unit's recovery budget counts distinct call_id of its work_unit_id
      // (PR-OBS-PRG-2); an orchestrator call belongs to no unit.
      observe(OBS.event_tool_activity, OBS.plane_platform, event.agent ?? OBS.harness, root, {
        platform: PLATFORM.name, tool: event.tool, phase: PLUGIN_VALUE.afterPhase, call_id: key,
        outcome: asString(event.status, STATUS.completed),
        ...(started === undefined ? {} : { duration_ms: Date.now() - started }),
        ...(innerCalls === 0 ? {} : { inner_calls: innerCalls }),
      }, invocation?.unit)
      // A deny rule fails the call with the rule's bare "Permission denied"; the
      // refusal names the role, the denied scope and how to continue. A denial
      // that carries a reason was worded, and observed, where a hook took it.
      if (event.status !== STATUS.error) return
      const blocked = blockedBy(event.error.error)
      if (!blocked || blocked.reason !== undefined) return
      const message = renderPrompt(TEXT_ID.refusal.permission_denied, { agent: event.agent, action: blocked.permission, scope: blocked.resources.join(FORMAT.commaSpace) || PERMISSION.any })
      event.error = refused(REASON.permission_denied, event.agent, root, new ToolError({ message, error: event.error.error, metadata: event.error.metadata }))
    })

    // admissionRequest is the `prepare` request admitting one subagent call as a delegation.
    function admissionRequest(a: { delegation: string; root: string; unit: string; specialist: string; caller: string; input: Record<string, unknown>; model?: string; previous?: string }): Request {
      const { input } = a
      return { action: IPC.action_prepare, event: a.unit, dispatch: a.delegation, session: a.root,
        agent: a.specialist, caller: a.caller, owner: INSTANCE,
        ...(isString(input.sessionID) && input.sessionID ? { child: input.sessionID } : {}),
        ...(input.author_keys === undefined ? {} : { author_keys: input.author_keys }),
        ...(a.model ? { model: a.model } : {}), ...(a.previous ? { previous_model: a.previous } : {}),
        ...(isString(input.seat_reason) && input.seat_reason ? { seat_reason: input.seat_reason } : {}),
        ...(isString(input.rationale) && input.rationale ? { rationale: input.rationale } : {}),
        ...(input.seat_substitute === true ? { substitute: true } : {}) }
    }
    // unsettledNotice tells a refused admission which delegations still hold
    // capacity: own-root units can be ended with dispatch_abandon, while
    // foreign-root units belong to their owning root's orchestrator.
    const unsettledNotice = (held: Delegation[], root: string) => {
      const own = held.filter(d => d.root === root)
        .map(d => renderPrompt(TEXT_ID.refusal.unsettled_item, { dispatch: d.dispatch, unit: d.unit, session: d.child ?? d.caller, attempt: d.attempt })).join(FORMAT.commaSpace)
      const foreign = held.filter(d => d.root !== root)
        .map(d => renderPrompt(TEXT_ID.refusal.unsettled_foreign_item, { dispatch: d.dispatch, root: d.root, unit: d.unit, session: d.child ?? d.caller, attempt: d.attempt })).join(FORMAT.commaSpace)
      return (own ? renderPrompt(TEXT_ID.refusal.unsettled_delegations, { named: own }) : FORMAT.empty)
        + (foreign ? renderPrompt(TEXT_ID.refusal.unsettled_foreign_delegations, { named: foreign }) : FORMAT.empty)
    }

    // effectiveModel is the model a native launch would run before any override,
    // matching native create/follow-up semantics: the same agent retains its
    // child's model; switching agents uses its configuration if present.
    async function effectiveModel(input: Record<string, unknown>, specialist: string, caller: string, configured: string | undefined) {
      if (!isString(input.sessionID) || !input.sessionID) return configured ?? modelName((await ctx.session.get({ sessionID: caller })).model)
      const existing = await ctx.session.get({ sessionID: input.sessionID })
      return (existing.agent === specialist ? undefined : configured) ?? modelName(existing.model)
    }

    await ctx.tool.hook(HOOK.executeBefore, async (event) => {
      if (event.tool !== TOOL_NAMES.subagent) return
      await reconcileStoredDelegations()
      const root = await rootSession(event.sessionID)
      const input = isRecord(event.input) ? event.input : {}
      // The delegation's description names the work unit it executes: a planned
      // unit by its committed identity, and a retry by the same name again. The
      // host call identity tells a transport repetition apart from a retry.
      const unit = asString(input.description, FORMAT.empty)
      const specialist = asString(input.agent, FORMAT.empty)
      if (!unit.trim()) throw refused(REASON.missing_unit, specialist, root, new Error(renderPrompt(TEXT_ID.refusal.missing_unit)))
      if (!specialist) throw refused(REASON.missing_specialist, FORMAT.empty, root, new Error(renderPrompt(TEXT_ID.refusal.missing_specialist)), unit)
      const delegation = `${event.sessionID}${FORMAT.colon}${event.id}`
      try {
        const configured = modelName((await ctx.agent.get({ agentID: specialist })).data.model)
        const previous = await effectiveModel(input, specialist, event.sessionID, configured)
        const model = modelName(input.model) ?? previous
        const request = admissionRequest({ delegation, root, unit, specialist, caller: event.sessionID, input, model, previous })
        const prepare = async (): Promise<DispatchResponse> => {
          try { return await dispatchAction(request) }
          catch (error) {
            // PR-CRW-13: an unproven model restores the seat only with the user's approval.
            if (error instanceof VFSRefusal && error.response.error_code === ERROR_CODES.seat_unproven_model && request.user_confirmed !== true) {
              await confirmWithUser(CONFIRM.seat_restore, specialist, { model: model ?? FORMAT.empty, reason: asString(input.seat_reason, FORMAT.empty), substitute: String(input.seat_substitute === true) }, event)
              request.user_confirmed = true
              return prepare()
            }
            throw error
          }
        }
        const prepared = await repairOperation(prepare, approval => dispatchAction({ ...request, repair:approval }), event)
        if (!prepared || !isRecord(prepared)) throw new Error(renderPrompt(TEXT_ID.refusal.prepare_no_disposition, { delegation }))
        if (responseObject(prepared,PROCESS_LABEL.dispatchPrepare).launchable !== true) throw new Error(renderPrompt(TEXT_ID.refusal.already_prepared, { delegation }))
      } catch (error) {
        const cause = error instanceof Error ? error : new Error(String(error))
        const held = await unsettledExecutions().catch(() => [])
        if (held.length) cause.message += unsettledNotice(held, root)
        throw refused(cause instanceof VFSRefusal && cause.response.error_code === ERROR_CODES.missing_claim ? ERROR_CODES.missing_claim : REASON.admission_denied, specialist, root, cause, unit)
      }
    })

    async function observeLaunch(dispatch: string, launch: Launch) {
      const d = await execution(dispatch)
      if (d && !d.settled) await reconcileDelegation(d, launch)
    }

    await ctx.tool.hook(HOOK.executeAfter, async (event) => {
      if (event.tool !== TOOL_NAMES.subagent) return
      const dispatch = `${event.sessionID}${FORMAT.colon}${event.id}`
      const child = event.status === STATUS.completed ? event.result.metadata?.sessionID : undefined
      await observeLaunch(dispatch, { state: event.status, ...(isString(child) && child ? { child } : {}) })
        .catch(error => console.error(LOG.launchObservation, dispatch, error))
        .finally(notifyDelegationActivity)
    })

    // Idle triggers a fresh check of the exact launch and its native jobs.
    async function onChildIdle(child: string) {
      const d = await executionFor(child)
      if (!d) return
      await reconcileStoredDelegations()
    }

    async function onJobEnded() {
      const active = (await unsettledExecutions()).filter(d => Boolean(d.child))
      if (active.length) await sequentially(active, reconcileSafely)
    }

    async function adoptChild(session: string, agent: string, invocation?: Pick<Delegation,"dispatch"|"attempt">): Promise<Delegation | undefined> {
      if (invocation) return delegationOf(await dispatchAction({ action: IPC.action_attach_child, dispatch: invocation.dispatch, attempt: invocation.attempt, child: session, agent }))
      const current = await executionFor(session, agent)
      if (current) return delegationOf(await dispatchAction({ action: IPC.action_attach_child, dispatch: current.dispatch, child: session, agent }))
      const info = await ctx.session.get({ sessionID: session })
      if (!info.parentID) return undefined
      return delegationOf(await dispatchAction({ action: IPC.action_attach_child, child: session, agent,
        session: await rootSession(info.parentID), event: info.title ?? FORMAT.empty,
        caller: info.parentID, created_at: info.time?.created }))
    }

    // guardsPath reports whether a native read or edit still needs the path guard:
    // the orchestrator's own sensitive read is already asking the user. Its edit
    // still runs the guard: claimed paths stay off-limits, and a sensitive one
    // comes back as a refusal that tightenPath turns into the user's call.
    function guardsPath(event: PermissionEvaluation): boolean {
      if (event.action !== TOOL_NAMES.read && event.action !== TOOL_NAMES.edit) return false
      if (event.effect === PERMISSION.deny || !event.resources.some(resource => resource.length > 0)) return false
      return !(event.action === TOOL_NAMES.read && event.effect === PERMISSION.ask && event.agent === ORCHESTRATOR_ID)
    }
    // tightenPath applies the path guard's refusal: the orchestrator's sensitive
    // read or edit goes to the user (or stays allowed when autonomous), anything else is denied.
    function tightenPath(event: PermissionEvaluation, error: unknown) {
      const reason = error instanceof Error ? error.message : String(error)
      if (event.agent === ORCHESTRATOR_ID && error instanceof VFSRefusal && error.response.error_code === ERROR_CODES.sensitive_path) {
        if (isAutonomousApprovals()) return
        event.effect = PERMISSION.ask
        event.message = reason
        return
      }
      // A core refusal was observed where the core answered it, and its reason
      // already names its own continuation; a guard that could not answer denies too.
      event.effect = PERMISSION.deny
      event.message = reason
      if (!(error instanceof VFSRefusal)) refused(REASON.path_guard_unavailable, event.agent ?? FORMAT.empty, event.sessionID, new Error(reason))
    }
    // Sensitive paths are denied for both reads and edits; native edits also
    // stay off VFS-claimed paths and VFS authors. Only ever tightens a decision.
    // Only the orchestrator may ask the user to approve a sensitive read or edit.
    await ctx.permission.hook(HOOK.evaluate, async (event) => {
      if (!guardsPath(event)) return
      const caller = event.source ? { sessionID: event.sessionID, agent: event.agent, id: event.source.id, messageID: event.source.messageID } : event
      try { await takt(VFS_COMMANDS.pathGuard, caller, { action: event.action, resources: event.resources }) }
      catch (error) { tightenPath(event, error) }
    })

    // Before delegation, surface prior-root ownership and autonomous mode
    // guidance. The context read introduces no startup gate.
    await ctx.session.hook(HOOK.context, async (event) => {
      if (event.agent !== ORCHESTRATOR_ID) return
      if (isAutonomousApprovals()) {
        event.system.push({ type: PART.text, text: renderPrompt(TEXT_ID.context.execution_mode_autonomous) })
      }
      const root = await rootSession(event.sessionID).catch(error => { console.error(LOG.rootContext, error); return event.sessionID })
      const claims = await takt(VFS_COMMANDS.claims, event).then(r => r.claims, () => undefined)
      if (claims !== undefined) {
        const prior = claims.filter(claim => claim.root_session_id !== root)
        if (prior.length) event.system.push({ type: PART.text, text: renderPrompt(TEXT_ID.context.prior_claims, { claims: JSON.stringify(prior) }) })
      }
    })

    // OpenCode reports provider usage on session.usage.updated. Keep only numeric
    // accounting fields; message text, prompts and tool output never cross into
    // Takt telemetry. Event IDs prevent duplicate delivery from counting twice.
    const observedUsageEvents = new Set<string>()
    // observeModelUsage records one usage event against who ran in its session.
    async function observeModelUsage(event: OpenCodeEvent) {
      if (event.type !== EVENT.sessionUsageUpdated) return
      if (observedUsageEvents.has(event.id)) return
      observedUsageEvents.add(event.id)
      const { sessionID, cost, tokens } = event.data
      // Usage belongs to the delegation that session runs; a root session's own
      // usage is the harness's.
      const delegation = await executionFor(sessionID).catch(error => { observedUsageEvents.delete(event.id); throw error })
      const attributes = {
        usage_event_id: event.id,
        input_tokens: tokens.input, output_tokens: tokens.output,
        reasoning_tokens: tokens.reasoning, cache_read_tokens: tokens.cache.read,
        cache_write_tokens: tokens.cache.write, cost_usd: cost,
      }
      observe(OBS.event_model_usage, OBS.plane_platform, delegation?.agent ?? OBS.harness, sessionID,
        attributes, delegation?.unit ?? FORMAT.empty)
    }

    let eventsRunning = false
    let disposed = false
    // inactivity fires once per silence of the open host stream; the next host event arms it again.
    let inactivity: ReturnType<typeof setTimeout> | undefined
    const stopInactivity = () => { clearTimeout(inactivity); inactivity = undefined }
    const armInactivity = () => {
      stopInactivity()
      inactivity = setTimeout(() => { if (eventsRunning) void observeStream(OBS.stream_inactive) }, STREAM_INACTIVITY_MS)
      inactivity.unref?.()
    }
    // confirmWithUser asks the user through OpenCode's own permission flow and
    // throws on a refusal, or when the plugin stopped while the user decided.
    // The model never supplies the acceptance.
    async function confirmWithUser(action: string, resource: string, metadata: Record<string, string>, c: { sessionID: string; agent: string; messageID: string; id: string }) {
      await ctx.permission.assert({ sessionID: c.sessionID, agent: c.agent, action: `${CONFIRMATION_PREFIX}${action}`, resources: [resource], metadata,
        source: { type: PART.tool, messageID: c.messageID, id: c.id } })
      abort.signal.throwIfAborted()
    }
    function dispatchHostEvent(event: OpenCodeEvent) {
      if (event.type === EVENT.sessionToolProgress) {
        const { sessionID, id, metadata } = event.data
        const child = metadata.sessionID
        if (isString(child) && child) {
          void observeLaunch(`${sessionID}${FORMAT.colon}${id}`, { state: LAUNCH.open, child })
            .catch(error => console.error(LOG.launchProgress, id, error))
            .finally(notifyDelegationActivity)
        }
      } else if (event.type === EVENT.sessionCreated) {
        void onSessionCreated(event.data.sessionID, event.data.agent).catch(error => console.error(LOG.sessionCreated, error))
      } else if (event.type === EVENT.sessionIdle) {
        const session = event.data.sessionID
        void (async () => {
          // The captured shell delta is imported before the child's finish
          // can cancel its pending shell preparation.
          await releaseShellSession(session, true)
          await onChildIdle(session)
        })().catch(error => console.error(LOG.sessionIdle, error)).finally(notifyDelegationActivity)
      } else if (event.type === EVENT.sessionDeleted) {
        void onSessionDeleted(event.data.sessionID).catch(error => console.error(LOG.sessionDeleted, error)).finally(notifyDelegationActivity)
      } else if (event.type === EVENT.jobUpdated && event.data.info.status !== STATUS.running) {
        void onJobEnded().catch(error => console.error(LOG.jobReconciliation, error)).finally(notifyDelegationActivity)
      }
    }

    function startEvents() {
      if (eventsRunning || disposed) return
      eventsRunning = true
      let failed = false
      armInactivity()
      void (async () => {
        for await (const event of ctx.event.subscribe({ signal: abort.signal })) {
          armInactivity()
          void observeModelUsage(event).catch(error => console.error(LOG.usageContext, error))
          dispatchHostEvent(event)
        }
      })().catch(error => { failed = true; console.error(LOG.streamDisconnected, error) }).finally(() => {
        eventsRunning = false
        stopInactivity()
        hostWaits.abort(); hostWaits = new AbortController()
        // The plugin's own disposal is closure, a stream error a disconnection,
        // and a stream that just ended EOF: three distinct observations (PR-OBS-BUS-6).
        let cause = OBS.stream_eof
        if (disposed) cause = OBS.stream_closed
        else if (failed) cause = OBS.stream_disconnected
        void streamLost(cause)
      })
    }
    // STREAM_READ_ATTEMPTS bounds how often a stream-loss report rereads what is
    // in flight before it gives up: a transient read failure must not drop the
    // unmonitored record of known work.
    const STREAM_READ_ATTEMPTS = 3
    async function reread<T>(read: () => Promise<T>, attempt = 1): Promise<T> {
      try {
        return await read()
      } catch (error) {
        if (attempt >= STREAM_READ_ATTEMPTS) throw error
        return reread(read, attempt + 1)
      }
    }
    // observeStream records the host stream's state once per execution this instance
    // watches (PR-OBS-BUS-5/6) and returns what it read in flight, or nothing when
    // the read failed. The observation proves nothing about the agent.
    async function observeStream(state: string) {
      try {
        const current = await reread(inFlight)
        for (const d of current.executions.filter(d => d.mine)) observe(OBS.event_stream_liveness, OBS.plane_platform, d.agent, d.root, { stream: HOST_EVENT_STREAM, state }, d.unit, d.attempt)
        return current
      } catch (error) { console.error(LOG.streamState, error); return undefined }
    }
    // recordLostCapture marks unmonitored, neither completed nor failed, each
    // execution this instance watches and each direct activity this instance
    // captures or whose capturing instance is gone. The core ignores a repeat.
    async function recordLostCapture(current: Awaited<ReturnType<typeof inFlight>>) {
      await Promise.all(current.executions.filter(d => d.mine).map(d =>
        dispatchAction({ action: IPC.action_unmonitored, session: d.root, event: d.unit, dispatch: d.dispatch })
          .catch(error => console.error(LOG.unmonitoredExecution, d.dispatch, error))))
      await markActivitiesUnmonitored(current.activities.filter(a => (a.own || a.orphaned) && !a.unmonitored))
    }
    // streamLost reports the loss of the host event stream for what this
    // instance watches. Telemetry loss proves nothing about the agent.
    async function streamLost(state: string) {
      const current = await observeStream(state)
      if (current) await recordLostCapture(current)
    }
    startEvents()

    // onSessionCreated learns a child as soon as the host creates it, so one
    // that ends before its first turn still ends its delegation.
    async function onSessionCreated(sessionID: string, agent: string | undefined) {
      if (agent) await adoptChild(sessionID, agent).catch(error => console.error(LOG.childAdoption, sessionID, error))
    }

    // A deletion may remove a caller or child; reconcile before cleanup. A temporary
    // interlocutor that died without handing off or being explicitly aborted is
    // reported by the harness itself, so the stack never points at a session
    // that no longer exists.
    async function onSessionDeleted(sessionID: string) {
      await releaseShellSession(sessionID, false).catch(error => console.error(LOG.shellRelease, error))
      await reconcileStoredDelegations()
      // The core decides from its history whether the session held a root.
      await dispatchAction({ action: IPC.action_session_deleted, child: sessionID })
        .then(reply => {
          if (reply !== null && isInterlocutorReturn(reply) && reply.root) return returnInterface(reply.root, reply)
        })
        .catch(error => console.error(LOG.sessionDeletedAction, error))
    }

    await ctx.tool.transform((editor) => {
      const subagent = editor.get(TOOL_NAMES.subagent)
      if (subagent) {
        // Native tools use Effect schemas; plugin tools may use plain JSON Schema.
        // Extend the native declaration without replacing its execution.
        let schema: ToolInput
        if (typeof subagent.input === TYPE.function) {
          if (!Schema.isSchema(subagent.input)) throw new Error(SHAPE_ERROR.subagentInput)
          const document = Schema.toJsonSchemaDocument(subagent.input)
          schema = { ...document.schema, $defs: document.definitions }
        } else {
          schema = toolInput(subagent.input)
        }
        editor.update(TOOL_NAMES.subagent, (tool) => {
          tool.input = { ...schema, properties: {
            ...toolInput(schema.properties),
            ...(NATIVE_INPUT.sessionID in toolInput(schema.properties) ? { sessionID: { ...toolInput(toolInput(schema.properties).sessionID), description: SUBAGENT_SESSION_DESCRIPTION } } : {}),
            model: { ...toolInput(toolInput(schema.properties).model), description: paramDesc(TOOL_NAMES.subagent, NATIVE_INPUT.model) },
            author_keys: { type: TYPE.array, items: { type: TYPE.string }, minItems: 1, uniqueItems: true,
              description: paramDesc(TOOL_NAMES.subagent, TEXT_ID.param.author_keys) },
            seat_reason: { type: TYPE.string, description: paramDesc(TOOL_NAMES.subagent, TEXT_ID.param.seat_reason) },
            seat_substitute: { type: TYPE.boolean, description: paramDesc(TOOL_NAMES.subagent, TEXT_ID.param.seat_substitute) },
            rationale: { type: TYPE.string, description: paramDesc(TOOL_NAMES.subagent, TEXT_ID.param.rationale, { max_rationale: MAX_RATIONALE }) },
          } }
        })
      }
      // dispatch is (name, description, action, input) for the ordinary crew
      // dispatch tools below: each is the orchestrator's own declaration, never
      // a specialist's, so every one requires the calling session to be the
      // root interlocutor.
      // after runs once the history accepted the request, with the root session it named.
      const dispatch = <S extends Schema.Codec<object, unknown>>(name: string, description: string, action: string, input: S, fields: (args: S["Type"]) => Record<string, unknown>) =>
        editor.add({
          name, description, input,
          async execute(args: S["Type"], c) {
            const session = await rootSession(c.sessionID)
            if (c.sessionID !== session) throw denial(TEXT_ID.refusal.root_orchestrator_only, c, { operation: name })
            const result = await governed(c, { action, session, ...fields(args) })
            return { content: JSON.stringify(result) }
          },
        })

      dispatch(TOOL_NAMES.dispatch_commit, toolDesc(TOOL_NAMES.dispatch_commit),
        IPC.action_commit,
        Schema.Struct({
          version: str(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.version)),
          base_version: Schema.optionalKey(str(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.base_version))),
          plan: Schema.optionalKey(Schema.mutable(Schema.Array(Schema.Struct({
            unit: str(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.plan_unit)), contract: str(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.plan_contract)),
            prerequisites: Schema.optionalKey(strings(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.plan_prerequisites))),
          }))).annotate({ description: paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.plan) })),
          qa_round: Schema.optionalKey(Schema.Struct({
            objective: str(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.qa_round_objective)),
            units: Strings.check(Schema.isMinLength(1), Schema.isUnique()).annotate({ description: paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.qa_round_units) }),
          })),
          withdraw: Schema.optionalKey(strings(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.withdraw))),
          rationale: Schema.optionalKey(str(paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.rationale, { max_rationale: MAX_RATIONALE }))),
          origin: Schema.optionalKey(Schema.Literals([HISTORY.user, HISTORY.orchestrator]).annotate({ description: paramDesc(TOOL_NAMES.dispatch_commit, TEXT_ID.param.origin) })),
        }),
        (args) => ({
          version: args.version,
          ...(args.rationale ? { rationale: args.rationale } : {}),
          ...(args.origin ? { origin: args.origin } : {}),
          ...(args.qa_round ? { qa_round: args.qa_round } : {}),
          ...(args.base_version ? { base_version: args.base_version } : {}),
          ...(args.plan ? { plan: args.plan.map(item => ({ unit: item.unit, contract: item.contract, prerequisites: item.prerequisites ?? [] })) } : {}),
          ...(args.withdraw?.length ? { withdrawals: args.withdraw } : {}),
        }))

      editor.add({
        name: TOOL_NAMES.dispatch_status,
        description: toolDesc(TOOL_NAMES.dispatch_status),
        input: Schema.Struct({}),
        async execute(_args, c) {
          const session = await rootSession(c.sessionID)
          if (c.sessionID !== session) throw denial(TEXT_ID.refusal.root_orchestrator_only, c, { operation: TOOL_NAMES.dispatch_status })
          const result = await dispatchAction({ action: IPC.action_plan_status, session })
          return { content: JSON.stringify(result) }
        },
      })

      editor.add({
        name: TOOL_NAMES.dispatch_inputs,
        description: toolDesc(TOOL_NAMES.dispatch_inputs),
        input: Schema.Struct({
          work_unit_id: str(paramDesc(TOOL_NAMES.dispatch_inputs, TEXT_ID.param.work_unit_id)),
          result_ids: Schema.optionalKey(ints(paramDesc(TOOL_NAMES.dispatch_inputs, TEXT_ID.param.result_ids))),
          units: Schema.optionalKey(strings(paramDesc(TOOL_NAMES.dispatch_inputs, TEXT_ID.param.units))),
        }),
        async execute(args, c) {
          const session = await rootSession(c.sessionID)
          if (c.sessionID !== session) throw denial(TEXT_ID.refusal.root_orchestrator_only, c, { operation: TOOL_NAMES.dispatch_inputs })
          const unit = args.work_unit_id.trim()
          const units = (args.units ?? []).map(u => u.trim()).filter(Boolean)
          if (!unit) throw denial(TEXT_ID.refusal.inputs_missing_unit, c)
          const declared = decodeAnswer(DeclaredInputs, await governed(c, { action: IPC.action_inputs, session, event: unit, result_ids: args.result_ids, units }), PROCESS_LABEL.dispatchInputs)
          return { content: declaredInputs(unit, declared.inputs, declared.undelivered ?? []) }
        },
      })

      editor.add({ name: TOOL_NAMES.claim_list, description: toolDesc(TOOL_NAMES.claim_list), input: Schema.Struct({}), async execute(_args, c) {
        return { content: JSON.stringify(await takt(VFS_COMMANDS.claims, c)) }
      } })
      // The target instance is named once and serves as both the binding agent
      // and the catalog specialist, exactly as the launched subagent binds.
      editor.add({ name: TOOL_NAMES.claim_assign, description: toolDesc(TOOL_NAMES.claim_assign), input: Schema.Struct({
        work_unit_id: str(paramDesc(TOOL_NAMES.claim_assign, TEXT_ID.param.work_unit_id)),
        agent: str(paramDesc(TOOL_NAMES.claim_assign, TEXT_ID.param.agent)),
        scope: strings(paramDesc(TOOL_NAMES.claim_assign, TEXT_ID.param.scope)),
        author_key: Schema.optionalKey(str(paramDesc(TOOL_NAMES.claim_assign, TEXT_ID.param.author_key))),
        reads: Schema.optionalKey(strings(paramDesc(TOOL_NAMES.claim_assign, TEXT_ID.param.reads))),
      }), async execute(args, c) {
        const unit = args.work_unit_id.trim()
        return { content: JSON.stringify(await takt(VFS_COMMANDS.assign, c, { work_unit_id: unit, agent_id: args.agent, specialist: args.agent, scope: args.scope, reads: args.reads, author_key: args.author_key })) }
      } })
      editor.add({ name: TOOL_NAMES.claim_release, description: toolDesc(TOOL_NAMES.claim_release), input: Schema.Struct({ key: str(paramDesc(TOOL_NAMES.claim_release, TEXT_ID.param.key)) }), async execute(args, c) {
        // The core decides under its lock: staged work and a claim whose unit
        // is still running are refused there, each naming its exit.
        const released = await takt(VFS_COMMANDS.release, c, { key: args.key })
        return { content: JSON.stringify(released) }
      } })

      dispatch(TOOL_NAMES.dispatch_activity_start, toolDesc(TOOL_NAMES.dispatch_activity_start), IPC.action_activity_start, Schema.Struct({ activity_id: str(paramDesc(TOOL_NAMES.dispatch_activity_start, TEXT_ID.param.activity_id)) }), (args) => ({ activity_id: args.activity_id, owner: INSTANCE }))
      dispatch(TOOL_NAMES.dispatch_activity_finish, toolDesc(TOOL_NAMES.dispatch_activity_finish), IPC.action_activity_finish, Schema.Struct({ activity_id: str(paramDesc(TOOL_NAMES.dispatch_activity_finish, TEXT_ID.param.activity_id)), outcome: Schema.Literals([HISTORY.completed, HISTORY.failed, HISTORY.interrupted]).annotate({ description: paramDesc(TOOL_NAMES.dispatch_activity_finish, TEXT_ID.param.outcome) }) }), (args) => ({ activity_id: args.activity_id, outcome: args.outcome }))

      dispatch(TOOL_NAMES.dispatch_declare_recovery, toolDesc(TOOL_NAMES.dispatch_declare_recovery),
        IPC.action_recovery,
        Schema.Struct({
          objective: str(paramDesc(TOOL_NAMES.dispatch_declare_recovery, TEXT_ID.param.objective)),
          result: str(paramDesc(TOOL_NAMES.dispatch_declare_recovery, TEXT_ID.param.result)),
          scope: strings(paramDesc(TOOL_NAMES.dispatch_declare_recovery, TEXT_ID.param.scope)),
          actions: num(paramDesc(TOOL_NAMES.dispatch_declare_recovery, TEXT_ID.param.actions)),
          attempts: num(paramDesc(TOOL_NAMES.dispatch_declare_recovery, TEXT_ID.param.attempts)),
        }),
        /** Copies the recovery declaration, using its objective as the history event's work unit. */
        (args) => ({ ...args, event: args.objective }))

      dispatch(TOOL_NAMES.dispatch_close_recovery, toolDesc(TOOL_NAMES.dispatch_close_recovery),
        IPC.action_recovered,
        Schema.Struct({
          objective: str(paramDesc(TOOL_NAMES.dispatch_close_recovery, TEXT_ID.param.objective)),
          evidence: str(paramDesc(TOOL_NAMES.dispatch_close_recovery, TEXT_ID.param.evidence)),
          demonstrated: bool(paramDesc(TOOL_NAMES.dispatch_close_recovery, TEXT_ID.param.demonstrated)),
        }),
        /** Maps the recovery result to history fields, using the objective as the work unit and demonstrated as pass. */
        (args) => ({ event: args.objective, objective: args.objective, evidence: args.evidence, pass: args.demonstrated }))

      dispatch(TOOL_NAMES.dispatch_restore, toolDesc(TOOL_NAMES.dispatch_restore),
        IPC.action_restore,
        Schema.Struct({
          objective: str(paramDesc(TOOL_NAMES.dispatch_restore, TEXT_ID.param.objective)),
        }),
        (args) => ({ objective: args.objective }))

      // A limit exception is the user's decision: the harness asks them itself and
      // records it only on their agreement (PR-HAR-22).
      editor.add({
        name: TOOL_NAMES.dispatch_exception,
        description: toolDesc(TOOL_NAMES.dispatch_exception),
        input: Schema.Struct({
          bound: Schema.Literals(EXCEPTION_BOUNDS).annotate({ description: paramDesc(TOOL_NAMES.dispatch_exception, TEXT_ID.param.bound) }),
          objective: Schema.optionalKey(str(paramDesc(TOOL_NAMES.dispatch_exception, TEXT_ID.param.objective))),
          allowance: num(paramDesc(TOOL_NAMES.dispatch_exception, TEXT_ID.param.allowance)),
          evidence: str(paramDesc(TOOL_NAMES.dispatch_exception, TEXT_ID.param.evidence)),
        }),
        async execute(args, c) {
          const session = await rootSession(c.sessionID)
          if (c.sessionID !== session) throw denial(TEXT_ID.refusal.root_orchestrator_only, c, { operation: TOOL_NAMES.dispatch_exception })
          const { bound, objective, allowance, evidence } = args
          // The user is asked only about an exception that will be accepted.
          await dispatchAction({ action: IPC.action_validate_exception, session, bound, objective })
          await confirmWithUser(TOOL_NAMES.dispatch_exception, bound, { bound, objective: objective ?? FORMAT.empty, allowance: String(allowance), evidence }, c)
          const result = await governed(c, { action: IPC.action_exception, session, bound, objective, allowance })
          return { content: JSON.stringify(result) }
        },
      })

      dispatch(TOOL_NAMES.dispatch_contest, toolDesc(TOOL_NAMES.dispatch_contest),
        IPC.action_contest,
        Schema.Struct({
          event: str(paramDesc(TOOL_NAMES.dispatch_contest, TEXT_ID.param.event)),
          attempt: Schema.optionalKey(str(paramDesc(TOOL_NAMES.dispatch_contest, TEXT_ID.param.attempt))),
        }),
        (args) => ({ event: args.event, attempt: args.attempt ?? FORMAT.empty }))

      editor.add({
        name: TOOL_NAMES.dispatch_abandon,
        description: toolDesc(TOOL_NAMES.dispatch_abandon),
        input: Schema.Struct({ unit: str(paramDesc(TOOL_NAMES.dispatch_abandon, TEXT_ID.param.unit)) }),
        async execute(args, c) {
          const session = await rootSession(c.sessionID)
          if (c.sessionID !== session) throw denial(TEXT_ID.refusal.root_orchestrator_only, c, { operation: TOOL_NAMES.dispatch_abandon })
          const unit = args.unit
          const d = delegationOf(await dispatchAction({ action: IPC.action_execution, session, event: unit }))
          if (!d) throw new Error(ANSWER_ERROR.omittedDelegation)
          if (d.settled) return { content: renderPrompt(TEXT_ID.directive.dispatch_abandon_already_returned, { dispatch: d.dispatch }) }
          // From here on a retry of this unit is never a candidate, including
          // across consent, late association or another simultaneous abandon.
          const pending = await requestCancellation(d, c)
          if (!pending || pending.settled) {
            return { content: renderPrompt(TEXT_ID.directive.dispatch_abandon_ok, { unit: d.unit, dispatch: d.dispatch }) }
          }
          const { ended, reason } = await completeAbandonment(pending, c.signal)
          if (ended?.settled) {
            return { content: renderPrompt(TEXT_ID.directive.dispatch_abandon_ok, { unit: d.unit, dispatch: d.dispatch }) }
          }
          return { content: renderPrompt(TEXT_ID.directive.dispatch_abandon_pending, {
            unit: d.unit, dispatch: d.dispatch, session: ended?.child ?? renderPrompt(TEXT_ID.directive.dispatch_abandon_no_session),
            reason, bound: EXCEPTION_BOUNDS[0],
          }) }
        },
      })

      // dispatch_switch cannot ride the dispatch() factory above unmodified: it
      // creates the temporary interlocutor's own session around the call to
      // Go, and fields() only ever contributes a plain object into that one
      // call. It repeats dispatch()'s own root-only guard instead (IR-19). No
      // agent holds an abort: the user's /takt-abort command and the harness
      // originate one (IR-24).
      //
      // The user's decision is the harness's to obtain, not the model's word
      // (IR-20, IR-24): each transition asks through the permission service
      // before anything changes. The confirmation actions are named apart from
      // the tools, so no tool grant in the agent's rules answers them.
      editor.add({
        name: TOOL_NAMES.dispatch_switch,
        description: toolDesc(TOOL_NAMES.dispatch_switch),
        input: Schema.Struct({
          target_agent: str(paramDesc(TOOL_NAMES.dispatch_switch, TEXT_ID.param.target_agent)),
          objective: str(paramDesc(TOOL_NAMES.dispatch_switch, TEXT_ID.param.objective)),
          requirements: ints(paramDesc(TOOL_NAMES.dispatch_switch, TEXT_ID.param.requirements)),
          client: str(paramDesc(TOOL_NAMES.dispatch_switch, TEXT_ID.param.client)),
        }),
        async execute(args, c) {
          const session = await rootSession(c.sessionID)
          if (c.sessionID !== session) throw denial(TEXT_ID.refusal.root_orchestrator_only, c, { operation: TOOL_NAMES.dispatch_switch })
          const { target_agent: targetAgent, objective, client, requirements: requestedRequirements } = args
          // A switch that would be refused is returned to the agent before the user is asked.
          await dispatchAction({ action: IPC.action_validate_switch, session, agent: targetAgent, requirements: requestedRequirements })
          await confirmWithUser(CONFIRM.interlocutor_switch, targetAgent, { target_agent: targetAgent, objective, requirements: entryRefs(requestedRequirements), client }, c)
          const requirements = requestedRequirements.length
            ? renderPrompt(TEXT_ID.interlocutor.switch_requirements_some, { entries: entryRefs(requestedRequirements), read_tool: MEMORY_TOOLS.read })
            : renderPrompt(TEXT_ID.interlocutor.switch_requirements_none)
          const text = renderPrompt(TEXT_ID.interlocutor.switch_opening, { objective, requirements, client })
          const child = await createChildSession({
            title: renderUIText(TEXT_ID.vfs.switch_session_title, { agent: targetAgent }),
            agent: targetAgent,
            metadata: { takt_switch: session },
          })
          let result: DispatchResponse
          try {
            result = await governed(c, { action: IPC.action_switch, session, child, agent: targetAgent, requirements: requestedRequirements })
          } catch (error) {
            // The switch never registered, so the child is stopped rather than
            // left dangling unprompted.
            await stopChild(child)
            throw error
          }
          try {
            await promptChild(child, text)
          } catch (error) {
            // The switch is recorded, so the failed child is aborted to clear the holder.
            await dispatchAction({ action: IPC.action_abort_switch, session, child, evidence: renderPrompt(TEXT_ID.interlocutor.abort_evidence_prompt_failed), origin: HISTORY.harness })
              .catch(abortError => console.error(LOG.abortSwitch, abortError))
            await stopChild(child).catch(() => undefined)
            throw error
          }
          return { content: JSON.stringify(result) }
        },
      })
      editor.add({
        name: TOOL_NAMES.dispatch_handoff,
        description: toolDesc(TOOL_NAMES.dispatch_handoff),
        input: Schema.Struct({
          result: Schema.Literals([IPC.handoff_standard, IPC.handoff_early_handoff, IPC.handoff_tech_fault, IPC.handoff_outraged]).annotate({ description: paramDesc(TOOL_NAMES.dispatch_handoff, TEXT_ID.param.result) }),
          additional_context: str(paramDesc(TOOL_NAMES.dispatch_handoff, TEXT_ID.param.additional_context)),
          extra_artifacts: strings(paramDesc(TOOL_NAMES.dispatch_handoff, TEXT_ID.param.extra_artifacts)),
          result_ids: ints(paramDesc(TOOL_NAMES.dispatch_handoff, TEXT_ID.param.result_ids)),
        }),
        // Not built on dispatch(): the caller here is the temporary holder,
        // never the root, so dispatch()'s root-only guard does not apply.
        async execute(args, c) {
          const session = await rootSession(c.sessionID)
          const { result, additional_context: additionalContext, extra_artifacts: extraArtifacts, result_ids: resultIDs } = args
          // A handoff that would be refused is returned to the holder before the user is asked.
          await dispatchAction({ action: IPC.action_validate_handoff, session, child: c.sessionID, result, extra_artifacts: extraArtifacts, result_ids: resultIDs })
          await confirmWithUser(CONFIRM.interlocutor_handoff, c.agent, { result, additional_context: additionalContext, extra_artifacts: extraArtifacts.join(FORMAT.commaSpace), result_ids: resultIDs.join(FORMAT.commaSpace) }, c)
          // A refused handoff throws here, and its reason is all the holder
          // receives: it corrects and retries.
          const envelope = await governed(c, {
            action: IPC.action_handoff, session, child: c.sessionID, agent: c.agent,
            result, additional_context: additionalContext, extra_artifacts: extraArtifacts, result_ids: resultIDs,
          })
          if (envelope === null || !isInterlocutorReturn(envelope)) throw new Error(ANSWER_ERROR.noEnvelope)
          await returnInterface(session, envelope)
          // The holder has no further active work; its turn ends once this call returns.
          const holder = c.sessionID
          setTimeout(() => void stopChild(holder).catch(() => undefined), 0)
          return { content: FORMAT.empty }
        },
      })

      // The recorded journal and execution history are read from their stores
      // without the workspace lock; neither holds file content.
      editor.add({
        name: TOOL_NAMES.vfs_inspect,
        description: toolDesc(TOOL_NAMES.vfs_inspect),
        input: Schema.Struct({
          source: Schema.Literals([IPC.vfs_cmd_journal, IPC.vfs_cmd_history]).annotate({ description: paramDesc(TOOL_NAMES.vfs_inspect, TEXT_ID.param.source) }),
          session: Schema.optionalKey(str(paramDesc(TOOL_NAMES.vfs_inspect, TEXT_ID.param.session))),
          unit: Schema.optionalKey(str(paramDesc(TOOL_NAMES.vfs_inspect, TEXT_ID.param.unit))),
          after: Schema.optionalKey(Schema.Int.check(Schema.isGreaterThanOrEqualTo(-1)).annotate({ description: paramDesc(TOOL_NAMES.vfs_inspect, TEXT_ID.param.after) })),
          limit: Schema.optionalKey(Schema.Int.check(Schema.isBetween({ minimum: 1, maximum: INSPECT_PAGE_LIMIT })).annotate({ description: paramDesc(TOOL_NAMES.vfs_inspect, TEXT_ID.param.limit, { max_limit: String(INSPECT_PAGE_LIMIT) }) })),
        }),
        async execute({ source, session, unit, after, limit }) {
          const flags = [
            ...session ? [IPC.flag_session, session] : [],
            ...unit ? [IPC.flag_unit, unit] : [],
            ...after !== undefined ? [IPC.flag_after, String(after)] : [],
            ...limit !== undefined ? [IPC.flag_limit, String(limit)] : [],
          ]
          const proc = Bun.spawn([TAKT_AI, IPC.cmd_vfs, source, IPC.flag_workspace, workspace, ...flags], {
            detached: true, stdin: RUNTIME.ignore, stdout: RUNTIME.pipe, stderr: RUNTIME.pipe, cwd: workspace,
          })
          const [out, err, code] = await ipcOutput(proc, `${IPC.cmd_vfs}${FORMAT.space}${source}`)
          if (code !== 0) throw new Error(`${ANSWER_ERROR.binary}${IPC.cmd_vfs}${FORMAT.space}${source}${PROCESS_ERROR.exited}${code}${FORMAT.colonSpace}${err || out}`)
          return { content: out }
        },
      })
      editor.add({
        name: TOOL_NAMES.vfs_bind,
        description: toolDesc(TOOL_NAMES.vfs_bind),
        input: Schema.Struct({
          scope: strings(paramDesc(TOOL_NAMES.vfs_bind, TEXT_ID.param.scope)),
          // Undescribed because no agent needs it: a verifier that names an author gets the
          // refusal that says why it cannot bind, and an author may only name its own binding.
          author_key: Schema.optionalKey(Schema.String),
        }),
        async execute({ scope, author_key }, c) {
          if (author_key !== undefined && !VFS_AUTHORS.includes(c.agent)) throw denial(TEXT_ID.refusal.vfs_bind_verifier, c)
          const who = { ...await callerBlock(c), work_unit_id: await delegatedUnit(c.sessionID) }
          const consumed = (await executionFor(c.sessionID, c.agent))?.inputs ?? []
          const res = await taktUnlocked(VFS_COMMANDS.bind, { ...who, scope, ...authorKey(author_key) })
          return { content: renderPrompt(TEXT_ID.directive.vfs_bind_ok, {
            agent: c.agent,
            scope: JSON.stringify(scope),
            unit: who.work_unit_id,
            attempt: res.attempt_id,
            invariants: entryRefs(consumed) || renderPrompt(TEXT_ID.directive.vfs_bind_invariants_none),
            version: res.invariants_version,
            key: res.key,
          }) }
        },
      })
      editor.add({
        name: TOOL_NAMES.vfs_write,
        description: toolDesc(TOOL_NAMES.vfs_write),
        input: Schema.Struct({
          path: str(),
          content: str(paramDesc(TOOL_NAMES.vfs_write, TEXT_ID.param.content)),
          author_key: Schema.optionalKey(str(paramDesc(TOOL_NAMES.vfs_write, TEXT_ID.param.author_key))),
        }),
        async execute({ path, content, author_key }, c) {
          const res = await takt(VFS_COMMANDS.op, c, { call_id: randomUUID(), action: IPC.op_create, path, content, ...authorKey(author_key) })
          return { content: renderPrompt(TEXT_ID.directive.vfs_write_ok, { path, revision: String(res.revision), delta_hash: String(res.delta_hash) }) }
        },
      })
      editor.add({
        name: TOOL_NAMES.vfs_read,
        description: toolDesc(TOOL_NAMES.vfs_read),
        input: Schema.Struct({ path: str(paramDesc(TOOL_NAMES.vfs_read, TEXT_ID.param.path)), author_key: Schema.optionalKey(str(paramDesc(TOOL_NAMES.vfs_read, TEXT_ID.param.author_key))) }),
        async execute({ path, author_key }, c) {
          const res = await takt(VFS_COMMANDS.op, c, { call_id: randomUUID(), action: IPC.op_read, path, ...authorKey(author_key) })
          // The verdict covers the state of the last read. Files read under an
          // earlier state may be outdated, so the read that moved it names them.
          const note = res.outdated_paths.length > 0
            ? renderPrompt(TEXT_ID.directive.vfs_read_outdated, { paths: res.outdated_paths.join(FORMAT.commaSpace) })
            : FORMAT.empty
          // A staged file exists nowhere else for the reader to open, so the host
          // must hand it over whole instead of cutting it at its tool-output cap.
          return { content: `${note}${res.content}`, metadata: { truncated: false } }
        },
      })
      editor.add({
        name: TOOL_NAMES.vfs_delete,
        description: toolDesc(TOOL_NAMES.vfs_delete),
        input: Schema.Struct({
          path: str(),
          author_key: Schema.optionalKey(str(paramDesc(TOOL_NAMES.vfs_delete, TEXT_ID.param.author_key))),
        }),
        async execute({ path, author_key }, c) {
          const res = await takt(VFS_COMMANDS.op, c, { call_id: randomUUID(), action: IPC.op_delete, path, ...authorKey(author_key) })
          return { content: renderPrompt(TEXT_ID.directive.vfs_delete_ok, { path, revision: String(res.revision), delta_hash: String(res.delta_hash) }) }
        },
      })
      editor.add({
        name: TOOL_NAMES.vfs_discard,
        description: toolDesc(TOOL_NAMES.vfs_discard),
        input: Schema.Struct({
          author_key: str(paramDesc(TOOL_NAMES.vfs_discard, TEXT_ID.param.author_key)),
        }),
        async execute({ author_key }, c) {
          await takt(VFS_COMMANDS.discard, c, { author_key })
          return { content: renderPrompt(TEXT_ID.directive.vfs_discard_ok) }
        },
      })
      editor.add({
        name: TOOL_NAMES.vfs_verify,
        description: toolDesc(TOOL_NAMES.vfs_verify),
        input: Schema.Struct({
          author_key: str(paramDesc(TOOL_NAMES.vfs_verify, TEXT_ID.param.author_key)),
          pass: bool(paramDesc(TOOL_NAMES.vfs_verify, TEXT_ID.param.pass)),
          finding: Schema.optionalKey(str(paramDesc(TOOL_NAMES.vfs_verify, TEXT_ID.param.finding))),
        }),
        async execute({ author_key, pass, finding = FORMAT.empty }, c) {
          // The core judges through the caller's gate over this author, at the
          // state that gate last read.
          await takt(VFS_COMMANDS.verify, c, { call_id: randomUUID(), author_key, pass, finding })
          return { content: pass ? renderPrompt(TEXT_ID.directive.vfs_verify_passed) : renderPrompt(TEXT_ID.directive.vfs_verify_rejected, { finding }) }
        },
      })
      editor.add({
        name: TOOL_NAMES.vfs_consolidate,
        description: toolDesc(TOOL_NAMES.vfs_consolidate),
        input: Schema.Struct({
          author_key: str(paramDesc(TOOL_NAMES.vfs_consolidate, TEXT_ID.param.author_key)),
          checkpoint: Schema.optionalKey(str(paramDesc(TOOL_NAMES.vfs_consolidate, TEXT_ID.param.checkpoint))),
        }),
        async execute({ author_key, checkpoint }, c) {
          // consolidate asks the core, passing the user's acceptance when given.
          const consolidate = (accepted: Request = {}) => takt(VFS_COMMANDS.consolidate, c, {
            author_key, checkpoint, ...accepted,
          })
          try {
            try {
              await consolidate()
            } catch (error) {
              if (!(error instanceof VFSRefusal) || error.response.error_code !== ERROR_CODES.failing_verdict) throw error
              const { revision, delta_hash: hash } = error.response
              if (!isNumber(revision) || !isString(hash)) throw new Error(`${error.message}${ANSWER_ERROR.stagedStateOmitted}`, { cause: error })
              // The core's refusal lists every failing finding; the user sees them.
              await confirmWithUser(CONFIRM.vfs_consolidate_failing, author_key, { author_key, findings: error.message }, c)
              // The acceptance covers exactly the staged state the refusal named.
              await consolidate({ accept_failing: true, accepted_revision: revision, accepted_hash: hash })
            }
          } catch (error) {
            if (error instanceof VFSRefusal && (error.response.error_code === ERROR_CODES.base_changed || error.response.error_code === ERROR_CODES.recovery_required))
              error.message += renderPrompt(TEXT_ID.refusal.consolidate_base_changed)
            throw error
          }
          return { content: renderPrompt(TEXT_ID.directive.vfs_consolidate_ok) }
        },
      })
      editor.add({
        name: TOOL_NAMES.deliver_result,
        description: toolDesc(TOOL_NAMES.deliver_result, { record_tool: MEMORY_TOOLS.record }),
        input: Schema.Struct({
          result_ids: ints(paramDesc(TOOL_NAMES.deliver_result, TEXT_ID.param.result_ids)).check(Schema.isMinLength(1)),
          blocker: Schema.optionalKey(bool(paramDesc(TOOL_NAMES.deliver_result, TEXT_ID.param.blocker))),
        }),
        async execute({ result_ids: resultIDs, blocker = false }, c) {
          // Only the session a running delegation runs in delivers for it: an
          // earlier attempt's session of the same unit never credits this one.
          const call=c.id ? invocations.get(`${c.sessionID}${FORMAT.colon}${c.id}`) : undefined
          const running = await adoptChild(c.sessionID, c.agent,call)
          const count = resultIDs.length
          if (!running) {
            await governed(c, { action: IPC.action_validate_results, session: c.sessionID, agent: c.agent, result_ids: resultIDs })
            // A delegated session that runs no delegation has nobody to deliver
            // to; a top-level session (an interlocutor) hands off its results itself.
            if ((await ctx.session.get({ sessionID: c.sessionID })).parentID) {
              throw denial(TEXT_ID.refusal.deliver_result_no_delegation, c)
            }
            return { content: renderPrompt(TEXT_ID.directive.deliver_result_lent_interface, { count: String(count) }) }
          }
          await governed(c, { action: IPC.action_deliver, child: c.sessionID, agent: c.agent, dispatch:call?.dispatch ?? running.dispatch,attempt:call?.attempt ?? running.attempt,result_ids: resultIDs, blocker })
          return { content: renderPrompt(TEXT_ID.directive.deliver_result_ok, { count: String(count) }) }
        },
      })
      // Keep OpenCode's native readers as the execution path. The VFS reserves
      // their exact read scope across the complete native call; it never
      // reconstructs their output or transports file contents through IPC.
      for (const item of editor.list()) {
        const name = item.id
        if (![TOOL_NAMES.read, TOOL_NAMES.grep, TOOL_NAMES.glob].includes(name) && !/codegraph/i.test(name)) continue
        editor.update(name, (tool) => {
          const native = tool.execute
          tool.execute = async (value, c) => {
            if (!VFS_AUTHORS.includes(c.agent)) return native(value,c)
            const args = toolInput(value)
            const pathValue = nativeReadPath(args)
            // Reconciliation finds a reservation only by the host's own call id.
            if (!isString(c.id) || !c.id) throw denial(TEXT_ID.refusal.native_read_no_call_id, c, { tool: name })
            const callID = c.id
            await takt(VFS_COMMANDS.inspectionStart, c, {
              call_id: callID, tool: name, path: /codegraph/i.test(name) ? FORMAT.empty : pathValue,
            })
            let result: Awaited<ReturnType<typeof native>> | undefined
            let failure: unknown
            try { result = await native(value,c) } catch (error) { failure = error }
            try { await takt(VFS_COMMANDS.inspectionEnd, c, { call_id: callID }) }
            catch (error) {
              if (failure !== undefined) throw new AggregateError([failure,error], TOOL_ERROR.inspectionRelease, { cause: error })
              throw error
            }
            if (failure !== undefined) throw failure
            if (result === undefined) throw new Error(`${name}${TOOL_ERROR.noResult}`)
            return result
          }
        })
      }
    })

    // bindAuthor adopts the claim the harness assigned. It returns what an agent
    // needs to bind itself when adoption was refused, and nothing when it succeeded.
    async function bindAuthor(event: Caller, scope: string[]): Promise<string> {
      try { await takt(VFS_COMMANDS.bind, event, { scope }) }
      catch (error) { return renderPrompt(TEXT_ID.context.author_bind_failed, { error: error instanceof Error ? error.message : String(error) }) }
      return FORMAT.empty
    }
    const removeVFS = (event: SessionContext) => { for (const name of VFS_TOOL_NAMES) delete event.tools?.[name] }
    // adoptDelegation learns the delegation first, so nothing the context does
    // later keeps it from its delegation; a substitute holds the seat without
    // its identity.
    async function adoptDelegation(event: SessionContext): Promise<Delegation | undefined> {
      const delegation = await adoptChild(event.sessionID, event.agent)
      if (delegation?.identity?.length) event.system = withoutIdentity(event.system, delegation.identity)
      return delegation
    }
    // allowedVFSTools are the VFS tools the agent's own permission rules allow explicitly.
    async function allowedVFSTools(agentID: string): Promise<string[]> {
      const rules = (await ctx.agent.get({ agentID })).data.permissions
      return VFS_TOOL_NAMES.filter(name => allowsExplicitly(rules, name))
    }
    // grantClaim gives the agent the VFS tools it is allowed, with the notice of what it owns.
    async function grantClaim(event: SessionContext, claim: OwnershipClaim, allowed: string[], unit: string) {
      for (const name of VFS_TOOL_NAMES) if (!allowed.includes(name)) delete event.tools?.[name]
      if (claim.author_key) {
        // A gate arrives bound: adopting each preassigned gate and naming the
        // author's files is the delivery of the assignment, never the verifier's task.
        delete event.tools?.vfs_bind
        const { gates } = await takt(VFS_COMMANDS.adoptGates, event)
        event.system.push({ type: PART.text, text: gateNotice(unit, allowed, gates) })
        return
      }
      // An author arrives bound too: the harness adopts the claim it assigned,
      // so the agent never echoes a scope the harness already holds. A refused
      // adoption leaves vfs_bind to the agent, with the reason.
      const unbound = claim.pending && allowed.includes(TOOL_NAMES.vfs_bind) ? await bindAuthor(event, claim.scope) : FORMAT.empty
      if (!unbound) delete event.tools?.vfs_bind
      event.system.push({ type: PART.text, text: authorNotice(unit, claim.scope, claim.reads ?? [], allowed, unbound) })
    }
    // Delegated VFS context is granted per exact agent instance and only while
    // its exact root/unit/identity claim remains pending or active. Permission
    // rules are read from that instance; no role defaults are inferred here.
    await ctx.session.hook(HOOK.context, async (event) => {
      if (!event.sessionID || !event.agent) return
      try {
        const info = await ctx.session.get({ sessionID: event.sessionID })
        if (!info.parentID) return
        const delegation = await adoptDelegation(event)
        const allowed = await allowedVFSTools(event.agent)
        const root = await rootSession(event.sessionID)
        const unit = await delegatedUnit(event.sessionID)
        if (delegation?.inputs) event.system.push({ type: PART.text, text: invariantsNotice(unit, delegation.inputs, delegation.undelivered) })
        if (delegation && deliversArtifact(event.agent)) event.system.push({ type: PART.text, text: renderPrompt(TEXT_ID.context.deliver_result_reminder, { unit }) })
        const claim = (await findClaims(event, root, unit, event.agent, [CLAIM_STATE.pending, CLAIM_STATE.active]))[0]
        if (!claim || allowed.length === 0) { removeVFS(event); return }
        await grantClaim(event, claim, allowed, unit)
      } catch (error) { console.error(LOG.delegatedContext,error); removeVFS(event) }
    })

    // Renew this instance's lease now and on every interval. Each later renewal
    // also reconciles what this instance owns or what an expired owner left
    // behind. Pending cancellations also resume at startup without a new turn.
    const renewLease = () => dispatchAction({ action: IPC.action_lease, owner: INSTANCE })
    const leaseTimer = setInterval(() => renewLease().then(reconcileStoredDelegations)
      .catch(error => console.error(LOG.leaseRenewal, error)), LEASE_RENEW_INTERVAL_MS)
    // The renewal never keeps the host process alive on its own.
    leaseTimer.unref?.()
    void renewLease().then(async () => {
      await sequentially((await unsettledExecutions()).filter(d => d.cancelling), reconcileSafely)
    }).catch(error => console.error(LOG.leaseRenewal, error))
    return () => { clearInterval(leaseTimer); stopInactivity(); disposed = true; abort.abort() }
  },
})
