// Takt memory — managed by takt-ai; edits are overwritten on sync.
// Before each crew memory call this plugin vets the call, asks the user where required, and tells the
// memory service who is calling. After a call the host rejected for its arguments, it tells the caller
// where the tool's contract is. It registers no tools; the model reaches the service as MCP tools.
import { randomUUID } from "node:crypto"
import { Plugin } from "@opencode/plugin"
import { Error as ToolError } from "@opencode/plugin/promise/tool"

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}
function stringArray(value: unknown, label: string): string[] {
  if (!Array.isArray(value)) throw new Error(`${label} must be a string array`)
  return value.map((item: unknown) => {
    if (typeof item !== "string") throw new Error(`${label} must be a string array`)
    return item
  })
}
function stringRecord(value: unknown, label: string): Record<string, string> {
  if (!isObject(value)) throw new Error(`${label} must be a string map`)
  const record: Record<string, string> = {}
  for (const [key, item] of Object.entries(value)) {
    if (typeof item !== "string") throw new Error(`${label} must be a string map`)
    record[key] = item
  }
  return record
}
type WireNames = { tool_prefix: string; record: string; bind: string; describe: string; admin_path: string }
function wireNames(value: unknown): WireNames {
  if (!isObject(value) || typeof value.tool_prefix !== "string" || typeof value.record !== "string" ||
      typeof value.bind !== "string" || typeof value.describe !== "string" || typeof value.admin_path !== "string") {
    throw new Error("memory wire names must be strings")
  }
  return { tool_prefix: value.tool_prefix, record: value.record, bind: value.bind, describe: value.describe, admin_path: value.admin_path }
}

const TAKT_AI = "__TAKT_AI_BINARY__"
// The catalog instances, rendered from the catalog; only they may use memory.
const CREW_ROSTER: string[] = stringArray("__TAKT_CREW_ROSTER__", "crew roster")
// Prompt templates owned by this plugin, rendered from takt/prompts/assets/*.yaml.
const PROMPTS: Record<string, string> = stringRecord("__TAKT_PROMPTS__", "prompts")
// Human-facing UI copy owned by this plugin, rendered from takt/agents/opencode/plugin_ui.yaml.
const UI_TEXTS: Record<string, string> = stringRecord("__TAKT_UI_TEXTS__", "UI texts")
function renderTemplate(table: Record<string, string>, label: string, id: string, vars: Record<string, string> = {}): string {
  const template = table[id]
  if (template === undefined) throw new Error(`missing Takt ${label} template: ${id}`)
  return template.replace(/\{\{([a-z0-9_]+)\}\}/g, (_, key: string) => {
    if (!(key in vars)) throw new Error(`missing variable ${key} for Takt ${label} ${id}`)
    return vars[key]
  })
}
const renderPrompt = (id: string, vars: Record<string, string> = {}) => renderTemplate(PROMPTS, "prompt", id, vars)
const renderUIText = (id: string, vars: Record<string, string> = {}) => renderTemplate(UI_TEXTS, "UI text", id, vars)

// Wire names of the memory service, rendered from the Go constants that define them.
const WIRE: WireNames = wireNames("__TAKT_MEMORY_WIRE__")
const TOOL_PREFIX = WIRE.tool_prefix
const RECORD_TOOL = `${TOOL_PREFIX}${WIRE.record}`
// The transport dials the socket; the host is a placeholder.
const ADMIN_URL = `http://memory${WIRE.admin_path}`
const BIND = WIRE.bind
const DESCRIBE = WIRE.describe

// Confirmation actions the user is asked about; every agent's rules ask for the prefix.
const CONFIRMATION_PREFIX = "__TAKT_CONFIRMATION_PREFIX__"
const GLOBAL_ACTION = `${CONFIRMATION_PREFIX}memory_global`
const USER_ORDER_ACTION = `${CONFIRMATION_PREFIX}memory_user_order`

const CODE_FENCE = "```"

// How OpenCode opens its refusal of a call whose arguments fail the tool's input schema.
const INVALID_ARGUMENTS = "Invalid arguments for tool"
// contractPointer names where a memory tool's contract is, so a retry reads it instead of guessing.
const contractPointer = (tool: string) => renderPrompt("directive.memory_contract_pointer", { tool })

// Traceability matrix titles are fixed by the memory skills of qa, tpm and verify (PR-QA-9).
const MATRIX_NAME = "Traceability Matrix"
const MATRIX_PREFIX = `${MATRIX_NAME}: `
const MATRIX_ROOT_AUTHOR = "qa"
// How a column entry is placed in the matrix, as the refusals word it.
const supplementRootHint = (own: string) => renderPrompt("refusal.memory.matrix_supplement_hint", { own })
const SUPERSEDE_HEAD_HINT = renderPrompt("refusal.memory.matrix_supersede_hint")
const MATRIX_COLUMNS: Record<string, string> = { tpm: "Owning node", verify: "Evidence" }

type JsonValue = string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue }
type Call = { sessionID: string; agent: string; messageID: string; id: string }
type Described = { exists: boolean; title?: string; outgoing?: Array<{ entry: number; kind: string }> }

const text = (value: unknown) => (typeof value === "string" ? value : "")
function readableStream(value: unknown): BodyInit {
  if (typeof value === "string" || value instanceof ReadableStream) return value
  throw new Error("memory start pipe was not readable")
}

// A socket that does not answer; the only failure that `takt-ai memory start` can repair.
class Unreachable extends Error {}

const columnOf = (title: string) => Object.values(MATRIX_COLUMNS).find(column => title.startsWith(MATRIX_PREFIX) && title.endsWith(`: ${column}`))
const isRootTitle = (title: string) => title.startsWith(MATRIX_PREFIX) && title.length > MATRIX_PREFIX.length && columnOf(title) === undefined
// The root author records the root under its title and never relates it to a column.
function checkRootRecord(title: string, targetTitle: string) {
  if (!isRootTitle(title)) throw new Error(renderPrompt("refusal.memory.matrix_root_title", { prefix: MATRIX_PREFIX }))
  if (columnOf(targetTitle)) throw new Error(renderPrompt("refusal.memory.matrix_root_disputes"))
}
const isMatrixTitle = (title: string) => title.startsWith(MATRIX_NAME)

export default Plugin.define({
  id: "takt.memory",
  async setup(ctx) {
    const workspaceDirectory = ctx.location.directory
    let workspace: string | undefined
    let socket: string | undefined

    // `memory start` ensures the owner is running and prints one JSON line: the workspace key of the
    // directory it runs in, and the service socket.
    async function start() {
      const proc = Bun.spawn([TAKT_AI, "memory", "start"], { cwd: workspaceDirectory, stdin: "ignore", stdout: "pipe", stderr: "pipe" })
      const [out, err, code] = await Promise.all([new Response(readableStream(proc.stdout)).text(), new Response(readableStream(proc.stderr)).text(), proc.exited])
      if (code !== 0 || !out.trim()) throw new Error((err || out).trim() || `exit ${code}`)
      const started: unknown = JSON.parse(out)
      if (!isObject(started) || !text(started.workspace) || !text(started.socket)) throw new Error(`memory start printed an unexpected result: ${out.trim()}`)
      workspace = text(started.workspace)
      socket = text(started.socket)
    }
    // A failure here is retried by the first call that needs the service.
    await start().catch(() => undefined)

    const unavailable = (reason: string) => new Error(renderPrompt("refusal.memory.service_unavailable", { reason }))

    async function rpc(tool: string, args: Record<string, unknown>): Promise<unknown> {
      let res: Response
      try {
        res = await fetch(ADMIN_URL, {
          method: "POST",
          unix: socket,
          headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream" },
          body: JSON.stringify({ jsonrpc: "2.0", id: randomUUID(), method: "tools/call", params: { name: tool, arguments: args } }),
        })
      } catch (error) {
        throw new Unreachable(error instanceof Error ? error.message : String(error))
      }
      const body: unknown = await res.json().catch(() => undefined)
      if (!isObject(body)) throw new Error(renderPrompt("refusal.memory.http_error", { tool, status: String(res.status) }))
      if (isObject(body.error)) throw new Error(text(body.error.message) || renderPrompt("refusal.memory.service_refused", { tool }))
      const result = isObject(body.result) ? body.result : {}
      if (result.isError === true) {
        const first = Array.isArray(result.content) ? result.content[0] : undefined
        throw new Error(isObject(first) && text(first.text) ? text(first.text) : renderPrompt("refusal.memory.service_refused", { tool }))
      }
      return result.structuredContent
    }

    // An admin call; when the socket does not answer, the service is started once and the call retried.
    async function admin(tool: string, build: (workspace: string) => Record<string, unknown>, retried = false): Promise<unknown> {
      try {
        if (workspace === undefined || socket === undefined) throw new Unreachable("no workspace key")
        return await rpc(tool, build(workspace))
      } catch (error) {
        if (!(error instanceof Unreachable)) throw error
        if (retried) throw unavailable(error.message)
        try { await start() } catch (startError) { throw unavailable(startError instanceof Error ? startError.message : String(startError)) }
        return admin(tool, build, true)
      }
    }

    async function describe(id: number): Promise<Described> {
      const unexpected = () => new Error(renderPrompt("refusal.memory.unexpected_describe"))
      const result = await admin(DESCRIBE, () => ({ ids: [id] }))
      const entry = isObject(result) && Array.isArray(result.entries) ? result.entries[0] : undefined
      if (!isObject(entry) || typeof entry.exists !== "boolean") throw unexpected()
      if (entry.title !== undefined && typeof entry.title !== "string") throw unexpected()
      const outgoing = entry.outgoing === undefined ? undefined : Array.isArray(entry.outgoing)
        ? entry.outgoing.map((item: unknown): { entry: number; kind: string } => {
            if (!isObject(item) || typeof item.entry !== "number" || typeof item.kind !== "string") throw unexpected()
            return { entry: item.entry, kind: item.kind }
          })
        : (() => { throw unexpected() })()
      return { exists: entry.exists, ...(typeof entry.title === "string" ? { title: entry.title } : {}), ...(outgoing === undefined ? {} : { outgoing }) }
    }

    // confirm asks the user through OpenCode's own permission flow. A refusal throws, which fails the
    // tool call: nothing is recorded without an explicit approval.
    function confirm(action: string, title: string, metadata: { [key: string]: JsonValue }, c: Call) {
      return ctx.permission.assert({ sessionID: c.sessionID, agent: c.agent, action, resources: [title], metadata,
        source: { type: "tool", messageID: c.messageID, id: c.id } })
    }

    // The top of the parentID chain; a lent session has no parent and is its own claimed root.
    async function claimedRoot(sessionID: string): Promise<string> {
      let current = sessionID
      for (;;) {
        const info = await ctx.session.get({ sessionID: current })
        if (!info.parentID) return current
        current = info.parentID
      }
    }

    // A matrix column chain starts with the entry that supplements the matrix root and continues with
    // the entries that supersede or correct it, whoever wrote them; this finds its start and the root title.
    async function chainStart(head: Described): Promise<Described> {
      const previous = head.outgoing?.find(r => r.kind === "supersedes" || r.kind === "corrects")
      return previous ? chainStart(await describe(previous.entry)) : head
    }

    async function columnChain(head: Described): Promise<{ start: string; root: string } | undefined> {
      const current = await chainStart(head)
      const supplemented = current.outgoing?.find(r => r.kind === "supplements")
      if (!supplemented) return undefined
      const root = await describe(supplemented.entry)
      return root.exists && isRootTitle(text(root.title)) ? { start: text(current.title), root: text(root.title) } : undefined
    }

    // Matrix ownership: only qa creates the root; tpm and verify each keep one column entry that first
    // supplements the root and later supersedes the head of its own chain. Disputes stay open to all.
    async function checkMatrix(agent: string, args: Record<string, unknown>) {
      const title = text(args.title)
      const relation = isObject(args.relates_to) ? args.relates_to : undefined
      if (relation?.relation === "disputes") return
      const target = relation && typeof relation.id === "number" ? await describe(relation.id) : undefined
      const targetTitle = target?.exists ? text(target.title) : ""
      if (!isMatrixTitle(title) && !isMatrixTitle(targetTitle)) return
      const own = MATRIX_COLUMNS[agent]
      if (agent === MATRIX_ROOT_AUTHOR) return checkRootRecord(title, targetTitle)
      if (own === undefined) throw new Error(renderPrompt("refusal.memory.matrix_non_author"))
      if (isRootTitle(title)) throw new Error(renderPrompt("refusal.memory.matrix_only_qa_creates_root", { root_author: MATRIX_ROOT_AUTHOR, own }))
      if (!relation || !target?.exists) throw new Error(renderPrompt("refusal.memory.matrix_missing_relation", { own, supplement_hint: supplementRootHint(own), supersede_hint: SUPERSEDE_HEAD_HINT }))
      const expected = await expectedColumnTitle(own, relation, target, targetTitle)
      if (title !== expected) throw new Error(renderPrompt("refusal.memory.matrix_wrong_title", { expected }))
    }

    // The title a column entry must carry, from the relation that places it in the matrix.
    async function expectedColumnTitle(own: string, relation: Record<string, unknown>, target: Described, targetTitle: string): Promise<string> {
      if (relation.relation === "supplements") {
        if (!isRootTitle(targetTitle)) throw new Error(renderPrompt("refusal.memory.matrix_supplements_root", { prefix: MATRIX_PREFIX, supplement_hint: supplementRootHint(own) }))
        return `${targetTitle}: ${own}`
      }
      if (relation.relation !== "supersedes") throw new Error(renderPrompt("refusal.memory.matrix_invalid_relation"))
      const chain = await columnChain(target)
      if (!chain) throw new Error(renderPrompt("refusal.memory.matrix_not_a_chain", { supplement_hint: supplementRootHint(own), supersede_hint: SUPERSEDE_HEAD_HINT }))
      const expected = `${chain.root}: ${own}`
      if (chain.start !== expected) throw new Error(renderPrompt("refusal.memory.matrix_wrong_column_owner", { start: chain.start, expected }))
      return expected
    }

    // Vets a record and returns the grants the user approved for it.
    async function vetRecord(event: Call & { input: unknown }): Promise<Record<string, unknown>[]> {
      if (!isObject(event.input)) return []
      const args = event.input
      const { title, content, evidence } = { title: text(args.title), content: text(args.content), evidence: text(args.evidence) }
      const isGlobal = args.scope === "global"
      if (isGlobal && [title, content, evidence].some(field => field.includes(CODE_FENCE) || field.includes(workspaceDirectory))) {
        throw new Error(renderPrompt("refusal.memory.global_tier_workspace_content"))
      }
      const userOrder = args.user_order === true
      // The matrix check only reads, so a record it refuses never costs the user an answer.
      await checkMatrix(event.agent, args)
      if (isGlobal || userOrder) {
        const shown = { title, content }
        if (isGlobal) await confirm(GLOBAL_ACTION, title, shown, event)
        if (userOrder) await confirm(USER_ORDER_ACTION, title, { ...shown, question: renderUIText("memory.confirm.user_order_question") }, event)
      }
      return isGlobal || userOrder ? [args] : []
    }

    await ctx.tool.hook("execute.before", async (event) => {
      if (!event.tool.startsWith(TOOL_PREFIX)) return
      if (!CREW_ROSTER.includes(event.agent)) throw new Error(renderPrompt("refusal.memory.non_crew_agent", { agent: event.agent }))
      const grants = event.tool === RECORD_TOOL ? await vetRecord(event) : []
      const root = await claimedRoot(event.sessionID)
      await admin(BIND, key => ({ host_session: event.sessionID, agent: event.agent, claimed_root: root, workspace: key, ...(grants.length ? { grants } : {}) }))
    })

    // The host's schema refusal says what is wrong, never where the contract is.
    await ctx.tool.hook("execute.after", (event) => {
      if (event.status !== "error" || !event.tool.startsWith(TOOL_PREFIX) || !event.error.message.startsWith(INVALID_ARGUMENTS)) return
      event.error = new ToolError({ message: `${event.error.message}\n\n${contractPointer(event.tool)}`, error: event.error.error, metadata: event.error.metadata })
    })
  },
})
