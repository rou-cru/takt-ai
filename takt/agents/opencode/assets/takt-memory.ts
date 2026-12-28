// Takt memory — managed by takt-ai; edits are overwritten on sync.
// Before each crew memory call this plugin vets the call, asks the user where required, and tells the
// memory service who is calling. After a call the host rejected for its arguments, it tells the caller
// where the tool's contract is. It registers no tools; the model reaches the service as MCP tools.
import { randomUUID } from "node:crypto"
import { Plugin } from "@opencode/plugin"
import { Error as ToolError } from "@opencode/plugin/promise/tool"
import {
  drainProcess, FORMAT, HOOK, isRecord, isString, MEMORY_ERROR, PART, PROCESS_ERROR, PROCESS_LABEL, recordRefusal, renderTemplate,
  requireStringRecord, requireStrings, RUNTIME, SESSION_ERROR, SHAPE_ERROR, STATUS, TEMPLATE,
} from "./takt-lib/shared.ts"

// Prompt and UI text IDs this plugin renders, grouped by prefix.
const TEXT_ID = {
  directive: { contractPointer: "directive.memory_contract_pointer" },
  refusal: {
    serviceUnavailable: "refusal.memory.service_unavailable",
    serviceUnavailableDelegated: "refusal.memory.service_unavailable_delegated",
    httpError: "refusal.memory.http_error",
    serviceRefused: "refusal.memory.service_refused", globalTierWorkspaceContent: "refusal.memory.global_tier_workspace_content",
    nonCrewAgent: "refusal.memory.non_crew_agent",
  },
  memory: { userOrderQuestion: "memory.confirm.user_order_question" },
} as const
// Reason codes of the refusals this plugin records.
const REASON = { globalTierWorkspaceContent: "global_tier_workspace_content", nonCrewAgent: "non_crew_agent", bindRefused: "bind_refused" } as const

type WireNames = { tool_prefix: string; record: string; bind: string; admin_path: string }
function wireNames(value: unknown): WireNames {
  if (!isRecord(value) || !isString(value.tool_prefix) || !isString(value.record) ||
      !isString(value.bind) || !isString(value.admin_path)) {
    throw new Error(SHAPE_ERROR.memoryWireNames)
  }
  return { tool_prefix: value.tool_prefix, record: value.record, bind: value.bind, admin_path: value.admin_path }
}

const TAKT_AI = "__TAKT_AI_BINARY__"
// The catalog instances, rendered from the catalog; only they may use memory.
const CREW_ROSTER: string[] = requireStrings("__TAKT_CREW_ROSTER__", "crew roster")
// Prompt templates owned by this plugin, rendered from takt/prompts/assets/*.yaml.
const PROMPTS: Record<string, string> = requireStringRecord("__TAKT_PROMPTS__", "prompts")
// Human-facing UI copy owned by this plugin, rendered from takt/agents/opencode/plugin_ui.yaml.
const UI_TEXTS: Record<string, string> = requireStringRecord("__TAKT_UI_TEXTS__", "UI texts")
const renderPrompt = (id: string, vars: Record<string, string> = {}) => renderTemplate(PROMPTS, TEMPLATE.prompt, id, vars)
const renderUIText = (id: string, vars: Record<string, string> = {}) => renderTemplate(UI_TEXTS, TEMPLATE.uiText, id, vars)

// Wire names of the memory service, rendered from the Go constants that define them.
const WIRE: WireNames = wireNames("__TAKT_MEMORY_WIRE__")
const TOOL_PREFIX = WIRE.tool_prefix
const RECORD_TOOL = `${TOOL_PREFIX}${WIRE.record}`
// The memory service protocol (endpoint base, HTTP method and headers, JSON-RPC version and tool-call method,
// markdown code fence), rendered from memory.ProtocolNames.
const MEMORY_RPC: Record<string, string> = requireStringRecord("__TAKT_MEMORY_RPC__", "memory protocol")
// The transport dials the socket; the host is a placeholder.
const ADMIN_URL = `${MEMORY_RPC.endpoint_base}${WIRE.admin_path}`
const BIND = WIRE.bind
// The `takt-ai memory` command and the subcommand that starts the service, rendered from the memory package.
const MEMORY_COMMAND: Record<string, string> = requireStringRecord("__TAKT_MEMORY_COMMAND__", "memory command")
// Memory scopes, rendered from the memory package.
const MEMORY_SCOPES: Record<string, string> = requireStringRecord("__TAKT_MEMORY_SCOPES__", "memory scopes")
// takt-ai IPC words, rendered from model.IPCVocabulary; recordRefusal spawns `takt-ai obs ingest` with them.
const IPC: Record<string, string> = requireStringRecord("__TAKT_IPC__", "IPC vocabulary")
// Observability names, rendered from obs.WireNames; recordRefusal observes refusals with them.
const OBS: Record<string, string> = requireStringRecord("__TAKT_OBS__", "observability names")

// Confirmation actions the user is asked about; every agent's rules ask for the prefix.
const CONFIRMATION_PREFIX = "__TAKT_CONFIRMATION_PREFIX__"
const GLOBAL_ACTION = `${CONFIRMATION_PREFIX}memory_global`
const USER_ORDER_ACTION = `${CONFIRMATION_PREFIX}memory_user_order`

// How OpenCode opens its refusal of a call whose arguments fail the tool's input schema.
const INVALID_ARGUMENTS = "Invalid arguments for tool"
// Human CLI setup hint stripped before returning service-unavailable text to an agent.
const CLI_CREATE_HINT = "; create it with `takt-ai memory start --init`"
// contractPointer names where a memory tool's contract is, so a retry reads it instead of guessing.
const contractPointer = (tool: string) => renderPrompt(TEXT_ID.directive.contractPointer, { tool })

type JsonValue = string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue }
type Call = { sessionID: string; agent: string; messageID: string; id: string }

const text = (value: unknown) => (isString(value) ? value : FORMAT.empty)

// A socket that does not answer; the only failure that `takt-ai memory start` can repair.
class Unreachable extends Error {}

export default Plugin.define({
  id: "takt.memory",
  async setup(ctx) {
    const workspaceDirectory = ctx.location.directory
    let workspace: string | undefined
    let socket: string | undefined

    // `memory start` ensures the owner is running and prints one JSON line: the workspace key of the
    // directory it runs in, and the service socket.
    async function start() {
      const proc = Bun.spawn([TAKT_AI, MEMORY_COMMAND.command, MEMORY_COMMAND.start], { cwd: workspaceDirectory, stdin: RUNTIME.ignore, stdout: RUNTIME.pipe, stderr: RUNTIME.pipe })
      const [out, err, code] = await drainProcess(proc, PROCESS_LABEL.memoryStart)
      if (code !== 0 || !out.trim()) throw new Error((err || out).trim() || `${PROCESS_ERROR.exit}${code}`)
      const started: unknown = JSON.parse(out)
      if (!isRecord(started) || !text(started.workspace) || !text(started.socket)) throw new Error(`${MEMORY_ERROR.unexpectedStart}${out.trim()}`)
      workspace = text(started.workspace)
      socket = text(started.socket)
    }
    // A failure here is retried by the first call that needs the service.
    await start().catch(() => undefined)

    // refused records a refusal of a memory call, then returns it unchanged.
    const refused = <E extends Error>(reasonCode: string, c: { sessionID: string; agent: string }, error: E): E =>
      recordRefusal(TAKT_AI, IPC, OBS, workspaceDirectory, reasonCode, c.agent, c.sessionID, error)

    const unavailable = (reason: string, holdsChat: boolean) => {
      const clean = reason.replace(CLI_CREATE_HINT, FORMAT.empty)
      const id = holdsChat ? TEXT_ID.refusal.serviceUnavailable : TEXT_ID.refusal.serviceUnavailableDelegated
      return new Error(renderPrompt(id, { reason: clean }))
    }

    async function rpc(tool: string, args: Record<string, unknown>): Promise<unknown> {
      let res: Response
      try {
        res = await fetch(ADMIN_URL, {
          method: MEMORY_RPC.http_method,
          unix: socket,
          headers: { [MEMORY_RPC.header_content_type]: MEMORY_RPC.mime_json, [MEMORY_RPC.header_accept]: MEMORY_RPC.accept_json_or_event_stream },
          body: JSON.stringify({ [MEMORY_RPC.rpc_key_jsonrpc]: MEMORY_RPC.rpc_version, id: randomUUID(), method: MEMORY_RPC.rpc_method_tools_call, params: { name: tool, arguments: args } }),
        })
      } catch (error) {
        throw new Unreachable(error instanceof Error ? error.message : String(error))
      }
      const body: unknown = await res.json().catch(() => undefined)
      if (!isRecord(body)) throw new Error(renderPrompt(TEXT_ID.refusal.httpError, { tool, status: String(res.status) }))
      if (isRecord(body.error)) throw new Error(text(body.error.message) || renderPrompt(TEXT_ID.refusal.serviceRefused, { tool }))
      const result = isRecord(body.result) ? body.result : {}
      if (result.isError === true) {
        const first = Array.isArray(result.content) ? result.content[0] : undefined
        throw new Error(isRecord(first) && text(first.text) ? text(first.text) : renderPrompt(TEXT_ID.refusal.serviceRefused, { tool }))
      }
      return result.structuredContent
    }

    // An admin call; when the socket does not answer, the service is started once and the call retried.
    async function admin(tool: string, build: (workspace: string) => Record<string, unknown>, holdsChat: boolean, retried = false): Promise<unknown> {
      try {
        if (workspace === undefined || socket === undefined) throw new Unreachable(MEMORY_ERROR.noWorkspaceKey)
        return await rpc(tool, build(workspace))
      } catch (error) {
        if (!(error instanceof Unreachable)) throw error
        if (retried) throw unavailable(error.message, holdsChat)
        try { await start() } catch (startError) { throw unavailable(startError instanceof Error ? startError.message : String(startError), holdsChat) }
        return admin(tool, build, holdsChat, true)
      }
    }

    // confirm asks the user through OpenCode's own permission flow. A refusal throws, which fails the
    // tool call: nothing is recorded without an explicit approval.
    function confirm(action: string, title: string, metadata: { [key: string]: JsonValue }, c: Call) {
      return ctx.permission.assert({ sessionID: c.sessionID, agent: c.agent, action, resources: [title], metadata,
        source: { type: PART.tool, messageID: c.messageID, id: c.id } })
    }

    // The top of the parentID chain; a lent session has no parent and is its own claimed root.
    async function claimedRoot(sessionID: string): Promise<string> {
      const seen = new Set<string>()
      let current = sessionID
      while (!seen.has(current)) {
        seen.add(current)
        const info = await ctx.session.get({ sessionID: current })
        if (!info.parentID) return current
        current = info.parentID
      }
      throw new Error(`${SESSION_ERROR.session}${sessionID}${SESSION_ERROR.parentCycle}`)
    }

    // Vets a record. One the user must approve is first checked by the service, which answers the title
    // it will carry; only then is the user asked, so a record the service refuses never prompts and
    // leaves no grant. The approved arguments are then bound as its grant.
    async function vetRecord(event: Call & { input: unknown }, bind: (extra: Record<string, unknown>) => Promise<unknown>) {
      if (!isRecord(event.input)) return bind({})
      const args = event.input
      const { title, content, evidence } = { title: text(args.title), content: text(args.content), evidence: text(args.evidence) }
      const isGlobal = args.scope === MEMORY_SCOPES.global
      if (isGlobal && [title, content, evidence].some(field => field.includes(MEMORY_RPC.fence_backtick) || field.includes(workspaceDirectory))) {
        throw refused(REASON.globalTierWorkspaceContent, event, new Error(renderPrompt(TEXT_ID.refusal.globalTierWorkspaceContent)))
      }
      const userOrder = args.user_order === true
      if (!isGlobal && !userOrder) return bind({})
      const checked = await bind({ record: args })
      const shown = { title: isRecord(checked) ? text(checked.title) : FORMAT.empty, content }
      if (isGlobal) await confirm(GLOBAL_ACTION, shown.title, shown, event)
      if (userOrder) await confirm(USER_ORDER_ACTION, shown.title, { ...shown, question: renderUIText(TEXT_ID.memory.userOrderQuestion) }, event)
      return bind({ grants: [args] })
    }

    await ctx.tool.hook(HOOK.executeBefore, async (event) => {
      if (!event.tool.startsWith(TOOL_PREFIX)) return
      if (!CREW_ROSTER.includes(event.agent)) throw refused(REASON.nonCrewAgent, event, new Error(renderPrompt(TEXT_ID.refusal.nonCrewAgent, { agent: event.agent })))
      const root = await claimedRoot(event.sessionID)
      const holdsChat = root === event.sessionID
      const bind = (extra: Record<string, unknown>) => admin(BIND, key => ({ host_session: event.sessionID, agent: event.agent, claimed_root: root, workspace: key, ...extra }), holdsChat)
        .catch((error: unknown) => { throw refused(REASON.bindRefused, event, error instanceof Error ? error : new Error(String(error))) })
      await (event.tool === RECORD_TOOL ? vetRecord(event, bind) : bind({}))
    })

    // The host's schema refusal says what is wrong, never where the contract is.
    await ctx.tool.hook(HOOK.executeAfter, (event) => {
      if (event.status !== STATUS.error || !event.tool.startsWith(TOOL_PREFIX) || !event.error.message.startsWith(INVALID_ARGUMENTS)) return
      event.error = new ToolError({ message: `${event.error.message}${FORMAT.paragraph}${contractPointer(event.tool)}`, error: event.error.error, metadata: event.error.metadata })
    })
  },
})
