// Takt plugin helpers — managed by takt-ai; edits are overwritten on sync.
// Deployed beside the plugins it serves, in a directory OpenCode does not load as a plugin.

// Generic separators and formats.
export const FORMAT = {
  empty: "", space: " ", newline: "\n", paragraph: "\n\n", comma: ",", commaSpace: ", ", semicolonSpace: "; ",
  colon: ":", colonSpace: ": ", dash: "-", bar: "|", arrow: "->", dotSpaced: " · ", ellipsis: "…", hash: "#", slash: "/",
} as const
// Type names: JavaScript typeof results and JSON Schema types.
export const TYPE = { string: "string", number: "number", boolean: "boolean", object: "object", function: "function", array: "array" } as const
// Runtime tokens: Bun.spawn stdio modes, the signal that ends a spawned process and the AbortSignal event.
export const RUNTIME = { pipe: "pipe", ignore: "ignore", kill: "SIGKILL", abort: "abort" } as const
// OpenCode plugin hooks: a tool call's execute.before and execute.after, a shell's create.before, the
// permission service's evaluate and the session's context.
export const HOOK = {
  executeBefore: "execute.before", executeAfter: "execute.after", createBefore: "create.before", evaluate: "evaluate", context: "context",
} as const
// OpenCode bus events.
export const EVENT = {
  sessionCreated: "session.created", sessionIdle: "session.idle", sessionDeleted: "session.deleted",
  sessionToolProgress: "session.tool.progress", sessionUsageUpdated: "session.usage.updated", jobUpdated: "experimental.job.updated",
} as const
// OpenCode message roles.
export const ROLE = { assistant: "assistant" } as const
// OpenCode part types; "tool" is also the permission source type of a tool call.
export const PART = { text: "text", tool: "tool" } as const
// OpenCode tool, part and job statuses.
export const STATUS = { streaming: "streaming", running: "running", completed: "completed", error: "error" } as const
// OpenCode permission effects and the rule wildcard.
export const PERMISSION = { allow: "allow", deny: "deny", ask: "ask", any: "*" } as const
// OpenCode SDK error tags.
export const ERROR_TAG = { sessionNotFound: "SessionNotFoundError" } as const
// Input fields of OpenCode's native tools that the plugins read or extend.
export const NATIVE_INPUT = { filePath: "filePath", path: "path", directory: "directory", sessionID: "sessionID", model: "model" } as const
// The host platform's name in observed attributes.
export const PLATFORM = { name: "opencode" } as const
// OpenCode TUI keymap modes.
export const KEYMAP = { global: "global" } as const
// OpenCode TUI route types.
export const ROUTE = { session: "session", home: "home", plugin: "plugin" } as const
// OpenCode TUI slots.
export const SLOT = { app: "app", sidebarFooter: "sidebar.footer" } as const
// OpenCode TUI toast variants.
export const TOAST = { error: STATUS.error, warning: "warning", success: "success" } as const
// Decisions recorded on an observed dispatch event.
export const DECISION = { refused: "refused" } as const

// Labels of the template tables, named in their missing-template errors.
export const TEMPLATE = { prompt: "prompt", uiText: "UI text" } as const
// Missing-template errors.
export const TEMPLATE_ERROR = { missing: "missing Takt ", template: " template: ", missingVariable: "missing variable ", forTakt: " for Takt " } as const
// Labels of spawned processes and of the answers they print, named in their errors.
export const PROCESS_LABEL = {
  ipc: "IPC", telemetry: "telemetry", codegraph: "CodeGraph preparation", memoryStart: "memory start", dagStatus: "dag status",
  dispatchAbort: "dispatch abort", dispatchExecutions: "dispatch executions", dispatchPrepare: "dispatch prepare", dispatchInputs: "dispatch inputs",
} as const
// Errors of a spawned process.
export const PROCESS_ERROR = { pipe: " pipe", telemetryDeadline: "telemetry exceeded its deadline", exit: "exit ", exited: " exited " } as const
// Errors of a value that breaks its expected shape.
export const SHAPE_ERROR = {
  stringMap: " must be a string map", stringArray: " must be a string array", unreadable: " was not readable",
  memoryToolNames: "memory tool names must be strings", memoryWireNames: "memory wire names must be strings",
  toolInput: "tool input must be an object", subagentInput: "subagent input is not a schema",
} as const
// Errors of a takt-ai answer; binary prefixes the answering command, and malformedItem precedes the
// item it names, such as malformedExecution.
export const ANSWER_ERROR = {
  binary: "takt-ai ", malformedResponse: " returned a malformed response: ", nonObject: " returned a non-object response",
  malformedItem: " returned a malformed ", malformedExecution: "execution", unexpectedShape: " returned an unexpected response shape", unknown: "unknown",
  omittedDelegation: "takt-ai dispatch execution response omitted the delegation", noEnvelope: "dispatch_handoff: the core returned no envelope",
  stagedStateOmitted: "; the refusal omitted the staged state it refused",
} as const
// Errors of a tool call.
export const TOOL_ERROR = { noResult: " returned no result", inspectionRelease: "native inspection and reservation release failed" } as const
// Errors of the session tree.
export const SESSION_ERROR = { session: "session ", parentCycle: " has a parent cycle" } as const
// Errors of the memory service start.
export const MEMORY_ERROR = { unexpectedStart: "memory start printed an unexpected result: ", noWorkspaceKey: "no workspace key" } as const
// Errors of a DAG snapshot and of its layout.
export const DAG_ERROR = {
  snapshot: "invalid DAG snapshot JSON", duplicateActivity: "duplicate or empty activity identity", duplicateNode: "duplicate node identity",
  edge: "edge ", edgeArrow: " -> ", unknownNode: " names an unknown node", cycle: "prerequisite cycle",
  noLane: "invalid DAG layout: a link has no lane", edgeUnknownNode: "invalid DAG layout: edge names unknown node ",
  edgeNoLinks: "invalid DAG layout: an edge with no links", unit: "invalid DAG layout: unit ", noPlace: " has no place",
  emptyPath: "invalid DAG layout: empty edge path",
} as const
// Diagnostic labels of console logs; prefix opens a composed one.
export const LOG = {
  prefix: "Takt ", observability: "Takt observability unavailable",
  codegraph: "Takt CodeGraph preparation unavailable; protection hooks remain active",
  unmonitoredActivity: "Takt unmonitored activity unrecorded", unmonitoredExecution: "Takt unmonitored execution unrecorded",
  inspectionReconciliation: "Takt native inspection reconciliation", delegationReconciliation: "Takt native delegation reconciliation",
  cancellationAwaitsLaunch: "Takt cancellation awaits native launch evidence", lostCapture: "Takt lost capture reconciliation",
  orphanedActivity: "Takt orphaned activity reconciliation", jobReconciliation: "Takt native job reconciliation",
  launchObservation: "Takt native launch observation", launchProgress: "Takt native launch progress",
  rootContext: "Takt root context unavailable", usageContext: "Takt usage context unavailable",
  sessionCreated: "Takt session created", sessionIdle: "Takt session idle", sessionDeleted: "Takt session deleted",
  sessionDeletedAction: "Takt session_deleted", streamDisconnected: "Takt event stream disconnected",
  streamState: "Takt stream state unreported", childAdoption: "Takt child adoption", shellRelease: "Takt shell release",
  abortSwitch: "Takt interlocutor abort_switch", delegatedContext: "Takt delegated VFS context", leaseRenewal: "Takt lease renewal",
} as const

// isString and isNumber narrow by a TYPE name; TypeScript narrows a typeof comparison only against a literal.
export const isString = (value: unknown): value is string => typeof value === TYPE.string
export const isNumber = (value: unknown): value is number => typeof value === TYPE.number
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === TYPE.object && value !== null && !Array.isArray(value)
}
export function requireStringRecord(value: unknown, label: string): Record<string, string> {
  if (!isRecord(value)) throw new Error(`${label}${SHAPE_ERROR.stringMap}`)
  const record: Record<string, string> = {}
  for (const [key, item] of Object.entries(value)) {
    if (!isString(item)) throw new Error(`${label}${SHAPE_ERROR.stringMap}`)
    record[key] = item
  }
  return record
}
export function requireStrings(value: unknown, label: string): string[] {
  if (!Array.isArray(value)) throw new Error(`${label}${SHAPE_ERROR.stringArray}`)
  return value.map((item: unknown) => {
    if (!isString(item)) throw new Error(`${label}${SHAPE_ERROR.stringArray}`)
    return item
  })
}
export function renderTemplate(table: Record<string, string>, label: string, id: string, vars: Record<string, string> = {}): string {
  const template = table[id]
  if (template === undefined) throw new Error(`${TEMPLATE_ERROR.missing}${label}${TEMPLATE_ERROR.template}${id}`)
  return template.replace(/\{\{([a-z0-9_]+)\}\}/g, (_, key: string) => {
    if (!(key in vars)) throw new Error(`${TEMPLATE_ERROR.missingVariable}${key}${TEMPLATE_ERROR.forTakt}${label}${FORMAT.space}${id}`)
    return vars[key]
  })
}
function readableStream(value: unknown, label: string): BodyInit {
  if (isString(value) || value instanceof ReadableStream) return value
  throw new Error(`${label}${SHAPE_ERROR.unreadable}`)
}

// IPC_TIMEOUT_MS is the transport deadline of a short host or IPC call. It never
// bounds a human decision.
export const IPC_TIMEOUT_MS = 60_000

// Deadline is how long a spawned process may run and what its expiry says.
export type Deadline = { ms: number; message: () => string }

// drainProcess drains both pipes of proc together, so neither blocks on
// backpressure, and returns stdout, stderr and the exit code. Past the deadline
// it terminates the process this call created and rejects with its message.
export async function drainProcess(proc: ReturnType<typeof Bun.spawn>, label: string, deadline?: Deadline): Promise<[string, string, number]> {
  const output = Promise.all([new Response(readableStream(proc.stdout, `${label}${PROCESS_ERROR.pipe}`)).text(), new Response(readableStream(proc.stderr, `${label}${PROCESS_ERROR.pipe}`)).text(), proc.exited])
  if (!deadline) return output
  let timer: ReturnType<typeof setTimeout> | undefined
  try {
    return await Promise.race([output, new Promise<never>((_, reject) => {
      timer = setTimeout(() => {
        try { process.kill(-proc.pid, RUNTIME.kill) }
        catch { try { proc.kill(RUNTIME.kill) } catch { /* Already exited. */ } }
        reject(new Error(deadline.message()))
      }, deadline.ms)
    })])
  } finally { if (timer !== undefined) clearTimeout(timer) }
}

// observeEvent hands one content-free envelope to `takt-ai obs ingest` once the
// calling hook has returned. Observability is a side channel: its failure never
// changes the outcome of what it observes. ipc is the calling plugin's injected IPC vocabulary.
export function observeEvent(binary: string, ipc: Record<string, string>, workspace: string, eventClass: string, source: string, agent: string, sessionID: string, attributes: Record<string, unknown>, workUnitID: string = FORMAT.empty, attemptID: string = FORMAT.empty) {
  const envelope = { session_id: sessionID, work_unit_id: workUnitID, attempt_id: attemptID, agent, source, event_class: eventClass, attributes }
  setTimeout(() => { void (async () => {
    try {
      const proc = Bun.spawn([binary, ipc.cmd_obs, ipc.obs_cmd_ingest, ipc.flag_workspace, workspace], {
        detached: true, stdin: RUNTIME.pipe, stdout: RUNTIME.pipe, stderr: RUNTIME.pipe, cwd: workspace,
      })
      proc.stdin.write(JSON.stringify(envelope))
      proc.stdin.end()
      await drainProcess(proc, PROCESS_LABEL.telemetry, { ms: IPC_TIMEOUT_MS, message: () => PROCESS_ERROR.telemetryDeadline })
    } catch (error) {
      console.error(LOG.observability, error)
    }
  })() }, 0)
}

// recordRefusal observes a governed refusal as a dispatch decision, then returns
// it unchanged: refusals are the signal of whether conduct and controls agree.
// ipc and obs are the calling plugin's injected IPC and observability vocabularies.
export function recordRefusal<E extends Error>(binary: string, ipc: Record<string, string>, obs: Record<string, string>, workspace: string, reasonCode: string, agent: string, sessionID: string, error: E, workUnitID: string = FORMAT.empty): E {
  observeEvent(binary, ipc, workspace, obs.event_dispatch, obs.plane_orchestration, agent || obs.harness, sessionID, {
    decision: DECISION.refused, specialist: agent, reason_code: reasonCode, dispatch_id: workUnitID,
  }, workUnitID)
  return error
}
