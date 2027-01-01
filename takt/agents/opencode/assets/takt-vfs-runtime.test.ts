import { beforeEach, describe, expect, test } from "bun:test"
import { existsSync, readFileSync } from "node:fs"
import { homedir } from "node:os"
import { dirname } from "node:path"
import { z } from "zod"
import { Schema } from "effect"
import vfsPlugin, { modelName, withoutIdentity, STREAM_INACTIVITY_MS } from "./takt-vfs"
import { historyFixture, type FixtureActivity, type FixtureExecution } from "./history-fixture"
import { CONFIRM, ContractsSchema, OpenCodeEventSchema, TAKT_AI, ToolResultSchema, type TestClaim, must, patchGlobal, prompt, promptChunks, setupPlugin } from "./test-support"

const contracts = ContractsSchema.parse(JSON.parse(readFileSync(new URL("../testdata/contracts.json", import.meta.url), "utf8")))
const ToolSchemaShape = z.object({
  input: z.object({ properties: z.record(z.string(), z.record(z.string(), z.unknown())).optional() }).loose().optional(),
  description: z.string().optional(),
}).loose()
const ModelSchema = z.object({ properties: z.object({ model: z.object({ type: z.string(), description: z.string() }).loose() }).loose() }).loose()

// Identities the plugin is rendered with: the orchestrator, a result producer that stages nothing,
// and a staging author.
const ORCHESTRATOR = "takt"
const RESULT_AGENT = "pm"
const VFS_AUTHOR = "dev"
// CALLER_FIELDS are the harness-delivered caller facts every VFS request carries.
const CALLER_FIELDS = ["session_id", "caller_session", "caller_agent"]
// REMOVED_FIELDS are the client-supplied identity and state no VFS request carries.
const REMOVED_FIELDS = ["expected_revision", "delta_hash", "verifier_key", "view_key", "agent_id", "specialist", "cycle_id", "attempt_id", "invariants_hash"]
// CLAIM_COMMANDS name an assignment's target with agent_id and specialist.
const CLAIM_COMMANDS = ["assign"]
const BROKEN_AGENT = "broken-agent"
// OVER_HOST_OUTPUT_CAP is a staged file length past any tool-output cap the host applies.
const OVER_HOST_OUTPUT_CAP = 100_000
const WORKSPACE = "/workspace"
const SETTLE_ATTEMPTS = 100
const SETTLE_STEP_MS = 2
// DRAIN_MS lets work a disposal triggers finish before the scripted takt-ai goes.
const DRAIN_MS = 10
const VFS_TOOL_NAMES = ["vfs_bind", "vfs_write", "vfs_read", "vfs_delete", "vfs_discard", "vfs_verify", "vfs_consolidate"]

type Reply = { out?: string; err?: string; code?: number }
type Call = { kind: string; command: string; request: Record<string, unknown>; argv: string[]; options: Record<string, unknown> }
type HookEvent = Record<string, unknown>
type Hooks = Map<string, Array<(event: HookEvent) => Promise<void>>>
type Ctx = { sessionID: string; agent: string; id?: string }
// isInputSchema holds for an effect Schema that decodes without services, as every tool input here does.
const isInputSchema = (value: unknown): value is Schema.Decoder<unknown> => Schema.isSchema(value)
const vfsInput = (tool: { input?: unknown }, name: string) => {
  if (!isInputSchema(tool.input)) throw new Error(`tool ${name} does not declare an effect Schema input`)
  return tool.input
}
type TestTool = { name?: string; execute?: (...args: never[]) => unknown; input?: unknown; description?: string }
type SessionInfo = { agent?: string; model?: { providerID: string; id: string }; parentID?: string; title?: string; metadata?: Record<string, unknown>; time?: { created: number } }
type Options = {
  nativeCalls?: Record<string,"completed"|"error"|"running">
  nativeMetadata?: Record<string,Record<string,string>>
  history?: { inputs?: Record<string,number[]>; executions?: Record<string,Partial<FixtureExecution>>; holders?: Record<string,string>; activities?: Record<string,Partial<FixtureActivity>>; leases?: string[] }
  nativeInput?: unknown
  respond?: (call: Call) => Reply | undefined
  claims?: TestClaim[]
  sessions?: Record<string, SessionInfo>
  permissions?: Record<string, unknown[]>
  // models names an agent's configured model, as OpenCode reports it.
  models?: Record<string, { providerID: string; id: string }>
  promptError?: string
  home?: boolean
  nativeRead?: (input:unknown)=>Promise<unknown>
  // wait resolves when the host would report the session's turn ended.
  wait?: (sessionID: string) => Promise<void>
  // missing names sessions the host no longer has.
  missing?: string[]
}

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))
const systemEntries = (): Array<{ type?: string; text: string }> => []
const attrsOf = (value: unknown) => z.record(z.string(), z.unknown()).safeParse(value).data ?? {}
// assertPermission answers each consent the plugin asserts; without a user, none is granted.
const noUser = async () => { throw new Error("no user to ask") }
let assertPermission: (request: Record<string, unknown>) => Promise<void> = noUser
beforeEach(() => { assertPermission = noUser })
// answering records each consent in asked and grants it while the answer is allow.
const answering = (asked: Array<Record<string, unknown>>, answer: () => "allow" | "deny") => async (request: Record<string, unknown>) => {
  asked.push(request)
  if (answer() === "deny") throw new Error(`Permission denied: ${String(request.action)}`)
}
// until reports whether ready held before the attempts ran out.
const until = async (ready: () => boolean, attempts = SETTLE_ATTEMPTS): Promise<boolean> => {
  if (ready()) return true
  if (attempts === 0) return false
  await sleep(SETTLE_STEP_MS)
  return until(ready, attempts - 1)
}

const saved = (records:Record<string,Partial<FixtureExecution>>) => Object.fromEntries(Object.entries(records).map(([dispatch,d])=>[dispatch,{dispatch,attempt:"1",agent:RESULT_AGENT,caller:dispatch.split(":")[0],inputs:[],admitted_at:0,ready:true,...d}]))
const activeDispatches = (vfs:Awaited<ReturnType<typeof startVfs>>) => Object.values(vfs.history.executions).filter((d)=>!d.settled).map((d)=>d.dispatch).sort()
const orchestrator: Ctx = { sessionID: "root", agent: ORCHESTRATOR }
// A lent session is created unable to continue or close a memory session.
const dev: Ctx = { sessionID: "dispatch", agent: "dev" }
const author: Ctx = { sessionID: "dispatch", agent: VFS_AUTHOR }
const unitSessions = { dispatch: { parentID: "root", title: "unit-a" } }

const claim = (extra: Partial<TestClaim> = {}): TestClaim =>
  ({ key: "claim-1", root_session_id: "root", work_unit_id: "unit-a", agent_id: "dev", target_instance: "dev", ...extra })
// heldRefusal is the refusal the scripted core answers an edit over a held path with; the plugin hands it to the model as is.
const heldRefusal = (held: TestClaim) =>
  `edit refused: ${(held.scope ?? [])[0] ?? ""} is held by work unit ${held.work_unit_id} (agent ${held.agent_id}); wait for its consolidation or use vfs_discard`
// wireClaim completes a scripted claim as the core answers every claim: with the fields it guarantees.
const wireClaim = (c: TestClaim) => ({ active: false, pending: false, scope: [], ...c })
const shellPlan = (extra: Record<string, unknown> = {}) => ({
  mode: "readonly", spec_path: "/private/tmp/spec.json", cwd: WORKSPACE, scratch: "/private/tmp/scratch", confirm: "/private/tmp/confirm",
  capture: false, ...extra,
})
const shellReply = (extra: Record<string, unknown> = {}): Reply => ({ out: JSON.stringify({ ok: true, shell: shellPlan(extra) }) })
const json = (value: unknown): Reply => ({ out: JSON.stringify(value) })

function defaultReply({ kind, command, request }: Call, claims: TestClaim[]): Reply {
  if (kind === "codegraph") return { out: "" }
  if (kind === "obs") return { out: "{}" }
  if (kind === "dispatch" && command.startsWith("validate_")) return json(null)
  if (kind === "dispatch") return json({ ok: true })
  if (command === "claims") return json({ ok: true, claims: claims.map(wireClaim) })
  if (command === "bind") return json({ ok: true, key: "author-1", attempt_id: "attempt-1", invariants_version: "inv-1", revision: 0, delta_hash: "d0" })
  // Each call's spec_path names its call, so a wrapper shows which plan it runs.
  if (command === "shell-prepare" || command === "shell-continue") return shellReply({ confirm: `/private/tmp/confirm-${String(request.call_id)}`, spec_path: `/private/tmp/spec-${String(request.call_id)}.json` })
  if (command === "op") return json({ ok: true, content: "staged content", revision: 1, delta_hash: "d1", outdated_paths: [] })
  if (command === "shell-complete") return json({ ok: true, revision: 1, delta_hash: "d1", reverted: [] })
  if (command === "consolidate") return json({ ok: true, seq: 1 })
  if (command === "adopt-gates") return json({ ok: true, gates: [] })
  if (command === "native-inspections") return json({ ok: true, inspections: [] })
  if (command === "assign") return json({ ok: true, key: "claim-1" })
  return json({ ok: true })
}

// startVfs wires the plugin to a scripted takt-ai, a scripted session tree and
// a controllable event stream; nothing touches the network or the real HOME.
async function startVfs(options: Options = {}) {
  const initial = structuredClone(options.history ?? {})
  if (options.sessions?.dispatch?.title === "unit-a") {
    initial.executions ??= {}
    initial.executions["existing-dev"] = { dispatch:"existing-dev",root:"root",unit:"unit-a",agent:"dev",attempt:"1",caller:"root",child:"dispatch",inputs:[],admitted_at:0 }
  }
  const history=historyFixture(initial,[VFS_AUTHOR])
  const nativeCalls = new Map(Object.entries(options.nativeCalls ?? {}))
  const claims = options.claims ?? []
  const calls: Call[] = []
  const warnings: unknown[][] = []
  const errors: unknown[][] = []
  const log: {
    created: unknown[]; interrupts: string[]; waits: string[]
    prompts: Array<{ sessionID: string; text: string }>; synthetics: Array<{ sessionID: string; text: string }>
  } = { created: [], interrupts: [], waits: [], prompts: [], synthetics: [] }
  const nativeSubagent = { input: options.nativeInput ?? { type: "object", properties: { description: { type: "string" }, agent: { type: "string" }, sessionID: { type: "string", description: "Native session description" }, model: { type: "string", description: "Native model description" } } } }
  const nativeRead = { input: { type: "object", properties: { filePath: { type: "string" } } }, execute: async (value: unknown) => options.nativeRead ? options.nativeRead(value) : ({ content: "native read", original: value }) }
  const tools = new Map<string, TestTool>()
  tools.set("read", nativeRead)
  const toolHooks: Hooks = new Map()
  const permissionHooks: Hooks = new Map()
  const shellHooks: Hooks = new Map()
  const sessionHooks: Hooks = new Map()
  const events: Array<ReturnType<typeof OpenCodeEventSchema.parse>> = []
  // codegraphAtRegistration counts the CodeGraph preparations that had run when the tools registered.
  let codegraphAtRegistration = -1
  let wake: (() => void) | undefined
  let closed = false
      // ended is how the scripted host ends the event stream: cleanly, or failing.
      let ended: { error?: Error } | undefined
  const register = (hooks: Hooks) => async (name: string, callback: unknown) => {
    if (typeof callback !== "function") throw new Error(`hook ${name} is not callable`)
    hooks.set(name, [...(hooks.get(name) ?? []), async (event: HookEvent) => { await Reflect.apply(callback, undefined, [event]) }])
    return { dispose() {} }
  }
  async function* stream(): AsyncGenerator<ReturnType<typeof OpenCodeEventSchema.parse>> {
    while (!closed) {
      while (events.length === 0 && !closed && !ended) await new Promise<void>((resolve) => { wake = resolve })
      if (ended) { if (ended.error) throw ended.error; return }
      const event = events.shift()
      if (event) yield event
    }
  }
  const restoreWarn = patchGlobal(console, "warn", (...args: unknown[]) => { warnings.push(args) })
  const restoreError = patchGlobal(console, "error", (...args: unknown[]) => { errors.push(args) })
  const restoreSpawn = patchGlobal(Bun, "spawn", (argv: string[], spawnOptions: Record<string, unknown> = {}) => {
    const kind = argv[1]
    let request: Record<string, unknown> = kind === "dispatch" ? JSON.parse(argv[argv.indexOf("--request") + 1]) : {}
    let settled: Reply | undefined
    const settle = () => {
      if (!settled) {
        const call = { kind, command: kind === "dispatch" ? String(request.action) : argv[2], request, argv, options: spawnOptions }
        calls.push(call)
        let custom=options.respond?.(call)
        if (!custom && kind === "vfs" && call.command === "path-guard" && request.action === "edit") {
          const resources = z.array(z.string()).parse(request.resources)
          const held=claims.find(c=>(c.pending||c.active) && resources.some(path=>(c.scope??[]).includes(path.replace(`${WORKSPACE}/`,"").replace(/^\.\//,""))))
          if(held)custom={code:1,err:heldRefusal(held)}
        }
        // Successful scripts still apply owner-side effects; failures do not.
        const customRefusal = custom?.code === 1 || (typeof custom?.out === "string" && custom.out.includes(`"ok":false`))
        if (call.command === "interrupt" && !custom && request.outcome !== "absent" && !history.executions[String(request.dispatch)]?.settled) log.interrupts.push(String(request.child))
        const owned = customRefusal || (call.command === "abandon" && custom) ? undefined : history.answer(kind,call.command,request,claims)
        settled ??= owned ?? custom ?? defaultReply(call,claims)
      }
      return must(settled, "settled reply")
    }
    return {
      stdin: { write(value: string) { request = JSON.parse(value) }, end() {} },
      get stdout() { return settle().out ?? "" },
      get stderr() { return settle().err ?? "" },
      get exited() { return Promise.resolve(settle().code ?? 0) },
    }
  })

  const restore = () => {
    restoreSpawn()
    restoreWarn()
    restoreError()
  }
  let cleanup: () => void
  try {
    cleanup = await setupPlugin(vfsPlugin.setup, {
      location: { directory: options.home ? homedir() : WORKSPACE },
      session: {
        context: async ({sessionID}:{sessionID:string}) => { if (options.missing?.includes(sessionID)) throw {_tag:"SessionNotFoundError",message:`session ${sessionID} not found`}; return [{type:"assistant",content:[...nativeCalls].filter(([dispatch])=>dispatch.startsWith(`${sessionID}:`)).map(([dispatch,status])=>({type:"tool",name:"subagent",id:dispatch.slice(sessionID.length+1),state:{status,...(options.nativeMetadata?.[dispatch] ? {metadata:options.nativeMetadata[dispatch]} : {})}}))}] },
        async get({ sessionID }: { sessionID: string }) {
          if (options.missing?.includes(sessionID)) throw {_tag:"SessionNotFoundError",message:`session ${sessionID} not found`}
          return { id: sessionID, ...options.sessions?.[sessionID] }
        },
        hook: register(sessionHooks),
        async create(request: unknown) { log.created.push(request); return { id: "child" } },
        async prompt(request: { sessionID: string; text: string }) {
          if (options.promptError) throw new Error(options.promptError)
          log.prompts.push(request)
        },
        async interrupt({ sessionID }: { sessionID: string }) { log.interrupts.push(sessionID) },
        async synthetic(request: { sessionID: string; text: string }) { log.synthetics.push(request) },
        async wait({ sessionID }: { sessionID: string }) { log.waits.push(sessionID); if(options.missing?.includes(sessionID)) throw {_tag:"SessionNotFoundError"}; await options.wait?.(sessionID) },
      },
      agent: { async get({ agentID }: { agentID: string }) {
        if (agentID === BROKEN_AGENT) throw new Error("agent lookup failed")
        return { data: { id: agentID, permissions: options.permissions?.[agentID] ?? [], ...(options.models?.[agentID] ? { model: options.models[agentID] } : {}) } }
      } },
      permission: { hook: register(permissionHooks), assert: (request: Record<string, unknown>) => assertPermission(request) },
      shell: { hook: register(shellHooks) },
      tool: {
        hook: register(toolHooks),
        async transform(callback: (editor: { list(): Array<{id:string}>; get(name: string): TestTool | undefined; update(name: string, change: (tool: TestTool) => void): void; add(definition: TestTool & { name: string }): void }) => void) {
          codegraphAtRegistration = calls.filter((call) => call.kind === "codegraph").length
          await callback({ list() { return [...tools.keys()].map(id=>({id})) }, get(name) { return name === "subagent" ? nativeSubagent : name === "read" ? nativeRead : undefined }, update(name, change) { if (name === "subagent") change(nativeSubagent); if (name === "read") change(nativeRead) }, add(definition) { tools.set(definition.name, definition) } })
          return { dispose() {} }
        },
      },
      event: { subscribe({ signal }: { signal: AbortSignal }) {
        signal.addEventListener("abort", () => { closed = true; wake?.() }, { once: true })
        return { [Symbol.asyncIterator]: stream }
      } },
    })
  } catch (error) {
    restore()
    throw error
  }
  return {
    calls, log, warnings, errors, nativeSubagent, history,
    codegraphAtRegistration: () => codegraphAtRegistration,
    toolNames: () => [...tools.keys()],
    callStatus: (dispatch:string,status:"completed"|"error"|"running")=>nativeCalls.set(dispatch,status),
    actions: (kind: string) => calls.filter((call) => call.kind === kind).map((call) => call.command),
    // decode runs a call's input through the effect Schema the tool declares, as the host does before execute.
    decode: (name: string, input: unknown) => Schema.decodeUnknownSync(vfsInput(must(tools.get(name), `tool ${name}`), name))(input),
    // schema is the input JSON Schema the host derives from that declaration and advertises for a registered tool.
    schema: (name: string) => {
      const tool = tools.get(name)
      if (!tool) return undefined
      const { schema } = Schema.toJsonSchemaDocument(vfsInput(tool, name), { onExcessProperty: "error" })
      return ToolSchemaShape.parse({ ...tool, input: schema }).input
    },
    // description is the text a registered tool advertises to the model.
    description: (name: string) => tools.get(name)?.description,
    requests: (kind: string, command: string) => calls.filter((call) => call.kind === kind && call.command === command).map((call) => call.request),
    async run(name: string, input: unknown, ctx: Ctx = dev) {
      const execute = tools.get(name)?.execute
      if (!execute) throw new Error(`missing tool ${name}`)
      return ToolResultSchema.parse(await Reflect.apply(execute, undefined, [input, ctx]))
    },
    // fire runs every hook registered under name in order, as the host does.
    fire: (hooks: Hooks, name: string, event: HookEvent) => {
      if(name==="execute.after" && event.tool==="subagent") nativeCalls.set(`${event.sessionID}:${event.id}`,event.status==="error"?"error":"completed")
      return (hooks.get(name) ?? []).reduce((chain, callback) => chain.then(() => callback(event)), Promise.resolve())
    },
    tool: toolHooks, permission: permissionHooks, shell: shellHooks, session: sessionHooks,
    publish(event: unknown) { events.push(OpenCodeEventSchema.parse(event)); wake?.() },
    endStream(error?: Error) { ended = { error }; wake?.() },
    // dispose unloads the plugin, as the host does on a reload.
    dispose() { cleanup() },
    async stop() {
      // Telemetry is deferred to a timer; let it drain before the stub goes.
      await sleep(SETTLE_STEP_MS * 2)
      cleanup()
      await sleep(DRAIN_MS)
      restore()
    },
  }
}

describe("setup guards", () => {
  test("extends the actual native Effect schema used by delegation tools", async () => {
    const input = Schema.Struct({
      description: Schema.String, agent: Schema.String, prompt: Schema.String,
      sessionID: Schema.optional(Schema.String),
      model: Schema.optionalKey(Schema.String).annotate({ description: "NEVER set this unless the user explicitly asks for a particular model or variant." }),
    })
    const vfs = await startVfs({ nativeInput: input })
    try {
      expect(vfs.nativeSubagent.input).toMatchObject({
        type: "object", required: ["description", "agent", "prompt"],
        properties: { description: { type: "string" }, agent: { type: "string" },
          author_keys: { type: "array", minItems: 1, uniqueItems: true } },
      })
      const schema = ModelSchema.parse(vfs.nativeSubagent.input)
      expect(schema.properties.model.type).toBe("string")
      expect(schema.properties.model.description).toContain(prompt("tool.subagent.param.model"))
      expect(schema.properties.model.description).not.toContain("NEVER set this unless")
    } finally { await vfs.stop() }
  })

  test("opened in the home directory, CodeGraph stays off", async () => {
    const vfs = await startVfs({ home: true })
    try {
      expect(String(vfs.warnings[0][0])).toContain(prompt("vfs.codegraph.home_dir_warning", { home: homedir() }))
      expect(vfs.actions("codegraph")).toEqual([])
      expect(vfs.toolNames()).toContain("vfs_read")
      expect(vfs.toolNames().filter((name) => name.startsWith("gc_"))).toEqual([])
    } finally { await vfs.stop() }
  })

  test("CodeGraph is prepared by takt-ai in the workspace before any tool registers", async () => {
    const vfs = await startVfs()
    try {
      const prepared = vfs.calls.filter((call) => call.kind === "codegraph")
      expect(prepared.map((call) => call.argv)).toEqual([[TAKT_AI, "codegraph", "ensure-index"]])
      expect(prepared[0].options).toMatchObject({ cwd: WORKSPACE })
      expect(vfs.codegraphAtRegistration()).toBe(1)
    } finally { await vfs.stop() }
  })

  test("failed CodeGraph preparation retains the protection hooks and diagnostics", async () => {
    for (const reply of [{ code:1, err:"index locked" }, { code:1, out:"partial output" }, { code:3 }]) {
      const vfs = await startVfs({ respond:call => call.kind === "codegraph" ? reply : undefined })
      try {
        expect(vfs.errors.some(error => String(error[0]).includes("protection hooks remain active"))).toBe(true)
        expect(must(vfs.tool.get("execute.before"), "execute.before hooks").length).toBeGreaterThan(0)
        expect(must(vfs.permission.get("evaluate"), "evaluate hooks").length).toBeGreaterThan(0)
      } finally { await vfs.stop() }
    }
  })

  test("a parent cycle in the session tree is refused", async () => {
    const vfs = await startVfs({ sessions: { a: { parentID: "b" }, b: { parentID: "a" } } })
    try {
      await expect(vfs.run("claim_list", {}, { sessionID: "a", agent: ORCHESTRATOR })).rejects.toThrow("session a has a parent cycle")
    } finally { await vfs.stop() }
  })
})

describe("takt-ai answers", () => {
  test("a refusal, an unparseable answer or an incomplete answer surfaces as an error", async () => {
    let reply: Reply = {}
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => call.command === "op" ? reply : undefined })
    try {
      await vfs.run("vfs_bind", { scope: ["src/a.go"] })
      const write = () => vfs.run("vfs_write", { path: "src/a.go", content: "x" })
      reply = { out: "garbage", code: 0 }
      await expect(write()).rejects.toThrow("takt-ai vfs op exited 0: garbage")
      reply = { out: "", err: "stderr text", code: 4 }
      await expect(write()).rejects.toThrow("takt-ai vfs op exited 4: stderr text")
      const failure = await write().catch((error: Error) => error)
      expect(failure).toBeInstanceOf(Error)
      expect(z.instanceof(Error).parse(failure).cause).toBeUndefined()
      reply = json({ ok: false, error: "scope violation" })
      await expect(write()).rejects.toThrow("scope violation")
      reply = { out: JSON.stringify({ ok: false }), err: "denied upstream", code: 1 }
      await expect(write()).rejects.toThrow("takt-ai vfs op returned a malformed response")
      reply = json({ revision: 1 })
      await expect(write()).rejects.toThrow("takt-ai vfs op returned a malformed response")
      reply = json({ ok: true })
      await expect(write()).rejects.toThrow("takt-ai vfs op returned a malformed response")
    } finally { await vfs.stop() }
  })

  test("a coordination command that exits non-zero reports its stderr", async () => {
    const vfs = await startVfs({ respond: (call) => call.kind === "dispatch" && call.command === "commit" ? { code: 1, err: "plan rejected" } : undefined })
    try {
      await expect(vfs.run("dispatch_commit", { version: "v1", plan: [] }, orchestrator)).rejects.toThrow("dispatch commit: plan rejected")
    } finally { await vfs.stop() }
  })
})

describe("stateless VFS caller", () => {
  // The continuation of staged work from an earlier root session, through the
  // tools: the fake core answers per the contract and the plugin keeps nothing.
  test("staged work carried over from an earlier root is bound, judged by several gates, consolidated and discarded", async () => {
    const sessions = {
      "dev-child": { parentID: "root", title: "unit-b" },
      "verify-child": { parentID: "root", title: "gate" },
    }
    const devCtx: Ctx = { sessionID: "dev-child", agent: "dev" }
    const reviewer: Ctx = { sessionID: "verify-child", agent: "verify" }
    const verifierGrants = [{ action: "*", resource: "*", effect: "deny" }, ...["vfs_read", "vfs_verify"].map((name) => ({ action: name, resource: name, effect: "allow" }))]
    const claims: TestClaim[] = [
      { key: "old-key", root_session_id: "root", work_unit_id: "unit-b", agent_id: "dev", target_instance: "dev", pending: true, staged: true, scope: ["src/a.go"] },
      { key: "other-key", root_session_id: "root", work_unit_id: "unit-c", agent_id: "dev", target_instance: "dev", active: true, staged: true, scope: ["src/b.go"] },
    ]
    const vfs = await startVfs({
      sessions, claims, history:{executions:saved({"write-b":{root:"root",unit:"unit-b",agent:"dev",child:"dev-child"}})},permissions: { verify: verifierGrants },
      respond: (call) => {
        if (call.kind !== "vfs") return undefined
        switch (call.command) {
          case "claims": return json({ ok: true, claims: claims.map(wireClaim) })
          case "assign": return json({ ok: true, key: "old-key" })
          case "bind": return json({ ok: true, key: "old-key", attempt_id: "1", invariants_version: "inv-1", revision: 3, delta_hash: "h3" })
          case "adopt-gates": return json({ ok: true, gates: [
            { key: "gate-old-key", author_key: "old-key", scope: ["src/a.go"] },
            { key: "gate-other-key", author_key: "other-key", scope: ["src/b.go"] },
          ] })
          case "op": return json({ ok: true, content: call.request.action === "read" ? "staged" : "", revision: 4, delta_hash: "h4", outdated_paths: [] })
          case "consolidate": return json({ ok: true, seq: 7 })
          default: return json({ ok: true })
        }
      },
    })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-b", result_ids: [] }, orchestrator)
      await vfs.run("claim_assign", { work_unit_id: "unit-b", agent: "dev", scope: ["src/a.go"], author_key: "old-key" }, orchestrator)
      expect((await vfs.run("vfs_bind", { scope: ["src/a.go"] }, devCtx)).content).toBe(prompt("directive.vfs_bind_ok", {
        agent: "dev", scope: JSON.stringify(["src/a.go"]), unit: "unit-b", attempt: "1",
        invariants: prompt("directive.vfs_bind_invariants_none"), version: "inv-1", key: "old-key",
      }))
      await vfs.run("vfs_write", { path: "src/a.go", content: "continued" }, devCtx)

      await vfs.run("dispatch_inputs", { work_unit_id: "gate", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "review", agent: ORCHESTRATOR,
        input: { agent: "verify", description: "gate", author_keys: ["old-key", "other-key"] } })
      const gate = { tools: { vfs_read: {}, vfs_verify: {} }, ...reviewer, system: systemEntries() }
      await vfs.fire(vfs.session, "context", gate)
      expect(gate.system.map(({ text }) => text).join("\n")).toContain(prompt("context.gate_line", { author_key: "other-key", scope: "src/b.go", refusal: "" }))
      for (const author of ["old-key", "other-key"]) {
        await vfs.run("vfs_read", { path: author === "old-key" ? "src/a.go" : "src/b.go", author_key: author }, reviewer)
        await vfs.run("vfs_verify", { author_key: author, pass: true, finding: "holds" }, reviewer)
      }
      expect((await vfs.run("vfs_consolidate", { author_key: "old-key" }, orchestrator)).content).toBe(prompt("directive.vfs_consolidate_ok"))
      expect((await vfs.run("vfs_discard", { author_key: "other-key" }, orchestrator)).content).toBe(prompt("directive.vfs_discard_ok"))

      const caller = (ctx: Ctx, unit?: string) => ({ session_id: "root", caller_session: ctx.sessionID, caller_agent: ctx.agent, ...(unit ? { work_unit_id: unit } : {}) })
      expect(vfs.requests("vfs", "assign")).toEqual([{ ...caller(orchestrator, "root"), work_unit_id: "unit-b", agent_id: "dev", specialist: "dev", scope: ["src/a.go"], author_key: "old-key" }])
      expect(vfs.requests("vfs", "bind")).toEqual([{ ...caller(devCtx, "unit-b"), scope: ["src/a.go"] }])
      expect(vfs.requests("vfs", "adopt-gates")).toEqual([caller(reviewer, "gate")])
      expect(vfs.requests("vfs", "op")).toEqual([
        { ...caller(devCtx), call_id: expect.any(String), action: "create", path: "src/a.go", content: "continued" },
        { ...caller(reviewer), call_id: expect.any(String), action: "read", path: "src/a.go", author_key: "old-key" },
        { ...caller(reviewer), call_id: expect.any(String), action: "read", path: "src/b.go", author_key: "other-key" },
      ])
      expect(vfs.requests("vfs", "verify")).toEqual(["old-key", "other-key"].map(author =>
        ({ ...caller(reviewer), call_id: expect.any(String), author_key: author, pass: true, finding: "holds" })))
      expect(vfs.requests("vfs", "consolidate")).toEqual([{ ...caller(orchestrator), author_key: "old-key" }])
      expect(vfs.requests("vfs", "discard")).toEqual([{ ...caller(orchestrator), author_key: "other-key" }])

      // Every caller-scoped VFS request carries the caller block and none of the removed fields.
      const sent = vfs.calls.filter(call => call.kind === "vfs")
      for (const { command, request, argv, options } of sent) {
        expect(argv[0]).toBe(TAKT_AI)
        expect(options).toMatchObject({ stdin: "pipe" })
        for (const field of CALLER_FIELDS) expect(request).toHaveProperty(field)
        for (const field of REMOVED_FIELDS) if (!CLAIM_COMMANDS.includes(command) || !["agent_id", "specialist"].includes(field)) expect(request).not.toHaveProperty(field)
      }
    } finally { await vfs.stop() }
  })
})

describe("delegation lifecycle", () => {
  const launch = (input: Record<string, unknown>) => ({ tool: "subagent", sessionID: "root", id: "call-1", input })
  const declareNone = (vfs: Awaited<ReturnType<typeof startVfs>>, unit: string) => vfs.run("dispatch_inputs", { work_unit_id: unit, result_ids: [] }, orchestrator)
  // acceptInputs lets the harness validate every declared input and result.
  const acceptInputs = (call: Call) => call.kind === "dispatch" && (call.command === "inputs" || call.command === "validate_results") ? { out: "{}" } : undefined

  test("a declaration names the existing invariants a unit consumes, an empty list their absence", async () => {
    const vfs = await startVfs({ respond: acceptInputs })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-a", result_ids: [] }, orchestrator)
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-a", result_ids: [7, 8] }, orchestrator)
      expect(vfs.requests("dispatch", "inputs")).toEqual([{ action: "inputs", session: "root",event:"unit-a",result_ids: [], units: [] }, { action: "inputs", session: "root",event:"unit-a",result_ids: [7, 8], units: [] }])
    } finally { await vfs.stop() }
  })

  test("a declaration may name producer units and reports what the unit will consume", async () => {
    const vfs = await startVfs({ history: { executions: saved({ "root:prd": { root: "root", unit: "prd", delivery: [12], result: [12], settled: true } }) } })
    try {
      const result = await vfs.run("dispatch_inputs", { work_unit_id: "arch", result_ids: [7], units: ["prd", "art"] }, orchestrator)
      expect(vfs.requests("dispatch", "inputs")).toEqual([{ action: "inputs", session: "root", event: "arch", result_ids: [7], units: ["prd", "art"] }])
      expect(JSON.stringify(result)).toContain(prompt("directive.declared_inputs_some", {
        unit: "arch", lines: `#7 entry 7; #12 entry 12${prompt("directive.declared_inputs_from", { unit: "prd" })}`,
        absent: prompt("directive.declared_inputs_absent", { undelivered: "art" }),
      }))
    } finally { await vfs.stop() }
  })

  test("a declaration naming a missing entry is refused", async () => {
    const vfs = await startVfs({ respond: (call) => call.kind === "dispatch" && call.command === "inputs" ? { code: 1, err: "entry #9 not found" } : undefined })
    try {
      await expect(vfs.run("dispatch_inputs", { work_unit_id: "unit-a", result_ids: [9] }, orchestrator)).rejects.toThrow("entry #9 not found")
    } finally { await vfs.stop() }
  })

  test("a delegation must name its unit and its specialist", async () => {
    const vfs = await startVfs()
    try {
      await expect(vfs.fire(vfs.tool, "execute.before", launch({ agent: "dev" }))).rejects.toThrow(prompt("refusal.vfs.missing_unit"))
      await expect(vfs.fire(vfs.tool, "execute.before", launch({ description: "   ", agent: "dev" }))).rejects.toThrow(prompt("refusal.vfs.missing_unit"))
      await expect(vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-a" }))).rejects.toThrow(prompt("refusal.vfs.missing_specialist"))
      expect(activeDispatches(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a staging specialist is refused without its pending claim", async () => {
    const vfs = await startVfs()
    try {
      await declareNone(vfs, "unit-v")
      await expect(vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-v", agent: VFS_AUTHOR }))).rejects.toThrow("no matching pending clean claim for session root, work unit unit-v")
      expect(activeDispatches(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("an admitted delegation is remembered durably and launched", async () => {
    const vfs = await startVfs({ claims: [claim({ work_unit_id: "unit-v", agent_id: VFS_AUTHOR, target_instance: VFS_AUTHOR, pending: true })] })
    try {
      await declareNone(vfs, "unit-v")
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-v", agent: VFS_AUTHOR }))
      expect(vfs.requests("dispatch","prepare")).toHaveLength(1)
      expect(vfs.requests("dispatch","launch")).toEqual([])
      expect(vfs.requests("dispatch", "prepare")[0]).toMatchObject({ event: "unit-v", dispatch: "root:call-1", session: "root", agent: VFS_AUTHOR })
      expect(vfs.history.executions["root:call-1"]).toMatchObject({unit:"unit-v",root:"root",agent:VFS_AUTHOR,caller:"root",admitted_at:expect.any(Number)})
      // The execution is recorded under the instance that holds a lease.
      const [lease] = vfs.requests("dispatch", "lease")
      expect(lease.owner).toEqual(expect.any(String))
      expect(vfs.history.executions["root:call-1"].owner).toBe(String(lease.owner))
    } finally { await vfs.stop() }
  })

  test("a denied admission is thrown and nothing is remembered", async () => {
    const vfs = await startVfs({ respond: (call) => call.kind === "dispatch" && call.command === "prepare" ? { code: 1, err: "budget exceeded" } : undefined })
    try {
      await declareNone(vfs, "unit-a")
      await expect(vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-a", agent: "dev" }))).rejects.toThrow("dispatch prepare: budget exceeded")
      expect(vfs.requests("dispatch","prepare")).toHaveLength(1)
      expect(vfs.history.executions["root:call-1"]).toBeUndefined()
    } finally { await vfs.stop() }
  })

  test("a refusal separates own-root abandonment candidates from foreign-root delegations holding capacity", async () => {
    const vfs = await startVfs({
      history: { leases: ["peer"], executions: saved({
        "root:ours": { root: "root", unit: "qa", owner: "peer" },
        "other:theirs": { root: "other", unit: "qa" },
      }) },
    })
    try {
      await declareNone(vfs, "qa")
      const rejection = vfs.fire(vfs.tool, "execute.before", launch({ description: "qa", agent: RESULT_AGENT }))
      await expect(rejection).rejects.toThrow(prompt("refusal.vfs.unsettled_delegations", {
        named: prompt("refusal.vfs.unsettled_item", { dispatch: "root:ours", unit: "qa", session: "root", attempt: "1" }),
      }))
      await expect(rejection).rejects.toThrow(prompt("refusal.vfs.unsettled_foreign_delegations", {
        named: prompt("refusal.vfs.unsettled_foreign_item", { dispatch: "other:theirs", root: "other", unit: "qa", session: "other", attempt: "1" }),
      }))
    } finally { await vfs.stop() }
  })

  test("foreign-root delegations filling the concurrency ceiling are reported without offering dispatch_abandon", async () => {
    const vfs = await startVfs({
      history: { executions: saved({
        "other:1": { root: "other", unit: "u1" },
      }) },
      respond: (call) => call.kind === "dispatch" && call.command === "prepare" ? { code: 1, err: "concurrency ceiling reached" } : undefined,
    })
    try {
      await declareNone(vfs, "fresh")
      const rejection = vfs.fire(vfs.tool, "execute.before", launch({ description: "fresh", agent: RESULT_AGENT }))
      await expect(rejection).rejects.toThrow(prompt("refusal.vfs.unsettled_foreign_delegations", {
        named: prompt("refusal.vfs.unsettled_foreign_item", { dispatch: "other:1", root: "other", unit: "u1", session: "other", attempt: "1" }),
      }))
      await expect(rejection).rejects.not.toThrow("dispatch_abandon")
    } finally { await vfs.stop() }
  })

  const producerSessions = { "child-r": { parentID: "root", title: "unit-r" } }
  const admitProducer = async (vfs: Awaited<ReturnType<typeof startVfs>>, consumed?: number[]) => {
    await vfs.run("dispatch_inputs", consumed ? { work_unit_id: "unit-r", result_ids: consumed } : { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
    await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
    const context: { tools: Record<string, unknown>; sessionID: string; agent: string; system: Array<{ type?: string; text: string }> } = { tools: Object.fromEntries(VFS_TOOL_NAMES.map((name) => [name, {}])), sessionID: "child-r", agent: RESULT_AGENT, system: systemEntries() }
    await vfs.fire(vfs.session, "context", context)
    expect(context.tools).toEqual({})
    return context.system
  }
  // finished is the native launch result, not the end of the child turn.
  const finished = () => ({ tool: "subagent", sessionID: "root", id: "call-r", status: "completed", result: { content: "Working in the background.", metadata: { sessionID: "child-r", status: "running" } } })

  test("the specialist receives the invariants declared for its unit, or their declared absence", async () => {
    const declared = await startVfs({ sessions: producerSessions, respond: acceptInputs })
    try {
      const system = await admitProducer(declared, [7, 8])
      expect(system.map((entry) => entry.text)).toContain(prompt("context.invariants_consumed", { unit: "unit-r", entries: "#7, #8", read_tool: "tools.takt_memory.read" }))
    } finally { await declared.stop() }
    const none = await startVfs({ sessions: producerSessions })
    try {
      const system = await admitProducer(none)
      expect(system.map((entry) => entry.text)).toContain(prompt("context.invariants_none", { unit: "unit-r" }))
    } finally { await none.stop() }
  })

  test("the specialist learns which declared producer units had delivered nothing", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [], units: ["prd"] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      const context = { tools: Object.fromEntries(VFS_TOOL_NAMES.map((name) => [name, {}])), sessionID: "child-r", agent: RESULT_AGENT, system: systemEntries() }
      await vfs.fire(vfs.session, "context", context)
      expect(context.system.map((entry) => entry.text)).toContain(prompt("context.invariants_none", { unit: "unit-r" }) + prompt("context.invariants_undelivered", { undelivered: "prd" }))
    } finally { await vfs.stop() }
  })

  test("a declaration survives a plugin restart", async () => {
    const first = await startVfs({ respond: acceptInputs })
    try {
      await first.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [7] }, orchestrator)
    } finally { await first.stop() }
    const stored = Object.fromEntries(first.history.inputs)
    expect(stored).toEqual({ "root\0unit-r": [7] })
    const restarted = await startVfs({ sessions: producerSessions, history: { inputs: stored } })
    try {
      await restarted.fire(restarted.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      const context = { tools: {}, sessionID: "child-r", agent: RESULT_AGENT, system: systemEntries() }
      await restarted.fire(restarted.session, "context", context)
      expect(context.system.map((entry) => entry.text)).toContain(prompt("context.invariants_consumed", { unit: "unit-r", entries: "#7", read_tool: "tools.takt_memory.read" }))
    } finally { await restarted.stop() }
  })

  const idleProducer = async (vfs: Awaited<ReturnType<typeof startVfs>>, child = "child-r") => {
    const before = vfs.requests("dispatch", "finish").length
    vfs.publish({ id: `idle-${before}`, created: 1, type: "session.idle", data: { sessionID: child } })
    await until(() => vfs.requests("dispatch", "finish").length > before)
    expect(vfs.requests("dispatch", "finish")).toHaveLength(before + 1)
  }

  test("a launch return neither nudges nor liquidates a live child", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await admitProducer(vfs)
      await vfs.fire(vfs.tool, "execute.after", finished())
      expect(vfs.requests("dispatch", "finish")).toEqual([])
      expect(vfs.log.prompts).toEqual([])
      expect(vfs.log.waits).toEqual([])
      await idleProducer(vfs)
      expect(vfs.history.executions["root:call-r"].delivery ?? []).toEqual([])
    } finally { await vfs.stop() }
  })

  test("the native return binds an otherwise unlinked child to the exact dispatch and attempt", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      await vfs.fire(vfs.tool, "execute.after", finished())
      expect(vfs.requests("dispatch", "attach_child").at(-1)).toMatchObject({ dispatch: "root:call-r", attempt: "1", child: "child-r" })
      expect(vfs.requests("dispatch", "finish")).toEqual([])
      await vfs.run("deliver_result", { result_ids: [4] }, { sessionID: "child-r", agent: RESULT_AGENT })
      expect(vfs.history.executions["root:call-r"].delivery).toEqual([4])
    } finally { await vfs.stop() }
  })

  test("execute.after preserves native background subagent content unmodified", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await admitProducer(vfs)
      const native = "The subagent is working in the background (sessionID: child-r).\nTo send it follow-ups or change its instructions while it runs, call subagent again with this sessionID."
      const event = { ...finished(), result: { content: [{ type: "text", text: native }], metadata: { sessionID: "child-r", status: "running" } } }
      await vfs.fire(vfs.tool, "execute.after", event)
      const text = z.array(z.object({ text: z.string() }).loose()).parse(event.result.content)[0].text
      expect(text).toBe(native)
    } finally { await vfs.stop() }
  })

  test("dispatch_abandon stops the child of the unit the core resolves, then ends that dispatch, without user confirmation", async () => {
    const created: Array<Record<string, unknown>> = []
    assertPermission = answering(created, () => "deny")
    const execution = (unit: string, extra: Record<string, unknown>) =>
      ({ dispatch: `root:c-${unit}`, attempt: "1", root: "root", unit, agent: RESULT_AGENT, caller: "root", inputs: [], admitted_at: 0, ...extra })
    let interruptedFirst: boolean | undefined
    const vfs = await startVfs({
      sessions: { "child-active": { parentID: "root", title: "unit-active" }, "child-done": { parentID: "root", title: "unit-done" } },
      history: { executions: {
        "root:c-unit-active": execution("unit-active", { child: "child-active" }),
        "root:c-unit-done": execution("unit-done", { child: "child-done", settled: true }),
      } },
      respond: (call) => {
        if (call.kind === "dispatch" && call.command === "abandon") interruptedFirst ??= vfs.log.interrupts.includes("child-active")
        return undefined
      },
    })
    try {
      // The unit travels as written: the core owns its spelling and the root filter.
      const ok = await vfs.run("dispatch_abandon", { unit: " Unit-Active " }, orchestrator)
      expect(ok.content).toContain(prompt("directive.dispatch_abandon_ok", { unit: "unit-active", dispatch: "root:c-unit-active" }))
      expect(created).toEqual([])
      expect(vfs.requests("dispatch", "execution")).toContainEqual({ action: "execution", session: "root", event: " Unit-Active " })
      expect(interruptedFirst).toBe(true)
      expect(vfs.requests("dispatch", "abandon")).toEqual([{ action: "abandon", outcome:"idle", attempt: "1", session: "root", dispatch: "root:c-unit-active", event: "unit-active", child: "child-active" }])

      const already = await vfs.run("dispatch_abandon", { unit: "unit-done" }, orchestrator)
      expect(already.content).toContain(prompt("directive.dispatch_abandon_already_returned", { dispatch: "root:c-unit-done" }))
      expect(vfs.log.interrupts).not.toContain("child-done")

      await expect(vfs.run("dispatch_abandon", { unit: "unknown-unit" }, orchestrator)).rejects.toThrow(prompt("refusal.vfs.dispatch_abandon_unknown", { unit: "unknown-unit" }))
      expect(vfs.requests("dispatch", "abandon")).toHaveLength(1)
    } finally { await vfs.stop() }
  })

  test("an unconfirmed stop remains linked and the next reconciliation finishes it automatically", async () => {
    let stopped = false
    const vfs = await startVfs({
      nativeCalls: { "root:r": "completed" },
      history: { executions: saved({ "root:r": { root: "root", unit: "qa", child: "child-r" } }) },
      wait: async () => { if (!stopped) throw new Error("host unreachable") },
    })
    try {
      const pendingMsg = (await vfs.run("dispatch_abandon", { unit: "qa" }, orchestrator)).content
      expect(pendingMsg).toBe(prompt("directive.dispatch_abandon_pending", {
        unit: "qa", dispatch: "root:r", session: "child-r", reason: "host unreachable", bound: "ceiling/concurrent-specialists",
      }))
      expect(vfs.requests("dispatch", "abandon")).toEqual([])
      expect(activeDispatches(vfs)).toEqual(["root:r"])
      await vfs.run("deliver_result", { result_ids: [4] }, { sessionID: "child-r", agent: RESULT_AGENT })
      expect(vfs.history.executions["root:r"].delivery).toEqual([4])
      stopped = true
      vfs.publish({ type: "session.idle", data: { sessionID: "child-r" } })
      expect(await until(() => !!vfs.history.executions["root:r"].settled)).toBe(true)
      expect(vfs.requests("dispatch", "cancel")).toHaveLength(1)
    } finally { await vfs.stop() }
  })

  test("a child deleted during the wait still requires an empty native job list", async () => {
    const vfs = await startVfs({
      nativeCalls: { "root:r": "completed" },
      history: { executions: saved({ "root:r": { root: "root", unit: "qa", child: "child-r" } }) },
      wait: async () => { throw { _tag: "SessionNotFoundError" } },
    })
    try {
      const res = await vfs.run("dispatch_abandon", { unit: "qa" }, orchestrator)
      expect(res.content).toContain(prompt("directive.dispatch_abandon_ok", { unit: "qa", dispatch: "root:r" }))
      expect(vfs.requests("dispatch", "abandon").at(-1)).toMatchObject({ outcome: "absent" })
    } finally { await vfs.stop() }
  })

  test("replacement between resolution and cancellation never retargets the new attempt", async () => {
    const vfs = await startVfs({
      history: { executions: saved({ "root:a": { root: "root", unit: "qa" } }) },
      respond: call => {
        if (call.command === "cancel") {
          vfs.history.executions["root:a"].settled = true
          Object.assign(vfs.history.executions, saved({
            "root:b": { root: "root", unit: "qa", attempt: "2", child: "new-child" },
          }))
        }
        return undefined
      },
    })
    try {
      const result = await vfs.run("dispatch_abandon", { unit: "qa" }, orchestrator)
      expect(result.content).toContain("root:a")
      expect(vfs.requests("dispatch", "cancel")).toEqual([
        { action: "cancel", session: "root", dispatch: "root:a", attempt: "1", event: "qa" },
      ])
      expect(vfs.requests("dispatch", "interrupt")).toEqual([])
      expect(activeDispatches(vfs)).toEqual(["root:b"])
      expect(vfs.history.executions["root:b"].cancelling).toBeFalsy()
    } finally { await vfs.stop() }
  })

  test("a lost progress event is recovered from running metadata; missing result metadata alone proves nothing", async () => {
    const vfs = await startVfs({
      history: { executions: saved({
        "root:a": { root: "root", unit: "qa" },
        "root:b": { root: "root", unit: "review" },
      }) },
      nativeCalls: { "root:a": "running", "root:b": "completed" },
      nativeMetadata: { "root:a": { sessionID: "child-a" } },
    })
    try {
      for (const unit of ["qa", "review"]) {
        expect((await vfs.run("dispatch_abandon", { unit }, orchestrator)).content).toContain(promptChunks("directive.dispatch_abandon_pending")[0])
      }
      expect(vfs.log.interrupts).toEqual(["child-a"])
      expect(activeDispatches(vfs)).toEqual(["root:a", "root:b"])
      await vfs.fire(vfs.tool, "execute.after", { ...finished(), id: "b", status: "error", error: { message: "failed" } })
      expect(activeDispatches(vfs)).toEqual(["root:a"])
      expect(vfs.requests("dispatch", "abandon")).toContainEqual(expect.objectContaining({ dispatch: "root:b", outcome: "nonstart" }))
    } finally { await vfs.stop() }
  })

  test("concurrent cancellations pin A even when its child is reused by B before the second confirmation", async () => {
    let release!: () => void
    const gate = new Promise<void>(resolve => { release = resolve })
    let waits = 0
    const vfs = await startVfs({
      history: { executions: saved({ "root:a": { root: "root", unit: "qa", child: "reused" } }) },
      wait: async () => { if (++waits === 1) await gate },
    })
    try {
      const first = vfs.run("dispatch_abandon", { unit: "qa" }, orchestrator)
      expect(await until(() => waits === 1)).toBe(true)
      await vfs.run("dispatch_abandon", { unit: "qa" }, orchestrator)
      expect(vfs.history.executions["root:a"].settled).toBe(true)
      Object.assign(vfs.history.executions, saved({ "root:b": { root: "root", unit: "qa", attempt: "2", child: "reused" } }))
      release()
      await first
      expect(activeDispatches(vfs)).toEqual(["root:b"])
      expect(vfs.requests("dispatch","execution").filter(r => !r.dispatch)).toHaveLength(2)
      for (const action of ["cancel","abandon","interrupt"]) {
        for (const request of vfs.requests("dispatch", action)) expect(request).toMatchObject({ dispatch: "root:a", attempt: "1" })
      }
    } finally { release(); await vfs.stop() }
  })

  test("progress associates an incomplete launch before the callback; a running launch never releases its slot", async () => {
    const vfs = await startVfs({
      nativeCalls: { "root:r": "running" },
      history: { executions: saved({ "root:r": { root: "root", unit: "qa" } }) },
    })
    try {
      expect((await vfs.run("dispatch_abandon", { unit: "qa" }, orchestrator)).content).toContain(promptChunks("directive.dispatch_abandon_pending")[0])
      vfs.publish({ type: "session.tool.progress", data: { sessionID: "root", id: "r", metadata: { sessionID: "late" } } })
      expect(await until(() => vfs.log.interrupts.includes("late"))).toBe(true)
      expect(activeDispatches(vfs)).toEqual(["root:r"])
      await vfs.fire(vfs.tool, "execute.after", { ...finished(), id: "r", status: "error", error: { message: "failed" } })
      expect(activeDispatches(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("lost events and idle with retained jobs are reconciled on restart; uncertain server identity never settles", async () => {
    const first = await startVfs({
      nativeCalls: { "root:r": "completed" }, nativeMetadata: { "root:r": { sessionID: "held" } },
      history: { executions: saved({ "root:r": { root: "root", unit: "qa" } }) },
      respond: call => call.command === "abandon" ? json({ ok: true }) : undefined,
    })
    try {
      expect((await first.run("dispatch_abandon", { unit: "qa" }, orchestrator)).content).toContain(promptChunks("directive.dispatch_abandon_pending")[0])
      expect(first.history.executions["root:r"]).toMatchObject({ child: "held", cancelling: true })
      expect(activeDispatches(first)).toEqual(["root:r"])
    } finally { await first.stop() }
    const second = await startVfs({
      history: { executions: first.history.executions },
      respond: call => call.command === "interrupt" ? { code: 1, err: "cannot confirm server identity" } : undefined,
    })
    try {
      expect(await until(() => second.errors.some(e => String(e).includes("cannot confirm server identity")))).toBe(true)
      expect(activeDispatches(second)).toEqual(["root:r"])
    } finally { await second.stop() }
    const third = await startVfs({ history: { executions: second.history.executions } })
    try {
      expect(await until(() => !!third.history.executions["root:r"].settled)).toBe(true)
      expect(third.log.interrupts).toEqual(["held"])
    } finally { await third.stop() }
  })

  test("dispatch_abandon completes synchronously when a cancelled background job settles and settles partial admissions immediately", async () => {
    let jobRunning = true
    const vfs = await startVfs({
      nativeCalls: { "root:r": "completed" },
      history: { executions: saved({
        "root:r": { root: "root", unit: "qa", child: "child-r" },
        "root:partial": { root: "root", unit: "unprepared", ready: false },
      }) },
      respond: call => {
        if (call.command === "interrupt") {
          setTimeout(() => {
            jobRunning = false
            vfs.publish({ type: "experimental.job.updated", data: { info: { id: "job-1", kind: "shell", sessionID: "child-r", status: "cancelled", time: { started: 1 }, shellID: "sh-1", command: "sleep 30" } } })
          }, 15)
        }
        if (call.command === "abandon" && call.request.dispatch === "root:r" && jobRunning) return json({ ok: true })
        return undefined
      },
    })
    try {
      const done = await vfs.run("dispatch_abandon", { unit: "qa" }, orchestrator)
      expect(done.content).toContain(prompt("directive.dispatch_abandon_ok", { unit: "qa", dispatch: "root:r" }))
      expect(vfs.history.executions["root:r"].settled).toBe(true)

      const partial = await vfs.run("dispatch_abandon", { unit: "unprepared" }, orchestrator)
      expect(partial.content).toContain(prompt("directive.dispatch_abandon_ok", { unit: "unprepared", dispatch: "root:partial" }))
      expect(vfs.history.executions["root:partial"].settled).toBe(true)
      expect(activeDispatches(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a busy cancelled child runs its wait in the background without blocking independent subagent admissions", async () => {
    let releaseBusyChild: (() => void) | undefined
    const vfs = await startVfs({
      nativeCalls: { "other-root:c": "completed" },
      history: { executions: saved({ "other-root:c": { root: "other-root", unit: "busy", child: "child-busy", cancelling: true } }) },
      wait: async (sessionID) => {
        if (sessionID === "child-busy") {
          await new Promise<void>(resolve => { releaseBusyChild = resolve })
        }
      },
    })
    try {
      await declareNone(vfs, "independent")
      const started = Date.now()
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "independent", agent: RESULT_AGENT }))
      expect(Date.now() - started).toBeLessThan(1_000)
      await declareNone(vfs, "independent-2")
      await vfs.fire(vfs.tool, "execute.before", { ...launch({ description: "independent-2", agent: RESULT_AGENT }), id: "call-2" })
      expect(vfs.requests("dispatch", "interrupt")).toHaveLength(1)
      expect(vfs.history.executions["other-root:c"].settled).toBeFalsy()
      expect(activeDispatches(vfs)).toEqual(expect.arrayContaining(["other-root:c", "root:call-1", "root:call-2"]))
      releaseBusyChild?.()
      expect(await until(() => Boolean(vfs.history.executions["other-root:c"].settled))).toBe(true)
    } finally {
      releaseBusyChild?.()
      await vfs.stop()
    }
  })

  test("a child already being waited on is stopped once when its caller is lost, and keeps its slot until it ends", async () => {
    const missing: string[] = []
    const releases: Array<() => void> = []
    const vfs = await startVfs({
      missing, history: { executions: saved({ "lost:r": { root: "lost", unit: "qa", child: "child-r" } }) },
      wait: () => new Promise<void>(resolve => { releases.push(resolve) }),
    })
    // Every session deletion reconciles before the core hears of it.
    const reconcile = async (deleted: string) => {
      const heard = vfs.requests("dispatch", "session_deleted").length
      vfs.publish({ id: `evt-${heard}`, created: 1, type: "session.deleted", data: { sessionID: deleted } })
      expect(await until(() => vfs.requests("dispatch", "session_deleted").length > heard)).toBe(true)
    }
    try {
      await reconcile("unrelated")
      expect(vfs.log.waits).toEqual(["child-r"])
      expect(vfs.log.interrupts).toEqual([])
      missing.push("lost")
      await reconcile("lost")
      await reconcile("unrelated")
      expect(vfs.log.interrupts).toEqual(["child-r"])
      expect(activeDispatches(vfs)).toEqual(["lost:r"])
      for (const release of releases) release()
      expect(await until(() => !!vfs.history.executions["lost:r"].settled)).toBe(true)
    } finally {
      for (const release of releases) release()
      await vfs.stop()
    }
  })

  test("a lost caller does not release its child until reconciliation confirms termination", async () => {
    const missing = ["lost"]
    const vfs = await startVfs({
      missing, history: { executions: saved({ "lost:r": { root: "lost", unit: "qa", child: "child-r" } }) },
      wait: async () => { throw new Error("host unreachable") },
    })
    try {
      await declareNone(vfs, "fresh")
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "fresh", agent: RESULT_AGENT }))
      expect(vfs.log.interrupts).toContain("child-r")
      expect(vfs.requests("dispatch", "abandon")).toEqual([])
      missing.push("child-r")
      await declareNone(vfs, "next")
      await vfs.fire(vfs.tool, "execute.before", { ...launch({ description: "next", agent: RESULT_AGENT }), id: "next" })
      expect(vfs.requests("dispatch", "abandon")).toContainEqual({ action: "abandon", outcome:"absent", attempt: "1", session: "lost", dispatch: "lost:r", event: "qa", child: "child-r" })
    } finally { await vfs.stop() }
  })

  test("repeated launch callbacks neither terminate nor credit another attempt", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await admitProducer(vfs)
      await vfs.fire(vfs.tool, "execute.after", finished())
      await vfs.fire(vfs.tool, "execute.after", finished())
      expect(vfs.requests("dispatch", "finish")).toEqual([])
      await vfs.run("deliver_result", { result_ids: [4], blocker: true }, { sessionID: "child-r", agent: RESULT_AGENT })
      expect(vfs.requests("dispatch", "deliver").at(-1)).toMatchObject({ result_ids: [4], blocker: true })
      await idleProducer(vfs)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "next", input: { description: "unit-r", agent: RESULT_AGENT, sessionID: "child-r" } })
      await vfs.fire(vfs.tool, "execute.after", finished())
      expect(vfs.history.executions["root:next"].delivery ?? []).toEqual([])
      expect(vfs.requests("dispatch", "finish")).toHaveLength(1)
      await vfs.run("deliver_result", { result_ids: [5] }, { sessionID: "child-r", agent: RESULT_AGENT })
      expect(vfs.history.executions["root:next"].delivery).toEqual([5])
      expect(vfs.history.executions["root:call-r"].delivery).toEqual([4])
    } finally { await vfs.stop() }
  })

  test("a continuation frees its slot when its child goes idle again", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await admitProducer(vfs)
      await vfs.fire(vfs.tool, "execute.after", finished())
      await vfs.run("deliver_result", { result_ids: [4], blocker: true }, { sessionID: "child-r", agent: RESULT_AGENT })
      await idleProducer(vfs)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "next", input: { description: "unit-r", agent: RESULT_AGENT, sessionID: "child-r" } })
      await vfs.fire(vfs.tool, "execute.after", { ...finished(), id: "next" })
      await vfs.run("deliver_result", { result_ids: [5] }, { sessionID: "child-r", agent: RESULT_AGENT })
      await idleProducer(vfs)
      expect(activeDispatches(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a producer learns the delivery call with its delegation", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      const system = await admitProducer(vfs)
      expect(system.map((entry) => entry.text)).toContain(prompt("context.deliver_result_reminder", { unit: "unit-r" }))
    } finally { await vfs.stop() }
  })

  test("a producer that delivered ends cleanly without a nudge", async () => {
    const vfs = await startVfs({ sessions: producerSessions, respond: acceptInputs })
    try {
      await admitProducer(vfs)
      const delivered = await vfs.run("deliver_result", { result_ids: [4, 5] }, { sessionID: "child-r", agent: RESULT_AGENT })
      expect(delivered.content).toBe(prompt("directive.deliver_result_ok", { count: "2" }))
      expect(vfs.requests("dispatch", "deliver")[0]).toMatchObject({ child:"child-r",dispatch:"root:call-r",attempt:"1",agent: RESULT_AGENT, result_ids: [4, 5] })
      await vfs.run("deliver_result", { result_ids: [6] }, { sessionID: "child-r", agent: RESULT_AGENT })
      const event = finished()
      await vfs.fire(vfs.tool, "execute.after", event)
      expect(event.result.content).toBe("Working in the background.")
      await idleProducer(vfs)
      expect(vfs.log.prompts).toEqual([])
      expect(vfs.requests("dispatch", "finish")).toHaveLength(1)
    } finally { await vfs.stop() }
  })

  test("a background producer stays in flight after its launch returns and settles when its child goes idle", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      await vfs.fire(vfs.session, "context", { tools: {}, sessionID: "child-r", agent: RESULT_AGENT, system: [] })
      const event = finished()
      await vfs.fire(vfs.tool, "execute.after", event)
      expect(event.result.content).toBe("Working in the background.")
      expect(vfs.log.prompts).toEqual([])
      expect(vfs.requests("dispatch", "finish")).toEqual([])
      vfs.publish({ id: "evt-child", created: 1, type: "session.idle", data: { sessionID: "child-r" } })
      await until(() => vfs.requests("dispatch", "finish").length > 0)
      expect(vfs.requests("dispatch", "finish")).toEqual([{ action: "finish", event: "unit-r", dispatch: "root:call-r", outcome:"idle", attempt:"1", session: "root", child:"child-r" }])
      expect(vfs.log.prompts).toEqual([])
      expect(Object.values(vfs.history.executions).filter((d)=>!d.settled)).toEqual([])
    } finally { await vfs.stop() }
  })

  // A retry of a unit runs in a new session; the session of the earlier
  // attempt, still around under the same title, never stands in for it.
  test("an earlier attempt's session neither credits a retry nor becomes its child", async () => {
    const sessions = { ...producerSessions, "child-r2": { parentID: "root", title: "unit-r" } }
    const vfs = await startVfs({ sessions, respond: acceptInputs })
    const old = { sessionID: "child-r", agent: RESULT_AGENT }
    try {
      await admitProducer(vfs)
      await vfs.run("deliver_result", { result_ids: [4] }, old)
      await vfs.fire(vfs.tool, "execute.after", finished())
      await idleProducer(vfs)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r2", input: { description: "unit-r", agent: RESULT_AGENT } })
      await vfs.fire(vfs.session, "context", { tools: {}, ...old, system: [] })
      await expect(vfs.run("deliver_result", { result_ids: [9] }, old)).rejects.toThrow(prompt("refusal.vfs.deliver_result_no_delegation"))
      await vfs.fire(vfs.session, "context", { tools: {}, sessionID: "child-r2", agent: RESULT_AGENT, system: [] })
      await vfs.fire(vfs.tool, "execute.after", { ...finished(), id: "call-r2", result: { content: "Working", metadata: { sessionID: "child-r2" } } })
      await idleProducer(vfs, "child-r2")
      expect(vfs.log.prompts).toEqual([])
      expect(Object.values(vfs.history.executions).filter((d)=>!d.settled)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a resumed session is the child of the delegation that names it", async () => {
    const vfs = await startVfs({ sessions: producerSessions, respond: acceptInputs })
    const child = { sessionID: "child-r", agent: RESULT_AGENT }
    try {
      await admitProducer(vfs)
      await vfs.fire(vfs.tool, "execute.after", { ...finished(), status: "error", error: { message: "failed" } })
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r2", input: { description: "unit-r", agent: RESULT_AGENT, sessionID: "child-r" } })
      await vfs.run("deliver_result", { result_ids: [5] }, child)
      const event = { ...finished(), id: "call-r2" }
      await vfs.fire(vfs.tool, "execute.after", event)
      expect(event.result.content).toBe("Working in the background.")
      await idleProducer(vfs)
    } finally { await vfs.stop() }
  })

  test("a child is learned when the host creates it, so one that dies before its first turn still ends its delegation", async () => {
    const vfs = await startVfs({ sessions: producerSessions })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      await vfs.fire(vfs.tool, "execute.after", finished())
      vfs.publish({ id: "evt-new", created: 1, type: "session.created", data: { sessionID: "child-r", agent: RESULT_AGENT, parentID: "root", title: "unit-r" } })
      await until(() => vfs.history.executions["root:call-r"]?.child === "child-r")
      vfs.callStatus("root:call-r","error")
      vfs.publish({ id: "evt-gone", created: 2, type: "session.deleted", data: { sessionID: "child-r" } })
      await until(() => vfs.requests("dispatch", "abandon").length > 0)
      expect(vfs.requests("dispatch", "abandon")).toEqual([{ action: "abandon", event: "unit-r", dispatch: "root:call-r", outcome:"idle", attempt:"1", session: "root", child:"child-r" }])
      expect(Object.values(vfs.history.executions).filter((d)=>!d.settled)).toEqual([])
    } finally { await vfs.stop() }
  })

  // After a restart nothing in memory remembers which sessions already ran a
  // delegation; a session created before the delegation was admitted is an
  // earlier one's all the same.
  test("a session created before the delegation was admitted is never its child", async () => {
    const sessions = {
      "child-old": { parentID: "root", title: "unit-r", time: { created: Date.now() - 60_000 } },
      "child-new": { parentID: "root", title: "unit-r", time: { created: Date.now() + 1 } },
    }
    const vfs = await startVfs({ sessions, respond: acceptInputs })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      await vfs.fire(vfs.session, "context", { tools: {}, sessionID: "child-old", agent: RESULT_AGENT, system: [] })
      await expect(vfs.run("deliver_result", { result_ids: [9] }, { sessionID: "child-old", agent: RESULT_AGENT })).rejects.toThrow(prompt("refusal.vfs.deliver_result_no_delegation"))
      await vfs.run("deliver_result", { result_ids: [4] }, { sessionID: "child-new", agent: RESULT_AGENT })
      const event = finished()
      await vfs.fire(vfs.tool, "execute.after", event)
      expect(event.result.content).toBe("Working in the background.")
    } finally { await vfs.stop() }
  })

  test("a background child still running after a restart keeps its slot until its turn ends", async () => {
    let release = () => {}
    const turn = new Promise<void>((resolve) => { release = resolve })
    const vfs = await startVfs({
      sessions: { ...producerSessions, "child-gone-r": { parentID: "root", title: "unit-g" } },
      missing: ["child-gone-r"],
      nativeCalls:{"old:1":"completed","old:2":"error"},
      wait: async (sessionID) => { if (sessionID === "child-r") await turn },
      history: { executions: saved({
        "old:1": { unit: "unit-r", root: "root", agent: RESULT_AGENT, child: "child-r" },
        "old:2": { unit: "unit-g", root: "root", agent: RESULT_AGENT, child: "child-gone-r" },
      }) },
    })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-n", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-n", input: { description: "unit-n", agent: RESULT_AGENT } })
      // The child the host no longer has is reconciled; the running one is not.
      expect(vfs.requests("dispatch", "uncertain")).toEqual([])
      await until(()=>!!vfs.history.executions["old:2"].settled)
      expect(activeDispatches(vfs)).toEqual(["old:1","root:call-n"])
      expect(vfs.requests("dispatch","abandon")).toEqual([{action:"abandon",event:"unit-g",dispatch:"old:2",outcome:"absent", attempt:"1",session:"root",child:"child-gone-r"}])
      release()
      await until(() => !!vfs.history.executions["old:1"].settled)
      expect(vfs.requests("dispatch", "finish")).toContainEqual({ action: "finish", event: "unit-r", dispatch: "old:1",outcome:"idle", attempt:"1",session: "root",child:"child-r" })
      expect(activeDispatches(vfs)).toEqual(["root:call-n"])
    } finally { await vfs.stop() }
  })

  test("a background watch that fails is taken up again by the next reconciliation", async () => {
    const missing: string[] = []
    const vfs = await startVfs({
      sessions: producerSessions, missing,
      wait: async () => { throw new Error("host unreachable") },
      history: { executions: saved({ "old:1": { unit: "unit-r", root: "root", agent: RESULT_AGENT, child: "child-r" } }) },
    })
    const delegate = async (unit: string) => {
      await vfs.run("dispatch_inputs", { work_unit_id: unit, result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: `call-${unit}`, input: { description: unit, agent: RESULT_AGENT } })
    }
    try {
      await delegate("unit-a")
      await until(() => vfs.errors.some(([label]) => label === "Takt native delegation reconciliation"))
      expect(vfs.requests("dispatch", "uncertain")).toEqual([])
      // By the next pass the host no longer has the child: a background launch
      // whose call left the caller's context can never go idle, so it settles.
      missing.push("child-r")
      await delegate("unit-b")
      await until(()=>!!vfs.history.executions["old:1"].settled)
      expect(vfs.requests("dispatch","finish")).toEqual([{action:"finish",event:"unit-r",dispatch:"old:1",outcome:"absent", attempt:"1",session:"root",child:"child-r"}])
      expect(activeDispatches(vfs)).toEqual(["root:call-unit-a","root:call-unit-b"])
    } finally { await vfs.stop() }
  })

  test("a resumed session runs the unit its new delegation names", async () => {
    const vfs = await startVfs({ sessions: producerSessions, respond: acceptInputs })
    try {
      await admitProducer(vfs)
      await vfs.fire(vfs.tool, "execute.after", { ...finished(), status: "error", error: { message: "failed" } })
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r-fix", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-fix", input: { description: "unit-r-fix", agent: RESULT_AGENT, sessionID: "child-r" } })
      const context = { tools: {}, sessionID: "child-r", agent: RESULT_AGENT, system: systemEntries() }
      await vfs.fire(vfs.session, "context", context)
      expect(context.system.map((part) => part.text)).toContain(prompt("context.invariants_none", { unit: "unit-r-fix" }))
    } finally { await vfs.stop() }
  })

  test("a top-level session's deliver_result has no delegation to credit and says so", async () => {
    const vfs = await startVfs({ respond: acceptInputs })
    try {
      const reply = await vfs.run("deliver_result", { result_ids: [3] }, { sessionID: "lent", agent: RESULT_AGENT })
      expect(reply.content).toBe(prompt("directive.deliver_result_lent_interface", { count: "1" }))
    } finally { await vfs.stop() }
  })

  test("a tool execution is counted against the unit of the delegation its session runs, by a call id unique to it", async () => {
    const vfs = await startVfs({ sessions: producerSessions, respond: acceptInputs })
    const ran = (sessionID: string, agent: string, id: string) => ({ tool: "read", sessionID, agent, id, status: "completed" })
    const activity = () => vfs.requests("obs", "ingest").filter((r) => r.event_class === "tool_activity")
    try {
      await admitProducer(vfs)
      await vfs.fire(vfs.tool, "execute.after", ran("root", ORCHESTRATOR, "t0"))
      await vfs.fire(vfs.tool, "execute.before", ran("child-r", RESULT_AGENT, "t1"))
      await vfs.fire(vfs.tool, "execute.after", ran("child-r", RESULT_AGENT, "t1"))
      await until(() => activity().length >= 2)
      const byCall = Object.fromEntries(activity().map((r) => [attrsOf(r.attributes).call_id, [r.session_id, r.work_unit_id]]))
      expect(byCall).toEqual({ "root:t0": ["root", ""], "child-r:t1": ["root", "unit-r"] })
    } finally { await vfs.stop() }
  })

  test("a script's event says how many calls it completed, whatever runs beside it", async () => {
    const vfs = await startVfs({ sessions: producerSessions, respond: acceptInputs })
    // script is a script's result as the host reports it, with the calls it made.
    const script = (id: string, metadata?: Record<string, unknown>) => ({ tool: "execute", codemode: false, sessionID: "child-r", agent: RESULT_AGENT, id, status: "completed", result: { metadata } })
    const made = (...statuses: string[]) => ({ toolCalls: statuses.map((status) => ({ tool: "read", status })) })
    const scripts = [
      script("two", made("completed", "completed")),
      script("mixed", made("error", "completed")),
      script("refused", made("error")),
      script("empty", made()),
      script("unlisted"),
    ]
    const activity = () => vfs.requests("obs", "ingest").filter((r) => r.event_class === "tool_activity")
    try {
      await admitProducer(vfs)
      // Every script is running before the first one ends.
      await Promise.all(scripts.map((event) => vfs.fire(vfs.tool, "execute.before", event)))
      await Promise.all(scripts.map((event) => vfs.fire(vfs.tool, "execute.after", event)))
      await until(() => activity().length >= scripts.length)
      const inner = Object.fromEntries(activity().map((r) => [attrsOf(r.attributes).call_id, attrsOf(r.attributes).inner_calls]))
      expect(inner).toEqual({ "child-r:two": 2, "child-r:mixed": 1, "child-r:refused": undefined, "child-r:empty": undefined, "child-r:unlisted": undefined })
    } finally { await vfs.stop() }
  })

  test("model usage is attributed to who ran in that session", async () => {
    const vfs = await startVfs({ sessions: producerSessions, respond: acceptInputs })
    // usage is a host usage event for sessionID; usageOf finds what was recorded for it.
    const usage = (id: string, sessionID: string) => ({ id, created: 1, type: "session.usage.updated",
      data: { sessionID, cost: 0.01, tokens: { input: 1, output: 1, reasoning: 0, cache: { read: 0, write: 0 } } } })
    const usageOf = (sessionID: string) => vfs.requests("obs", "ingest").find((r) => r.event_class === "model_usage" && r.session_id === sessionID)
    try {
      await admitProducer(vfs)
      vfs.publish(usage("u-child", "child-r"))
      vfs.publish(usage("u-root", "root"))
      await until(() => usageOf("child-r") !== undefined && usageOf("root") !== undefined)
      expect(usageOf("child-r")).toMatchObject({ agent: RESULT_AGENT, work_unit_id: "unit-r" })
      expect(usageOf("root")).toMatchObject({ agent: "harness", work_unit_id: "" })
    } finally { await vfs.stop() }
  })

  test("a delegation stays recorded until its end is", async () => {
    let recorded: unknown
    const holder: { vfs?: Awaited<ReturnType<typeof startVfs>> } = {}
    const vfs = await startVfs({ sessions: producerSessions, respond: (call) => {
      if (call.kind === "dispatch" && call.command === "finish") recorded = structuredClone(holder.vfs?.history.executions)
      return acceptInputs(call)
    } })
    holder.vfs = vfs
    try {
      await admitProducer(vfs)
      await vfs.run("deliver_result", { result_ids: [4] }, { sessionID: "child-r", agent: RESULT_AGENT })
      await vfs.fire(vfs.tool, "execute.after", finished())
      await idleProducer(vfs)
      expect(Object.keys(z.record(z.string(), z.unknown()).parse(recorded))).toEqual(["root:call-r"])
      expect(Object.values(vfs.history.executions).filter((d)=>!d.settled)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a deleted background child settles only with its exact terminal call", async () => {
    const missing:string[]=[]
    const vfs = await startVfs({ sessions: producerSessions,missing })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      await vfs.fire(vfs.session, "context", { tools: {}, sessionID: "child-r", agent: RESULT_AGENT, system: [] })
      await vfs.fire(vfs.tool, "execute.after", finished())
      missing.push("child-r");vfs.callStatus("root:call-r","error")
      vfs.publish({ id: "evt-gone", created: 1, type: "session.deleted", data: { sessionID: "child-r" } })
      await until(() => vfs.requests("dispatch", "abandon").length > 0)
      expect(vfs.requests("dispatch", "abandon")).toEqual([{ action: "abandon", event: "unit-r", dispatch: "root:call-r", outcome:"absent", attempt:"1", session: "root", child:"child-r" }])
      expect(Object.values(vfs.history.executions).filter((d)=>!d.settled)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a settled inherited delegation is not reconciled again over a later attempt", async () => {
    const vfs = await startVfs({
      nativeCalls:{"old:1":"completed"},
      sessions: producerSessions,
      history: { executions: saved({ "old:1": { unit: "unit-r", root: "root", agent: RESULT_AGENT, child: "child-r" } }) },
    })
    try {
      vfs.publish({ id: "evt-idle", created: 1, type: "session.idle", data: { sessionID: "child-r" } })
      await until(() => vfs.requests("dispatch", "finish").length > 0)
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })
      expect(vfs.requests("dispatch", "uncertain")).toEqual([])
      expect(vfs.requests("dispatch", "reconcile")).toEqual([])
      expect(activeDispatches(vfs)).toEqual(["root:call-r"])
    } finally { await vfs.stop() }
  })

  test("a launch the core refuses is not remembered", async () => {
    const vfs = await startVfs({ respond: (call) => call.kind === "dispatch" && call.command === "prepare" ? { code: 1, err: "unit already settled" } : undefined })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-r", result_ids: [] }, orchestrator)
      await expect(vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call-r", input: { description: "unit-r", agent: RESULT_AGENT } })).rejects.toThrow("unit already settled")
      expect(Object.values(vfs.history.executions).filter((d)=>!d.settled)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("no session going idle reaches GC", async () => {
    const vfs = await startVfs({ sessions: unitSessions })
    try {
      await vfs.fire(vfs.tool, "execute.after", { tool: "vfs_write", sessionID: "dispatch", id: "t1", agent: "dev" })
      vfs.publish({ id: "evt-leaf", created: 1, type: "session.idle", data: { sessionID: "dispatch" } })
      vfs.publish({ id: "evt-root", created: 2, type: "session.idle", data: { sessionID: "root" } })
      // Each idle handler's last IPC: the root resolves to no execution and
      // stops; the leaf resolves its unit, reconciles it and finishes it.
      const resolved = (child: string) => vfs.requests("dispatch", "resolve").some((r) => r.child === child)
      expect(await until(() => resolved("root"))).toBe(true)
      expect(await until(() => resolved("dispatch") && vfs.requests("dispatch", "finish").length > 0)).toBe(true)
      await sleep(SETTLE_STEP_MS)
      expect(vfs.calls.filter(call => call.kind === "gc")).toEqual([])
    } finally { await vfs.stop() }
  })
})

describe("launch uncertainty and stream loss", () => {
  const live = { "a:1": { unit: "u1", root: "rootA", agent: RESULT_AGENT }, "b:1": { unit: "u2", root: "rootB", agent: RESULT_AGENT }, "c:1": { unit: "u3", root: "rootC", settled: true } }
  const livenessEvents = (vfs: Awaited<ReturnType<typeof startVfs>>) =>
    vfs.requests("obs", "ingest").filter(r => r.event_class === "stream_liveness")
  const lost = () => [["u1", "rootA", "a:1"], ["u2", "rootB", "b:1"]].map(([unit, root, dispatch]) => ({ unit, root, dispatch }))

  const streamEnds: Array<[string, Error | undefined, string]> = [["ends", undefined, "eof"], ["fails", new Error("socket reset"), "disconnected"]]
  for (const [name, end, state] of streamEnds) {
    test(`a host event stream that ${name} marks each live execution unmonitored with state ${state}`, async () => {
      const vfs = await startVfs({ history: { executions: saved(live) } })
      try {
        vfs.endStream(end)
        await until(() => vfs.requests("dispatch", "unmonitored").length === 2 && livenessEvents(vfs).length === 2)
        expect(vfs.requests("dispatch", "unmonitored").map(r => ({ unit: r.event, root: r.session, dispatch: r.dispatch })))
          .toEqual(lost())
        expect(livenessEvents(vfs).map(r => ({ unit: r.work_unit_id, root: r.session_id, attributes: r.attributes })))
          .toEqual([{ unit: "u1", root: "rootA", attributes: { stream: "host_events", state } }, { unit: "u2", root: "rootB", attributes: { stream: "host_events", state } }])
        // Missing telemetry is neither completion nor failure of the agent.
        expect(["finish", "abandon", "uncertain", "reconcile"].flatMap(action => vfs.requests("dispatch", action))).toEqual([])
        expect(activeDispatches(vfs)).toEqual(["a:1", "b:1"])
      } finally { await vfs.stop() }
    })
  }

  test("closing the plugin marks each live execution unmonitored with state closed", async () => {
    const vfs = await startVfs({ history: { executions: saved(live) } })
    await vfs.stop()
    expect(vfs.requests("dispatch", "unmonitored").map(r => r.dispatch)).toEqual(["a:1", "b:1"])
    expect(livenessEvents(vfs).map(r => attrsOf(r.attributes).state)).toEqual(["closed", "closed"])
  })
})

describe("stream inactivity", () => {
  // SHORT_SILENCE_MS stands in for STREAM_INACTIVITY_MS so a silence can elapse in a test.
  const SHORT_SILENCE_MS = 8
  const live = { "a:1": { unit: "u1", root: "rootA", agent: RESULT_AGENT } }
  const withShortSilence = async (run: () => Promise<void>) => {
    const original = globalThis.setTimeout
    const restore = patchGlobal(globalThis, "setTimeout", (handler: () => void, ms?: number) =>
      original(handler, ms === STREAM_INACTIVITY_MS ? SHORT_SILENCE_MS : ms))
    try { await run() } finally { restore() }
  }
  const inactive = (vfs: Awaited<ReturnType<typeof startVfs>>) =>
    vfs.requests("obs", "ingest").filter(r => attrsOf(r.attributes).state === "inactive")
  const hostEvent = { type: "permission.replied", data: { requestID: "none", reply: "once" } }

  test("silence is observed once, a host event arms it again, and it never marks anything unmonitored or failed", async () => {
    await withShortSilence(async () => {
      const vfs = await startVfs({ history: { executions: saved(live) } })
      try {
        await until(() => inactive(vfs).length === 1)
        await sleep(SHORT_SILENCE_MS * 4)
        expect(inactive(vfs)).toHaveLength(1)
        expect(inactive(vfs)[0]).toMatchObject({ session_id: "rootA", work_unit_id: "u1", event_class: "stream_liveness", attributes: { stream: "host_events", state: "inactive" } })
        vfs.publish(hostEvent)
        await until(() => inactive(vfs).length === 2)
        await sleep(SHORT_SILENCE_MS * 4)
        expect(inactive(vfs)).toHaveLength(2)
        for (const action of ["unmonitored", "activity_unmonitored", "finish", "abandon", "uncertain", "reconcile"]) expect(vfs.requests("dispatch", action)).toEqual([])
        expect(activeDispatches(vfs)).toEqual(["a:1"])
      } finally { await vfs.stop() }
    })
  })

  test("losing the stream marks each open direct activity unmonitored, and never one that finished", async () => {
    const vfs = await startVfs({ history: { executions: saved(live) } })
    try {
      const activity = (id: string) => vfs.run("dispatch_activity_start", { activity_id: id }, orchestrator)
      await activity("open-1"); await activity("open-2"); await activity("done-1")
      await vfs.run("dispatch_activity_finish", { activity_id: "done-1", outcome: "completed" }, orchestrator)
      vfs.endStream(new Error("socket reset"))
      await until(() => vfs.requests("dispatch", "activity_unmonitored").length === 2)
      expect(vfs.requests("dispatch", "activity_unmonitored")).toEqual([
        { action: "activity_unmonitored", session: "root", activity_id: "open-1" },
        { action: "activity_unmonitored", session: "root", activity_id: "open-2" },
      ])
      for (const action of ["finish", "abandon"]) expect(vfs.requests("dispatch", action)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("an activity whose capturing instance is gone is marked unmonitored, and never one a live instance captures", async () => {
    const earlier = (id: string, owner: string) => ({ activity_id: id, session_id: "root", state: "in_flight", flight: "observed_running", owner })
    const vfs = await startVfs({ history: { leases: ["other-live"], activities: { "gone-1": earlier("gone-1", "crashed"), "live-1": earlier("live-1", "other-live") } } })
    try {
      vfs.endStream(new Error("socket reset"))
      await until(() => vfs.requests("dispatch", "activity_unmonitored").length === 1)
      await sleep(SHORT_SILENCE_MS * 4)
      expect(vfs.requests("dispatch", "activity_unmonitored")).toEqual([
        { action: "activity_unmonitored", session: "root", activity_id: "gone-1" },
      ])
      expect(vfs.history.activities["live-1"].flight).toBe("observed_running")
    } finally { await vfs.stop() }
  })

  test("a transient failure to read what is in flight is retried before the loss is reported", async () => {
    let failing = 0
    const vfs = await startVfs({
      history: { executions: saved(live) },
      respond: (call) => call.kind === "dispatch" && call.command === "executions" && failing-- > 0 ? { code: 1, err: "store busy" } : undefined,
    })
    try {
      failing = 1
      vfs.endStream(new Error("socket reset"))
      await until(() => vfs.requests("dispatch", "unmonitored").length === 1)
      expect(vfs.requests("dispatch", "unmonitored").map(r => r.dispatch)).toEqual(["a:1"])
    } finally { await vfs.stop() }
  })
})

describe("lost capture retry", () => {
  // SHORT_RENEWAL_MS stands in for the lease renewal interval so a renewal can
  // run in a test.
  const SHORT_RENEWAL_MS = 8
  test("a lost-capture write that fails is recorded on a later lease renewal while the stream is down", async () => {
    const original = globalThis.setInterval
    const restoreInterval = patchGlobal(globalThis, "setInterval", (handler: () => void, ms?: number) =>
      original(handler, ms === 30_000 ? SHORT_RENEWAL_MS : ms))
    let failing = true
    const vfs = await startVfs({
      history: { executions: saved({ "a:1": { unit: "u1", root: "rootA", agent: RESULT_AGENT } }) },
      respond: (call) => call.kind === "dispatch" && (call.command === "unmonitored" || call.command === "activity_unmonitored") && failing ? { code: 1, err: "store busy" } : undefined,
    })
    try {
      await vfs.run("dispatch_activity_start", { activity_id: "open-1" }, orchestrator)
      vfs.endStream(new Error("socket reset"))
      await until(() => vfs.requests("dispatch", "unmonitored").length === 1 && vfs.requests("dispatch", "activity_unmonitored").length === 1)
      failing = false
      await until(() => vfs.history.activities["open-1"]?.flight === "unmonitored" && vfs.requests("dispatch", "unmonitored").length >= 2)
      expect(vfs.history.activities["open-1"].flight).toBe("unmonitored")
      expect(vfs.requests("dispatch", "unmonitored").length).toBeGreaterThanOrEqual(2)
      expect(new Set(vfs.requests("dispatch", "unmonitored").map(r => r.dispatch))).toEqual(new Set(["a:1"]))
      for (const action of ["finish", "abandon"]) expect(vfs.requests("dispatch", action)).toEqual([])
    } finally { await vfs.stop(); restoreInterval() }
  })
})

describe("seat restoration", () => {
  let asked: Array<Record<string, unknown>> = []
  beforeEach(() => {
    asked = []
    assertPermission = answering(asked, () => "allow")
  })
  const launch = (input: Record<string, unknown>) => ({ tool: "subagent", sessionID: "root", id: "call-s", agent: ORCHESTRATOR, messageID: "m", input })
  const models = { [RESULT_AGENT]: { providerID: "p", id: "a" } }

  test("native retained references and explicit overrides name the same model and variant", () => {
    expect(modelName({ providerID: "p", id: "a", variant: "high" })).toBe(modelName("p/a#high"))
    expect(modelName({ providerID: "p", id: "a" })).toBe(modelName("p/a"))
  })

  test("a delegation forwards the orchestrator's rationale to its admission", async () => {
    const vfs = await startVfs({ models })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-s", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-s", agent: RESULT_AGENT, rationale: "needs a second opinion" }))
      expect(vfs.requests("dispatch", "prepare")[0]).toMatchObject({ rationale: "needs a second opinion" })
    } finally { await vfs.stop() }
  })

  test("every delegation reports the model it runs and its effective model before any override", async () => {
    const vfs = await startVfs({ models })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-s", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-s", agent: RESULT_AGENT }))
      expect(vfs.requests("dispatch", "prepare")[0]).toMatchObject({ model: "p/a", previous_model: "p/a" })
      expect(vfs.requests("dispatch", "prepare")[0]).not.toHaveProperty("seat_reason")
    } finally { await vfs.stop() }
  })

  test.each([
    ["new child inherits parent", undefined, {}, "p/parent"],
    ["new child uses configured model", undefined, models, "p/a"],
    ["same agent retains child model", RESULT_AGENT, models, "p/retained"],
    ["changed agent uses configured model", "another", models, "p/a"],
    ["changed agent without configuration retains child", "another", {}, "p/retained"],
  ])("%s", async (_name, agent, configuredModels, expected) => {
    const vfs = await startVfs({ models: configuredModels, sessions: {
      root: { model: { providerID: "p", id: "parent" } },
      retained: { parentID: "root", agent, model: { providerID: "p", id: "retained" } },
    } })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-s", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-s", agent: RESULT_AGENT, ...(agent ? { sessionID: "retained" } : {}) }))
      expect(vfs.requests("dispatch", "prepare")[0]).toMatchObject({ model: expected, previous_model: expected })
      expect(asked).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a continued child override is compared with its retained model, not its configuration", async () => {
    const vfs = await startVfs({ models, sessions: { retained: { parentID: "root", agent: RESULT_AGENT, model: { providerID: "p", id: "retained" } } } })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-s", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-s", agent: RESULT_AGENT, sessionID: "retained", model: "p/a", seat_reason: "retained model failed" }))
      expect(vfs.requests("dispatch", "prepare")[0]).toMatchObject({ model: "p/a", previous_model: "p/retained", seat_reason: "retained model failed" })
    } finally { await vfs.stop() }
  })

  test("an unproven model restores the seat only after the user approves it", async () => {
    const vfs = await startVfs({ models,
      respond: (call) => call.kind === "dispatch" && call.command === "prepare" && !z.object({ user_confirmed: z.boolean().optional() }).loose().parse(call.request).user_confirmed
        ? json({ ok: false, error_code: "seat_unproven_model", error: "seat/unproven-model: model p/b has completed no work in this session; with the user present, their approval admits it" }) : undefined })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-s", result_ids: [] }, orchestrator)
      await vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-s", agent: RESULT_AGENT, model: "p/b", seat_reason: "the instance timed out twice" }))
      expect(asked).toHaveLength(1)
      expect(asked[0]).toMatchObject({ action: `${CONFIRM}seat_restore`, resources: [RESULT_AGENT], metadata: { model: "p/b", reason: "the instance timed out twice" } })
      const prepared = vfs.requests("dispatch", "prepare")
      expect(prepared).toHaveLength(2)
      expect(prepared[1]).toMatchObject({ model: "p/b", previous_model: "p/a", seat_reason: "the instance timed out twice", user_confirmed: true })
    } finally { await vfs.stop() }
  })

  test("dispatch prepare classifies missing_claim telemetry from structured error_code", async () => {
    let refusal: Record<string, unknown> = { ok: false, error_code: "missing_claim", error: "no pending claim" }
    const vfs = await startVfs({
      models,
      respond: (call) => call.kind === "dispatch" && call.command === "prepare" ? json(refusal) : undefined,
    })
    try {
      await expect(vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-s", agent: RESULT_AGENT }))).rejects.toThrow("no pending claim")
      refusal = { ok: false, error: "call claim_assign in prose without code" }
      await expect(vfs.fire(vfs.tool, "execute.before", launch({ description: "unit-s", agent: RESULT_AGENT }))).rejects.toThrow("call claim_assign in prose without code")
      await until(() => vfs.requests("obs", "ingest").filter((r) => r.event_class === "dispatch" && attrsOf(r.attributes).decision === "refused").length >= 4)
      const reasons = vfs.requests("obs", "ingest")
        .filter((r) => r.event_class === "dispatch" && attrsOf(r.attributes).decision === "refused")
        .map((r) => attrsOf(r.attributes).reason_code)
      expect(reasons).toContain("missing_claim")
      expect(reasons).toContain("admission_denied")
    } finally { await vfs.stop() }
  })
})

describe("withoutIdentity", () => {
  test("leaves a substitute's composed prompt without its persona and soul", () => {
    const system = [{ type: "text", text: "BASELINE\n\nI am the architect.\n\nMy voice.\n\nOPERATIONS" }, { type: "text", text: "Work unit u." }]
    expect(withoutIdentity(system, ["I am the architect.", "My voice."]).map(part => part.text)).toEqual(["BASELINE\n\n\n\n\n\nOPERATIONS", "Work unit u."])
  })
})

describe("interlocutor switch", () => {
  // asked records each confirmation the harness raises; answer decides it.
  let asked: Array<Record<string, unknown>> = []
  let answer: "allow" | "deny" = "allow"
  beforeEach(() => {
    asked = []
    answer = "allow"
    assertPermission = answering(asked, () => answer)
  })
  const envelope = { result: "Standard", additional_context: "done", extra_artifacts: [], memory: [3] }
  const aborted = { ...envelope, result: "Aborted", additional_context: "ended" }
  const HANDOFF_NOTICE = "The interface is back from dev."
  const ABORT_NOTICE = "The interface is back from dev, whose lent session was aborted."
  const request = { target_agent: "dev", objective: "Ship it", requirements: [7], client: "unknown" }
  const lent = { child: { metadata: { takt_switch: "root" } } }
  const NO_HOLDER = "no interlocutor switch is active for this session; nothing to abort"
  const NOT_HOLDER = "session other is not the current interlocutor holder; abort the holder session instead"
  // core stands in for the execution history: it alone knows who holds the role.
  const core = () => {
    let holder: string | undefined
    return (call: Call): Reply | undefined => {
      if (call.kind !== "dispatch") return undefined
      const body = z.object({ child: z.string().optional() }).loose().parse(call.request)
      if (call.command === "switch") { holder = body.child; return { out: "{}" } }
      if (call.command === "handoff") { holder = undefined; return json({ envelope, artifact: { path: "PRD.md", present: false }, notice: HANDOFF_NOTICE }) }
      if (call.command === "session_deleted") {
        if (!holder || body.child !== holder) return json({ aborted: false })
        holder = undefined
        return json({ envelope: aborted, root: "root", child: body.child, notice: ABORT_NOTICE })
      }
      if (call.command !== "abort_switch") return undefined
      const target = body.child || holder
      if (!holder) return { code: 1, err: NO_HOLDER }
      if (target !== holder) return { code: 1, err: NOT_HOLDER }
      holder = undefined
      return json({ envelope: aborted, root: "root", child: target, notice: ABORT_NOTICE })
    }
  }

  test("only the root orchestrator switches, and no agent holds an abort", async () => {
    const vfs = await startVfs({ sessions: { leaf: { parentID: "root" } } })
    try {
      const leaf: Ctx = { sessionID: "leaf", agent: ORCHESTRATOR }
      await expect(vfs.run("dispatch_switch", request, leaf)).rejects.toThrow(prompt("refusal.vfs.root_orchestrator_only", { operation: "dispatch_switch" }))
      await expect(Promise.resolve().then(() => vfs.run("dispatch_abort_switch", { reason: "r" }, orchestrator))).rejects.toThrow("dispatch_abort_switch")
    } finally { await vfs.stop() }
  })

  test("an approval that arrives after the plugin stopped switches nothing", async () => {
    let approve = () => {}
    const pending = new Promise<void>((asking) => {
      assertPermission = () => { asking(); return new Promise<void>((approved) => { approve = approved }) }
    })
    const vfs = await startVfs({ respond: core() })
    try {
      const switched = vfs.run("dispatch_switch", request, orchestrator)
      await pending
      vfs.dispose()
      approve()
      await expect(switched).rejects.toMatchObject({ name: "AbortError" })
      expect(vfs.requests("dispatch", "switch")).toEqual([])
      expect(vfs.log.created).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a switch carries its requirement IDs to validation, the switch and the lent prompt", async () => {
    const vfs = await startVfs({ respond: core() })
    try {
      await vfs.run("dispatch_switch", { ...request, requirements: [7, 9] }, orchestrator)
      expect(vfs.requests("dispatch", "validate_switch")).toEqual([{ action: "validate_switch", session: "root", agent: "dev", requirements: [7, 9] }])
      expect(vfs.requests("dispatch", "switch")[0]).toMatchObject({ session: "root", child: "child", agent: "dev", requirements: [7, 9] })
      expect(vfs.log.prompts[0].text).toContain("#7, #9")
      expect(asked[0]).toMatchObject({ metadata: { requirements: "#7, #9" } })
    } finally { await vfs.stop() }
  })

  test("an empty requirement list is passed as stated", async () => {
    const vfs = await startVfs({ respond: core() })
    try {
      await vfs.run("dispatch_switch", { ...request, requirements: [] }, orchestrator)
      expect(vfs.requests("dispatch", "switch")[0]).toMatchObject({ requirements: [] })
    } finally { await vfs.stop() }
  })

  test("a switch the core would refuse is returned before the user is asked or a session is created", async () => {
    const vfs = await startVfs({ respond: (call) => call.kind === "dispatch" && call.command === "validate_switch" ? { code: 1, err: "entry 7 is not current" } : undefined })
    try {
      await expect(vfs.run("dispatch_switch", request, orchestrator)).rejects.toThrow("entry 7 is not current")
      expect(asked).toEqual([])
      expect(vfs.log.created).toEqual([])
      expect(vfs.requests("dispatch", "switch")).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a handoff the core would refuse is returned to the holder before the user is asked", async () => {
    const owner = core()
    const vfs = await startVfs({ sessions: lent, respond: (call) => call.kind === "dispatch" && call.command === "validate_handoff" ? { code: 1, err: "result 3 is not yours" } : owner(call) })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      asked = []
      const holder: Ctx = { sessionID: "child", agent: "dev" }
      await expect(vfs.run("dispatch_handoff", { result: "Standard", additional_context: "done", extra_artifacts: [], result_ids: [3] }, holder)).rejects.toThrow("result 3 is not yours")
      expect(vfs.requests("dispatch", "validate_handoff")).toEqual([{ action: "validate_handoff", session: "root", child: "child", result: "Standard", extra_artifacts: [], result_ids: [3] }])
      expect(asked).toEqual([])
      expect(vfs.requests("dispatch", "handoff")).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a switch the core refuses stops the child it created", async () => {
    const vfs = await startVfs({ respond: (call) => call.kind === "dispatch" && call.command === "switch" ? { code: 1, err: "no capacity" } : undefined })
    try {
      await expect(vfs.run("dispatch_switch", request, orchestrator)).rejects.toThrow("dispatch switch: no capacity")
      expect(vfs.log.created).toEqual([{ title: "Takt switch: dev", agent: "dev", metadata: { takt_switch: "root" }}])
      expect(vfs.log.interrupts).toEqual(["child"])
      expect(vfs.log.prompts).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a failed child prompt aborts that child so the holder is cleared", async () => {
    const vfs = await startVfs({ promptError: "prompt refused", respond: core() })
    try {
      await expect(vfs.run("dispatch_switch", request, orchestrator)).rejects.toThrow("prompt refused")
      expect(vfs.requests("dispatch", "abort_switch")).toEqual([{ action: "abort_switch", session: "root", child: "child", evidence: "the switched session could not be prompted", origin: "harness" }])
      expect(vfs.log.interrupts).toEqual(["child"])
    } finally { await vfs.stop() }
  })

  test("the incoming specialist receives its objective and requirements", async () => {
    const vfs = await startVfs({ respond: core() })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      expect(vfs.log.prompts[0].text).toEndWith("\nObjective: Ship it\nRequirements: Takt memory entries #7; read each with tools.takt_memory.read\nClient: unknown")
    } finally { await vfs.stop() }
  })

  test("a switch or handoff the user refuses changes nothing", async () => {
    const vfs = await startVfs({ sessions: lent, respond: core() })
    const caller = { ...orchestrator, messageID: "message", id: "tool-call" }
    try {
      answer = "deny"
      await expect(vfs.run("dispatch_switch", request, caller)).rejects.toThrow(`Permission denied: ${CONFIRM}interlocutor_switch`)
      expect(asked[0]).toMatchObject({ sessionID: "root", action: `${CONFIRM}interlocutor_switch`, resources: ["dev"], metadata: { objective: "Ship it" } })
      expect(vfs.log.created).toEqual([])
      expect(vfs.requests("dispatch", "switch")).toEqual([])
      answer = "allow"
      await vfs.run("dispatch_switch", request, caller)
      answer = "deny"
      const holder = { sessionID: "child", agent: "dev", messageID: "m", id: "t" }
      await expect(vfs.run("dispatch_handoff", { result: "Standard", additional_context: "done", extra_artifacts: [], result_ids: [3] }, holder)).rejects.toThrow(`Permission denied: ${CONFIRM}interlocutor_handoff`)
      expect(vfs.requests("dispatch", "handoff")).toEqual([])
      expect(vfs.log.interrupts).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a handoff returns the envelope to the root and ends the holder's turn", async () => {
    const vfs = await startVfs({ sessions: lent, respond: core() })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      const holder: Ctx = { sessionID: "child", agent: "dev" }
      expect((await vfs.run("dispatch_handoff", { result: "Standard", additional_context: "done", extra_artifacts: [], result_ids: [3] }, holder)).content).toBe("")
      expect(vfs.requests("dispatch", "handoff")[0]).toMatchObject({ session: "root", child: "child", agent: "dev", result_ids: [3] })
      expect(vfs.log.synthetics).toHaveLength(1)
      expect(vfs.log.synthetics[0].sessionID).toBe("root")
      expect(vfs.log.synthetics[0].text).toBe(HANDOFF_NOTICE)
      await until(() => vfs.log.interrupts.includes("child"))
      expect(vfs.log.interrupts).toEqual(["child"])
    } finally { await vfs.stop() }
  })

  test("the child is registered with the core between its creation and its first prompt", async () => {
    const stages: string[] = []
    const owner = core()
    const vfs = await startVfs({
      respond: (call) => {
        if (call.kind === "dispatch" && (call.command === "validate_switch" || call.command === "switch")) stages.push(`${call.command}:created=${vfs.log.created.length}:prompted=${vfs.log.prompts.length}`)
        return owner(call)
      },
    })
    try {
      await vfs.run("dispatch_switch", { ...request, requirements: [] }, orchestrator)
      expect(stages).toEqual(["validate_switch:created=0:prompted=0", "switch:created=1:prompted=0"])
      expect(vfs.requests("dispatch", "switch")).toEqual([{ action: "switch", session: "root", child: "child", agent: "dev", requirements: [] }])
      expect(vfs.log.prompts).toHaveLength(1)
    } finally { await vfs.stop() }
  })

  test("a lent session without a parent resolves its root through its history link, never its metadata", async () => {
    const vfs = await startVfs({ sessions: { child: { metadata: { takt_switch: "not-authority" } } }, history: { holders: { child: "root" } }, respond: core() })
    try {
      vfs.publish({ id: "evt-child", created: 1, type: "session.idle", data: { sessionID: "child" } })
      vfs.publish({ id: "evt-root", created: 2, type: "session.idle", data: { sessionID: "root" } })
      const resolved = (session: string) => vfs.requests("dispatch", "resolve").some((r) => r.child === session)
      expect(await until(() => resolved("child") && resolved("root"))).toBe(true)
      await sleep(SETTLE_STEP_MS * 10)
      expect(vfs.calls.filter((call) => call.kind === "gc")).toEqual([])

      await vfs.run("dispatch_handoff", { result: "Standard", additional_context: "done", extra_artifacts: [], result_ids: [3] }, { sessionID: "child", agent: "dev" })
      expect(vfs.requests("dispatch", "handoff")[0]).toMatchObject({ session: "root", child: "child" })
      expect(vfs.log.synthetics.at(-1)?.sessionID).toBe("root")
    } finally { await vfs.stop() }
  })

  test("a handoff the core refuses tells only the holder why", async () => {
    const owner = core()
    const refusal = "handoff denied: a completed result needs at least one entry ID"
    const vfs = await startVfs({ sessions: lent, respond: (call) => call.kind === "dispatch" && call.command === "handoff" ? { code: 1, err: refusal } : owner(call) })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      await expect(vfs.run("dispatch_handoff", { result: "Standard", additional_context: "done", extra_artifacts: [], result_ids: [] }, { sessionID: "child", agent: "dev" })).rejects.toThrow("needs at least one entry ID")
      expect(vfs.log.synthetics).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a lent session that dies is reported as aborted to the root", async () => {
    const vfs = await startVfs({ sessions: lent, respond: core() })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      vfs.publish({ id: "evt-dead", created: 2, type: "session.deleted", data: { sessionID: "child" } })
      await until(() => vfs.log.synthetics.length > 0)
      expect(vfs.requests("dispatch", "session_deleted")).toEqual([{ action: "session_deleted", child: "child" }])
      expect(vfs.log.synthetics[0]).toEqual({ sessionID: "root", text: ABORT_NOTICE })
    } finally { await vfs.stop() }
  })

  test("a deleted session that holds nothing is reported to the core and logs nothing", async () => {
    const vfs = await startVfs({ sessions: { other: { parentID: "root" } }, respond: core() })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      vfs.publish({ id: "evt-other", created: 1, type: "session.deleted", data: { sessionID: "other" } })
      await until(() => vfs.requests("dispatch", "session_deleted").length > 0)
      expect(vfs.requests("dispatch", "session_deleted")).toEqual([{ action: "session_deleted", child: "other" }])
      await new Promise((resolve) => setTimeout(resolve, 20))
      expect(vfs.errors).toEqual([])
      expect(vfs.log.synthetics).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a restarted plugin that cannot resolve the deleted session's root still reports it", async () => {
    const vfs = await startVfs({ sessions: {}, respond: core() })
    try {
      vfs.publish({ id: "evt-gone", created: 1, type: "session.deleted", data: { sessionID: "unknown" } })
      await until(() => vfs.requests("dispatch", "session_deleted").length > 0)
      expect(vfs.requests("dispatch", "session_deleted")).toEqual([{ action: "session_deleted", child: "unknown" }])
      expect(vfs.errors).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a failed abort report is logged, not thrown", async () => {
    const vfs = await startVfs({ sessions: lent, respond: (call) => call.kind === "dispatch" && call.command === "session_deleted" ? { code: 1, err: "core down" } : call.kind === "dispatch" && call.command === "switch" ? { out: "{}" } : undefined })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      vfs.publish({ id: "evt-dead", created: 1, type: "session.deleted", data: { sessionID: "child" } })
      await until(() => vfs.errors.length > 0)
      expect(vfs.errors[0][0]).toBe("Takt session_deleted")
      expect(vfs.log.synthetics).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a lent session whose scratch cleanup warns on stderr still returns the interface to the root", async () => {
    const vfs = await startVfs({
      sessions: lent,
      respond: (call) => {
        if (call.kind === "dispatch" && call.command === "switch") return { out: "{}" }
        if (call.kind === "dispatch" && call.command === "session_deleted") {
          return {
            code: 0,
            out: JSON.stringify({ envelope: aborted, root: "root", child: "child", notice: ABORT_NOTICE }),
            err: "session ended but scratch cleanup failed: permission denied",
          }
        }
        return undefined
      },
    })
    try {
      await vfs.run("dispatch_switch", request, orchestrator)
      vfs.publish({ id: "evt-dead", created: 1, type: "session.deleted", data: { sessionID: "child" } })
      await until(() => vfs.log.synthetics.length > 0 && vfs.errors.length > 0)
      expect(vfs.errors[0][0]).toBe("Takt dispatch session_deleted")
      expect(vfs.log.synthetics).toEqual([{ sessionID: "root", text: ABORT_NOTICE }])
    } finally { await vfs.stop() }
  })
})

describe("path ownership", () => {
  const edit = (resources: string[]): HookEvent => ({ action: "edit", effect: "allow", resources, sessionID: "dispatch", agent: "dev" })
  const read = (resources: string[]): HookEvent => ({ action: "read", effect: "allow", resources, sessionID: "dispatch", agent: "dev" })

  test("an unreadable ownership store denies both edits and reads", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => call.command === "path-guard" ? { code: 1, err: "store offline" } : undefined })
    try {
      const editEvent = edit([`${WORKSPACE}/src/a.ts`])
      await vfs.fire(vfs.permission, "evaluate", editEvent)
      expect(editEvent.effect).toBe("deny")
      expect(editEvent.message).toContain("store offline")

      const readEvent = read([`${WORKSPACE}/.env`])
      await vfs.fire(vfs.permission, "evaluate", readEvent)
      expect(readEvent.effect).toBe("deny")
      expect(readEvent.message).toContain("store offline")
      expect(readEvent.message).not.toContain("retry the edit")
    } finally { await vfs.stop() }
  })

  test("a held path is denied on edit however it is spelled, and settled claims hold nothing", async () => {
    const vfs = await startVfs({
      sessions: unitSessions,
      claims: [claim({ key: "idle", scope: ["src/free.ts"] }), claim({ key: "live", work_unit_id: "unit-b", active: true, scope: ["src/held.ts"] })],
    })
    try {
      const relative = edit(["./src/held.ts"])
      await vfs.fire(vfs.permission, "evaluate", relative)
      expect(relative.effect).toBe("deny")
      expect(relative.message).toContain(heldRefusal(claim({ key: "live", work_unit_id: "unit-b", active: true, scope: ["src/held.ts"] })))

      const specialist: HookEvent = { ...edit(["./src/held.ts"]), agent: "pm" }
      await vfs.fire(vfs.permission, "evaluate", specialist)
      expect(specialist.effect).toBe("deny")

      const free = edit([`${WORKSPACE}/src/free.ts`])
      await vfs.fire(vfs.permission, "evaluate", free)
      expect(free.effect).toBe("allow")

      const asked: HookEvent = { ...edit(["docs/brief.md"]), effect: "ask" }
      await vfs.fire(vfs.permission, "evaluate", asked)
      expect(asked.effect).toBe("ask")

      const blank = edit([""])
      await vfs.fire(vfs.permission, "evaluate", blank)
      expect(blank.effect).toBe("allow")
      expect(vfs.actions("vfs").filter((command) => command === "path-guard")).toHaveLength(4)
      expect(vfs.requests("vfs", "path-guard").every((request) => request.action === "edit")).toBe(true)
    } finally { await vfs.stop() }
  })

  test("path-guard evaluates reads and denies sensitive paths with the core refusal", async () => {
    const vfs = await startVfs({
      sessions: unitSessions,
      respond: (call) => {
        if (call.command !== "path-guard" || call.request.action !== "read") return undefined
        const resources = z.array(z.string()).parse(call.request.resources)
        if (resources.some((p) => p.endsWith("/.npmrc") && !p.startsWith(WORKSPACE))) {
          return call.request.caller_agent === ORCHESTRATOR
            ? json({ ok: false, error: 'scope denied: "~/.npmrc" is a sensitive path', error_code: "sensitive_path" })
            : { code: 1, err: 'scope denied: "~/.npmrc" is a sensitive path' }
        }
        return resources.some((p) => p.endsWith(".env"))
          ? { code: 1, err: 'scope denied: ".env" is a sensitive path; use declared non-secret inputs' }
          : undefined
      },
    })
    try {
      const secret = read([`${WORKSPACE}/.env`])
      await vfs.fire(vfs.permission, "evaluate", secret)
      expect(secret.effect).toBe("deny")
      expect(secret.message).toContain('".env" is a sensitive path')

      const plain = read([`${WORKSPACE}/README.md`])
      await vfs.fire(vfs.permission, "evaluate", plain)
      expect(plain.effect).toBe("allow")
      expect(vfs.requests("vfs", "path-guard")).toHaveLength(2)
      expect(vfs.requests("vfs", "path-guard").every((request) => request.action === "read")).toBe(true)

      // Only the orchestrator can put a sensitive read to the user, including home-only secrets.
      const approved = { ...read([`${WORKSPACE}/.env`]), effect: "ask", agent: ORCHESTRATOR }
      await vfs.fire(vfs.permission, "evaluate", approved)
      expect(approved.effect).toBe("ask")
      expect(vfs.requests("vfs", "path-guard")).toHaveLength(2)
      for (const agent of ["pm", "qa", "dev"]) {
        const requested = { ...approved, agent }
        await vfs.fire(vfs.permission, "evaluate", requested)
        expect(requested.effect).toBe("deny")
      }
      const homeOnlyOrch: HookEvent = { ...read(["~/.npmrc"]), effect: "allow", agent: ORCHESTRATOR, sessionID: "root" }
      await vfs.fire(vfs.permission, "evaluate", homeOnlyOrch)
      expect(homeOnlyOrch.effect).toBe("ask")
      expect(homeOnlyOrch.message).toContain('"~/.npmrc" is a sensitive path')
      for (const agent of ["pm", "qa", "dev"]) {
        const homeOnlyOther = { ...read(["~/.npmrc"]), effect: "allow", agent }
        await vfs.fire(vfs.permission, "evaluate", homeOnlyOther)
        expect(homeOnlyOther.effect).toBe("deny")
      }
    } finally { await vfs.stop() }
  })

  test("the orchestrator's sensitive edit goes to the user like its sensitive read; every other role is denied", async () => {
    const vfs = await startVfs({
      sessions: unitSessions,
      respond: (call) => call.command === "path-guard" && call.request.action === "edit" && z.array(z.string()).parse(call.request.resources).some((p) => p.endsWith("/.npmrc"))
        ? (call.request.caller_agent === ORCHESTRATOR
          ? json({ ok: false, error: 'scope denied: "~/.npmrc" is a sensitive path', error_code: "sensitive_path" })
          : { code: 1, err: 'scope denied: "~/.npmrc" is a sensitive path' })
        : undefined,
    })
    try {
      const approved = { ...edit([`${WORKSPACE}/.env`]), effect: "ask", agent: ORCHESTRATOR }
      await vfs.fire(vfs.permission, "evaluate", approved)
      expect(approved.effect).toBe("ask")
      // The edit still runs the guard, so a claimed path stays off-limits.
      expect(vfs.requests("vfs", "path-guard")).toHaveLength(1)
      const homeOnlyOrch: HookEvent = { ...edit(["~/.npmrc"]), agent: ORCHESTRATOR, sessionID: "root" }
      await vfs.fire(vfs.permission, "evaluate", homeOnlyOrch)
      expect(homeOnlyOrch.effect).toBe("ask")
      expect(homeOnlyOrch.message).toContain('"~/.npmrc" is a sensitive path')
      for (const agent of ["pm", "qa", "dev"]) {
        const other: HookEvent = { ...edit(["~/.npmrc"]), agent }
        await vfs.fire(vfs.permission, "evaluate", other)
        expect(other.effect).toBe("deny")
      }
    } finally { await vfs.stop() }
  })

  test("autonomous approvals bypass sensitive_path ask for orchestrator only while keeping claimed_path and specialist denies", async () => {
    const previous = process.env.TAKT_APPROVALS
    const vfs = await startVfs({
      sessions: unitSessions,
      claims: [claim({ key: "live", work_unit_id: "unit-b", active: true, scope: ["src/held.ts"] })],
      respond: (call) => {
        if (call.command !== "path-guard") return undefined
        const resources = z.array(z.string()).parse(call.request.resources)
        if (resources.some((p) => p.endsWith("/.npmrc"))) {
          return json({ ok: false, error: 'scope denied: "~/.npmrc" is a sensitive path', error_code: "sensitive_path" })
        }
        return undefined
      },
    })
    try {
      for (const mode of [undefined, "guided"]) {
        if (mode === undefined) delete process.env.TAKT_APPROVALS
        else process.env.TAKT_APPROVALS = mode
        const orchRead: HookEvent = { ...read(["~/.npmrc"]), agent: ORCHESTRATOR, sessionID: "root" }
        await vfs.fire(vfs.permission, "evaluate", orchRead)
        expect(orchRead.effect).toBe("ask")
        const orchEdit: HookEvent = { ...edit(["~/.npmrc"]), agent: ORCHESTRATOR, sessionID: "root" }
        await vfs.fire(vfs.permission, "evaluate", orchEdit)
        expect(orchEdit.effect).toBe("ask")
      }

      process.env.TAKT_APPROVALS = "autonomous"
      const orchReadAuto: HookEvent = { ...read(["~/.npmrc"]), agent: ORCHESTRATOR, sessionID: "root" }
      await vfs.fire(vfs.permission, "evaluate", orchReadAuto)
      expect(orchReadAuto.effect).toBe("allow")

      const orchEditAuto: HookEvent = { ...edit(["~/.npmrc"]), agent: ORCHESTRATOR, sessionID: "root" }
      await vfs.fire(vfs.permission, "evaluate", orchEditAuto)
      expect(orchEditAuto.effect).toBe("allow")

      const orchClaimed: HookEvent = { ...edit(["./src/held.ts"]), agent: ORCHESTRATOR, sessionID: "root" }
      await vfs.fire(vfs.permission, "evaluate", orchClaimed)
      expect(orchClaimed.effect).toBe("deny")

      for (const agent of ["pm", "qa", "dev"]) {
        const specialistRead: HookEvent = { ...read(["~/.npmrc"]), agent }
        await vfs.fire(vfs.permission, "evaluate", specialistRead)
        expect(specialistRead.effect).toBe("deny")
      }
    } finally {
      if (previous === undefined) delete process.env.TAKT_APPROVALS
      else process.env.TAKT_APPROVALS = previous
      await vfs.stop()
    }
  })
})

describe("claims and consolidation", () => {
  // An assignment never resolves retained staged work on the side: release,
  // discard, consolidation and staged edits stay separate owner operations.
  const SIDE_RESOLUTIONS = ["release", "discard", "consolidate", "op"]
  const sideResolutions = (vfs: Awaited<ReturnType<typeof startVfs>>) => vfs.actions("vfs").filter((command) => SIDE_RESOLUTIONS.includes(command))
  // discardPromises are the sentences that announce a discard without negating
  // it; naming the explicit vfs_discard tool is not a promise.
  const discardPromises = (text: string) => text.split(/(?<=[.;!?])\s+|\n+/)
    .filter((sentence) => /\bdiscard(s|ed|ing)?\b/i.test(sentence) && !/\b(no|not|never|nothing|neither|nor)\b|n't/i.test(sentence))
  test("releasing a claim leaves every decision to the core", async () => {
    let ended = false
    const vfs = await startVfs({
      respond: (call) => call.command === "release" && !ended ? json({ ok: false, error: "unit still running" }) : undefined,
    })
    try {
      await expect(vfs.run("claim_release", { key: "k-active" }, orchestrator)).rejects.toThrow()
      ended = true
      await vfs.run("claim_release", { key: "k-active" }, orchestrator)
      expect(vfs.actions("vfs")).toEqual(["release", "release"])
      expect(vfs.requests("vfs", "release")).toEqual([1, 2].map(() => ({
        session_id: "root", caller_session: "root", caller_agent: ORCHESTRATOR, key: "k-active",
      })))
    } finally { await vfs.stop() }
  })

  test("a limit exception is recorded only once the user accepts it", async () => {
    const created: Array<Record<string, unknown>> = []
    assertPermission = answering(created, () => created.length === 1 ? "allow" : "deny")
    const vfs = await startVfs({ sessions: unitSessions })
    const caller = { ...orchestrator, messageID: "message", id: "tool-call" }
    const exception = { bound: "budget/unplanned-units", allowance: 1, evidence: "four units are pending" }
    try {
      expect(vfs.schema("dispatch_exception")?.properties?.bound).toMatchObject({ enum: expect.arrayContaining(["budget/unplanned-units"]) })
      await vfs.run("dispatch_exception", exception, caller)
      expect(created[0]).toMatchObject({ sessionID: "root", action: `${CONFIRM}dispatch_exception`, metadata: { bound: "budget/unplanned-units", allowance: "1", evidence: "four units are pending" } })
      expect(vfs.requests("dispatch", "exception")).toEqual([{ action: "exception", session: "root", bound: "budget/unplanned-units", allowance: 1 }])
      expect(vfs.requests("dispatch", "validate_exception")).toHaveLength(1)
      await expect(vfs.run("dispatch_exception", exception, caller)).rejects.toThrow(`Permission denied: ${CONFIRM}dispatch_exception`)
      expect(vfs.requests("dispatch", "exception")).toHaveLength(1)
      await expect(vfs.run("dispatch_exception", exception, { sessionID: "dispatch", agent: ORCHESTRATOR })).rejects.toThrow(prompt("refusal.vfs.root_orchestrator_only", { operation: "dispatch_exception" }))
    } finally { await vfs.stop() }
  })

  test("an exception the core refuses is returned to the agent without asking the user", async () => {
    const created: Array<Record<string, unknown>> = []
    assertPermission = answering(created, () => "allow")
    const vfs = await startVfs({ respond: (call) => call.command === "validate_exception" ? json({ ok: false, error: "no recovery is open for objective obj1" }) : undefined })
    try {
      await expect(vfs.run("dispatch_exception", { bound: "recovery/actions", objective: "obj1", allowance: 1, evidence: "ev" }, { ...orchestrator, id: "tool-call" })).rejects.toThrow("no recovery is open")
      expect(created).toEqual([])
      expect(vfs.requests("dispatch", "exception")).toEqual([])
    } finally { await vfs.stop() }
  })

  test("claim_assign with an author key asks to keep the staged work", async () => {
    const vfs = await startVfs()
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-a", result_ids: [] }, orchestrator)
      await vfs.run("claim_assign", { work_unit_id: "unit-a", agent: "dev", scope: ["a.go", "b.go"], author_key: "author-key" }, orchestrator)
      expect(vfs.requests("vfs", "assign")).toEqual([expect.objectContaining({ author_key: "author-key", scope: ["a.go", "b.go"] })])
      expect(sideResolutions(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("an assignment overlapping nothing goes to the owner alone and leaves other staged work untouched", async () => {
    const vfs = await startVfs({ claims: [claim({ key: "other", work_unit_id: "unit-b", staged: true, scope: ["src/b.go"] })] })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-a", result_ids: [] }, orchestrator)
      await vfs.run("claim_assign", { work_unit_id: "unit-a", agent: "dev", scope: ["src/a.go"] }, orchestrator)
      expect(vfs.requests("vfs", "assign")).toEqual([{ session_id: "root", caller_session: "root", caller_agent: ORCHESTRATOR, work_unit_id: "unit-a", agent_id: "dev", specialist: "dev", scope: ["src/a.go"] }])
      expect(sideResolutions(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test.each([
    ["same-root", "root", "unit-b"],
    ["other-root", "old-root", "unit-old"],
  ])("a %s overlap without author_key surfaces the owner's refusal, resolves nothing, and the named key continues the work", async (_, root, unit) => {
    const retained = ["src/a.go", "src/b.go"]
    const refusal = `assign refused: src/a.go is retained by author_key held of work unit ${unit}; continue it with claim_assign author_key held and scope ${retained.join(", ")}`
    const vfs = await startVfs({
      claims: [claim({ key: "held", root_session_id: root, work_unit_id: unit, staged: true, scope: retained })],
      respond: (call) => call.kind === "vfs" && call.command === "assign" && !call.request.author_key ? { code: 1, err: refusal } : undefined,
    })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-a", result_ids: [] }, orchestrator)
      await expect(vfs.run("claim_assign", { work_unit_id: "unit-a", agent: "dev", scope: ["src/a.go"] }, orchestrator)).rejects.toThrow(refusal)
      expect(vfs.requests("vfs", "assign")).toEqual([expect.objectContaining({ work_unit_id: "unit-a", scope: ["src/a.go"] })])
      expect(vfs.requests("vfs", "assign")[0]).not.toHaveProperty("author_key")
      expect(sideResolutions(vfs)).toEqual([])

      await vfs.run("claim_assign", { work_unit_id: "unit-a", agent: "dev", scope: retained, author_key: "held" }, orchestrator)
      expect(vfs.requests("vfs", "assign")[1]).toEqual(expect.objectContaining({ work_unit_id: "unit-a", scope: retained, author_key: "held" }))
      expect(vfs.requests("vfs", "assign")).toHaveLength(2)
      expect(sideResolutions(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("claim_assign's description states the overlap refusal and promises no discard", async () => {
    const vfs = await startVfs()
    try {
      const text = vfs.description("claim_assign") ?? ""
      expect(text).toContain("author_key")
      expect(text).toMatch(/refus|reject/i)
      expect(discardPromises(text)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("the orchestrator's context keeps an earlier root's retained claim by key and paths, promising no discard", async () => {
    const vfs = await startVfs({ claims: [claim({ key: "old-key", root_session_id: "old-root", work_unit_id: "unit-old", staged: true, scope: ["src/a.go", "src/b.go"] })] })
    try {
      const event = { tools: Object.fromEntries([...VFS_TOOL_NAMES, "claim_assign"].map((name) => [name, {}])), sessionID: "root", agent: ORCHESTRATOR, system: systemEntries() }
      await vfs.fire(vfs.session, "context", event)
      const text = event.system.map((part) => part.text).join("\n")
      for (const fact of ["old-key", "src/a.go", "src/b.go", "author_key", '"staged":true']) expect(text).toContain(fact)
      for (const passage of promptChunks("context.prior_claims")) expect(text).toContain(passage)
      expect(discardPromises(text)).toEqual([])
    } finally { await vfs.stop() }
  })

  test("context.execution_mode_autonomous is injected for orchestrator only when TAKT_APPROVALS=autonomous", async () => {
    const previous = process.env.TAKT_APPROVALS
    const vfs = await startVfs()
    const expected = prompt("context.execution_mode_autonomous")
    try {
      for (const mode of [undefined, "guided"]) {
        if (mode === undefined) delete process.env.TAKT_APPROVALS
        else process.env.TAKT_APPROVALS = mode
        const orchEvent = { tools: {}, sessionID: "root", agent: ORCHESTRATOR, system: systemEntries() }
        await vfs.fire(vfs.session, "context", orchEvent)
        expect(orchEvent.system.map((part) => part.text)).not.toContain(expected)
      }

      process.env.TAKT_APPROVALS = "autonomous"
      const orchEvent = { tools: {}, sessionID: "root", agent: ORCHESTRATOR, system: systemEntries() }
      await vfs.fire(vfs.session, "context", orchEvent)
      expect(orchEvent.system.map((part) => part.text)).toContain(expected)

      const specialistEvent = { tools: {}, sessionID: "child", agent: "pm", system: systemEntries() }
      await vfs.fire(vfs.session, "context", specialistEvent)
      expect(specialistEvent.system.map((part) => part.text)).not.toContain(expected)
    } finally {
      if (previous === undefined) delete process.env.TAKT_APPROVALS
      else process.env.TAKT_APPROVALS = previous
      await vfs.stop()
    }
  })

  test("a claim carries no invariants, so it is assigned before or after its unit's inputs", async () => {
    const vfs = await startVfs({ respond: (call) => call.kind === "dispatch" && call.command === "inputs" ? { out: "{}" } : undefined })
    try {
      await vfs.run("claim_assign", { work_unit_id: "unit-a", agent: "dev", scope: ["a.go"] }, orchestrator)
      await vfs.run("dispatch_inputs", { work_unit_id: "unit-a", result_ids: [7, 8] }, orchestrator)
      expect(vfs.requests("vfs", "assign")).toHaveLength(1)
      expect(vfs.requests("vfs", "assign")[0]).not.toHaveProperty("invariants")
      expect(vfs.history.inputs.get("root\0unit-a")).toEqual([7,8])
    } finally { await vfs.stop() }
  })

  const verifierGrants = [
    { action: "*", resource: "*", effect: "deny" },
    ...["vfs_bind", "vfs_read", "vfs_verify"].map((name) => ({ action: name, resource: name, effect: "allow" })),
  ]
  const gateContext = () => ({ tools: Object.fromEntries(["vfs_bind", "vfs_read", "vfs_verify"].map((name) => [name, {}])), sessionID: "verify-child", agent: "verify", system: systemEntries() })

  test("a verifier gate arrives bound through one adoption, with each author's files and any adoption error listed", async () => {
    const vfs = await startVfs({
      sessions: { "verify-child": { parentID: "root", title: "gate" } },
      permissions: { verify: verifierGrants },
      history:{executions:saved({"gate-run":{root:"root",unit:"gate",agent:"verify",child:"verify-child"}})},
      claims: [{ key: "gate-key", root_session_id: "root", work_unit_id: "gate", agent_id: "verify", target_instance: "verify", pending: true, scope: [], author_key: "author-key" }],
      respond: (call) => call.command === "adopt-gates" ? json({ ok: true, gates: [
        { key: "gate-key", author_key: "author-key", scope: ["src/a.go", "src/b.go"] },
        { key: "gate-other", author_key: "author-other", scope: ["src/c.go"], error: "author-other was superseded" },
      ] }) : undefined,
    })
    try {
      const event = gateContext()
      await vfs.fire(vfs.session, "context", event)
      expect(vfs.requests("vfs", "adopt-gates")).toEqual([{ session_id: "root", caller_session: "verify-child", caller_agent: "verify", work_unit_id: "gate" }])
      expect(vfs.actions("vfs")).not.toContain("bind")
      expect(Object.keys(event.tools)).toEqual(["vfs_read", "vfs_verify"])
      expect(event.system.map(part=>part.text).join("\n")).toContain(prompt("context.gate_line", { author_key: "author-key", scope: "src/a.go, src/b.go", refusal: "" }))
      expect(event.system.map(part=>part.text).join("\n")).toContain(prompt("context.gate_line", {
        author_key: "author-other", scope: "src/c.go", refusal: prompt("context.gate_refusal_suffix", { error: "author-other was superseded" }),
      }))
    } finally { await vfs.stop() }
  })

  test("a gate's read names the files the core reports as read under an earlier author state", async () => {
    const reviewer: Ctx = { sessionID: "verify-child", agent: "verify" }
    let outdated: string[] | undefined
    const vfs = await startVfs({
      sessions: { "verify-child": { parentID: "root", title: "gate" } },
      respond: (call) => call.command === "op" ? json({ ok: true, revision: 2, delta_hash: "h2", content: `content of ${call.request.path}`, outdated_paths: outdated ?? [] }) : undefined,
    })
    try {
      expect((await vfs.run("vfs_read", { path: "a.go" }, reviewer)).content).toBe("content of a.go")
      outdated = ["b.go", "c.go"]
      const moved = (await vfs.run("vfs_read", { path: "d.go", author_key: "author-key" }, reviewer)).content
      expect(moved).toContain(prompt("directive.vfs_read_outdated", { paths: "b.go, c.go" }))
      expect(moved).toEndWith("content of d.go")
      expect(vfs.requests("vfs", "op")).toEqual([
        expect.objectContaining({ action: "read", path: "a.go" }),
        expect.objectContaining({ action: "read", path: "d.go", author_key: "author-key" }),
      ])
      expect(vfs.requests("vfs", "op")[0]).not.toHaveProperty("author_key")
    } finally { await vfs.stop() }
  })

  test("a staged read is handed over whole, outside the host's tool-output cap", async () => {
    const reviewer: Ctx = { sessionID: "verify-child", agent: "verify" }
    const big = "x".repeat(OVER_HOST_OUTPUT_CAP)
    const vfs = await startVfs({
      sessions: { "verify-child": { parentID: "root", title: "gate" } },
      respond: (call) => call.command === "op" ? json({ ok: true, revision: 1, delta_hash: "h1", content: big, outdated_paths: [] }) : undefined,
    })
    try {
      const read = await vfs.run("vfs_read", { path: "big.js" }, reviewer)
      expect(read.content).toBe(big)
      expect(read.metadata).toEqual({ truncated: false })
    } finally { await vfs.stop() }
  })

  describe("vfs_inspect", () => {
    const analyst: Ctx = { sessionID: "analyst-child", agent: "analyst" }
    const sessions = { "analyst-child": { parentID: "root", title: "inspect" } }

    test("forwards its filters and page to the offline CLI without stdin", async () => {
      const vfs = await startVfs({ sessions, respond: (call) => call.kind === "vfs" && call.command === "history" ? { out: "page" } : undefined })
      try {
        const page = await vfs.run("vfs_inspect", { source: "history", session: "root", unit: "unit-a", after: 3, limit: 10 }, analyst)
        expect(page.content).toBe("page")
        const [call] = vfs.calls.filter((c) => c.kind === "vfs" && c.command === "history")
        expect(call.argv.slice(3)).toEqual(["--workspace", WORKSPACE, "--session", "root", "--unit", "unit-a", "--after", "3", "--limit", "10"])
        expect(call.options).toMatchObject({ stdin: "ignore" })
      } finally { await vfs.stop() }
    })

    test("refuses a source that is neither journal nor history", async () => {
      const vfs = await startVfs({ sessions })
      try {
        // The host decodes every call with the declared input before execute runs, so the schema is where the source is refused.
        expect(() => vfs.decode("vfs_inspect", { source: "events" })).toThrow('Expected "journal" | "history"')
        expect(vfs.decode("vfs_inspect", { source: "journal" })).toEqual({ source: "journal" })
      } finally { await vfs.stop() }
    })

    test("relays the CLI refusal with its exit code", async () => {
      const vfs = await startVfs({ sessions, respond: (call) => call.kind === "vfs" && call.command === "journal" ? { code: 2, err: "vfs: --limit between 1 and 500" } : undefined })
      try {
        await expect(vfs.run("vfs_inspect", { source: "journal", limit: 0 }, analyst)).rejects.toThrow("takt-ai vfs journal exited 2: vfs: --limit between 1 and 500")
      } finally { await vfs.stop() }
    })

    test("advertises the page bound the core serves", async () => {
      const vfs = await startVfs({ sessions })
      try {
        expect(vfs.schema("vfs_inspect")?.properties?.limit).toMatchObject({ minimum: 1, maximum: contracts.inspect_page_limit })
      } finally { await vfs.stop() }
    })
  })

  test("a verdict the core refuses reaches the verifier unchanged", async () => {
    const reviewer: Ctx = { sessionID: "verify-child", agent: "verify" }
    const refusal = "read the author's files again with vfs_read and attach the verdict again"
    const vfs = await startVfs({
      sessions: { "verify-child": { parentID: "root", title: "gate" } },
      respond: (call) => call.command === "verify" ? json({ ok: false, error: refusal }) : undefined,
    })
    try {
      await expect(vfs.run("vfs_verify", { author_key: "author-key", pass: true, finding: "holds" }, reviewer)).rejects.toThrow(new RegExp(`^${refusal}$`))
      expect(vfs.requests("vfs", "verify")).toEqual([{ session_id: "root", caller_session: "verify-child", caller_agent: "verify",
        call_id: expect.any(String), author_key: "author-key", pass: true, finding: "holds" }])
    } finally { await vfs.stop() }
  })

  for (const count of [1, 2]) test(`one delegation prepares ${count} authors and its retry in CodeMode`, async () => {
    const authors = Array.from({ length: count }, (_, index) => `author-${index}`)
    const claims: Record<string, unknown>[] = authors.map(author => ({
      key: author, root_session_id: "root", work_unit_id: `writer-${author}`,
      agent_id: "dev", target_instance: "dev", active: true, scope: [`${author}.go`],
    }))
    let generation = 0
    const reviewer = { sessionID: "verify-child", agent: "verify" }
    const vfs = await startVfs({
      sessions: { "verify-child": { parentID: "root", title: "gate" } },
      permissions: { verify: verifierGrants }, claims,
      respond: call => {
        if (call.kind !== "vfs") return undefined
        if (call.command === "adopt-gates") {
          return json({ ok: true, gates: authors.map(author => ({ key: `gate-${generation}-${author}`, author_key: author, scope: [`${author}.go`] })) })
        }
        return undefined
      },
    })
    try {
      expect(() => vfs.run("claim_assign_verifier", {}, orchestrator)).toThrow("missing tool")
      expect(vfs.nativeSubagent.input).toHaveProperty("properties.author_keys")
      await vfs.run("dispatch_inputs", { work_unit_id: "gate", result_ids: [] }, orchestrator)
      for (generation = 1; generation <= 2; generation++) {
        const id = `review-${generation}`
        await vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id,
          input: { agent: "verify", description: "gate", author_keys: authors,...(generation===2?{sessionID:"verify-child"}:{}) } })
        const event = { ...reviewer, system: systemEntries() } // real CodeMode shape
        await vfs.fire(vfs.session, "context", event)
        for (const author of authors) expect(event.system.map(part => part.text).join("\n")).toContain(prompt("context.gate_line", { author_key: author, scope: `${author}.go`, refusal: "" }))
        for (const author of authors) {
          await vfs.run("vfs_read", { path: `${author}.go`, author_key: author }, reviewer)
          await vfs.run("vfs_verify", { author_key: author, pass: true, finding: "reviewed" }, reviewer)
        }
        await vfs.fire(vfs.tool, "execute.after", { tool: "subagent", sessionID: "root", id, status: "completed", result: {} })
      }
      expect(vfs.requests("vfs","assign-verifier")).toEqual([])
      expect(vfs.requests("dispatch","prepare")).toEqual([1,2].map(generation=>expect.objectContaining({dispatch:`root:review-${generation}`,event:"gate",author_keys:authors})))
      expect(vfs.requests("vfs", "adopt-gates")).toHaveLength(2)
      expect(vfs.requests("vfs", "verify")).toHaveLength(count * 2)
      const ids = [...vfs.requests("vfs", "op"), ...vfs.requests("vfs", "verify")].map(request => request.call_id)
      expect(ids.every(id => typeof id === "string" && id.length > 0)).toBe(true)
      expect(new Set(ids).size).toBe(ids.length)
      const governed = vfs.calls.filter(call => (call.kind === "dispatch" && call.command === "prepare") || call.command === "assign-verifier")
      expect(governed[0].command).toBe("prepare")
    } finally { await vfs.stop() }
  })

  test.each([[[]], [["a", "a"]], [["a", " "]], ["a"]])("author_keys %j is refused before anything is admitted", async (authorKeys) => {
    const vfs = await startVfs({ permissions: { verify: verifierGrants } })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "gate", result_ids: [] }, orchestrator)
      await expect(vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "bad",
        input: { agent: "verify", description: "gate", author_keys: authorKeys } })).rejects.toThrow("unique, nonempty staged author keys")
      expect(activeDispatches(vfs)).toEqual([])
    } finally { await vfs.stop() }
  })

  describe("a failed verifier assignment", () => {
    const assignment = async (failing: { release?: boolean, finish?: boolean }) => {
      const vfs = await startVfs({
        permissions: { verify: verifierGrants },
        respond:call=>call.kind==="dispatch"&&call.command==="prepare"?{code:1,err:`author b is gone; prepared gates released; attempt closed;${failing.release?" release failed;":""}${failing.finish?" finish failed;":""} retry the same subagent call`}:undefined,
      })
      return vfs
    }
    const delegate = (vfs: Awaited<ReturnType<typeof startVfs>>) => vfs.run("dispatch_inputs", { work_unit_id: "gate", result_ids: [] }, orchestrator)
      .then(() => vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: "call",
        input: { agent: "verify", description: "gate", author_keys: ["a", "b", "c"] } }))

    test("releases the gates already prepared and finishes the dispatch", async () => {
      const vfs = await assignment({})
      try {
        await expect(delegate(vfs)).rejects.toThrow("author b is gone")
        expect(vfs.requests("vfs", "release")).toEqual([])
        expect(vfs.requests("dispatch","prepare")).toHaveLength(1)
        expect(activeDispatches(vfs)).toEqual([])
        expect(vfs.errors).toEqual([])
      } finally { await vfs.stop() }
    })

    test("keeps its own error when the cleanup fails too, and still attempts every step", async () => {
      const vfs = await assignment({ release: true, finish: true })
      try {
        await expect(delegate(vfs)).rejects.toThrow("author b is gone")
        expect(vfs.requests("vfs", "release")).toEqual([])
        expect(vfs.requests("dispatch","prepare")).toHaveLength(1)
        expect(activeDispatches(vfs)).toEqual([])
        expect(vfs.requests("dispatch","finish")).toEqual([])
      } finally { await vfs.stop() }
    })
  })

  test("a moved base explains the ordinary continuation without granting an override", async () => {
    let reply: Record<string, unknown> = { ok: false, error_code: "base_changed", error: "physical base changed on src/a.go" }
    const vfs = await startVfs({
      sessions: unitSessions,
      respond: (call) => call.command === "consolidate" ? json(reply) : undefined,
    })
    try {
      await vfs.run("vfs_bind", { scope: ["src/a.go"] })
      await expect(vfs.run("vfs_consolidate", { author_key: "author-1", checkpoint: "cp" }, orchestrator))
        .rejects.toThrow(`physical base changed on src/a.go${prompt("refusal.vfs.consolidate_base_changed")}`)
      reply = { ok: false, error_code: "recovery_required", error: "recovery required before consolidating" }
      await expect(vfs.run("vfs_consolidate", { author_key: "author-1", checkpoint: "cp" }, orchestrator))
        .rejects.toThrow(`recovery required before consolidating${prompt("refusal.vfs.consolidate_base_changed")}`)
      reply = { ok: false, error: "disk full" }
      await expect(vfs.run("vfs_consolidate", { author_key: "author-1", checkpoint: "cp" }, orchestrator)).rejects.toThrow(/^disk full$/)
    } finally { await vfs.stop() }
  })

  // Verdicts inform; the core only asks that the user accept consolidating work
  // a current verdict failed, and the plugin asks through the OpenCode service.
  describe("consolidating over a failing verdict", () => {
    const failing = "vfs: a current verification verdict failed; consolidating needs the user's explicit acceptance: gate-a: misses the edge case"
    const caller = { ...orchestrator, messageID: "message", id: "tool-call" }
    const withUser = (answer: "allow" | "deny") => {
      const created: Array<Record<string, unknown>> = []
      assertPermission = answering(created, () => answer)
      return created
    }
    const start = (refuse: boolean) => startVfs({
      sessions: unitSessions,
      respond: (call) => call.command === "consolidate"
        ? (refuse && call.request.accept_failing !== true ? json({ ok: false, error_code: "failing_verdict", error: failing, revision: 4, delta_hash: "h4" }) : json({ ok: true, seq: 1 }))
        : undefined,
    })

    test("the user's acceptance consolidates with it; the model never supplies it", async () => {
      const created = withUser("allow")
      const vfs = await start(true)
      try {
        await vfs.run("vfs_bind", { scope: ["src/a.go"] })
        const done = vfs.run("vfs_consolidate", { author_key: "author-1", checkpoint: "cp", accept_failing: true }, caller)
        expect((await done).content).toBe(prompt("directive.vfs_consolidate_ok"))
        expect(created).toEqual([expect.objectContaining({ sessionID: "root", action: `${CONFIRM}vfs_consolidate_failing`, metadata: expect.objectContaining({ findings: failing }) })])
        // The acceptance echoes the staged state the refusal named.
        expect(vfs.requests("vfs", "consolidate")).toEqual([
          expect.not.objectContaining({ accept_failing: expect.anything() }),
          expect.objectContaining({ author_key: "author-1", accept_failing: true, accepted_revision: 4, accepted_hash: "h4" }),
        ])
      } finally { await vfs.stop() }
    })

    test("a refusal keeps the work staged", async () => {
      const created = withUser("deny")
      const vfs = await start(true)
      try {
        await vfs.run("vfs_bind", { scope: ["src/a.go"] })
        await expect(vfs.run("vfs_consolidate", { author_key: "author-1" }, caller)).rejects.toThrow(`Permission denied: ${CONFIRM}vfs_consolidate_failing`)
        expect(created).toHaveLength(1)
        expect(vfs.requests("vfs", "consolidate")).toHaveLength(1)
      } finally { await vfs.stop() }
    })

    test("without a failing verdict nobody is asked", async () => {
      const created = withUser("allow")
      const vfs = await start(false)
      try {
        await vfs.run("vfs_bind", { scope: ["src/a.go"] })
        expect((await vfs.run("vfs_consolidate", { author_key: "author-1" }, caller)).content).toBe(prompt("directive.vfs_consolidate_ok"))
        expect(created).toEqual([])
      } finally { await vfs.stop() }
    })
  })
})

describe("shell admission", () => {
  const command = "echo it's"
  const shellEvent = (extra: HookEvent = {}) => ({ tool: "shell", input: { command }, sessionID: "dispatch", id: "s1", agent: "dev", ...extra })
  const toolSource = (id: string) => ({ type: "tool", messageID: "m1", id })
  const importOk = (call: { command: string; request: Record<string, unknown> }) => (call.command === "shell-prepare" || call.command === "shell-continue") ? shellReply({ capture: true, spec_path: `/private/tmp/spec-${String(call.request.call_id)}.json` }) : call.command === "shell-complete" ? json({ ok: true, revision: 5, delta_hash: "d5", reverted: [] }) : undefined
  // admit runs execute.before and returns the command the host will execute: the
  // call's text carrying its token.
  const admit = async (vfs: Awaited<ReturnType<typeof startVfs>>, event: HookEvent) => {
    await vfs.fire(vfs.tool, "execute.before", event)
    return z.object({ command: z.string() }).loose().parse(event.input).command
  }
  test("an unbound specialist is admitted read-only and delegates execution to takt-ai vfs exec", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => (call.command === "shell-prepare" || call.command==="shell-continue") ? shellReply({ cwd: "/elsewhere", spec_path: "/private/tmp/spec-ro.json" }) : undefined })
    try {
      const marked = await admit(vfs, shellEvent())
      expect(marked.startsWith(`${command}\n#takt-call:`)).toBe(true)
      expect(vfs.requests("vfs", "shell-prepare")).toEqual([{ session_id: "root", caller_session: "dispatch", caller_agent: "dev", caller_dispatch: "existing-dev", caller_attempt: "1", call_id: expect.any(String), command, tool_call_id: "s1" }])
      const created: HookEvent = { command: marked, cwd: WORKSPACE }
      await vfs.fire(vfs.shell, "create.before", created)
      expect(created.command).toBe(command)
      // OpenCode keeps authorizing the real working directory, not the plan's.
      expect(created.cwd).toBe(WORKSPACE)
      const wrapper = readFileSync(String(created.shell), "utf8")
      expect(wrapper).toBe(`#!/bin/sh\nexec '${TAKT_AI}' vfs exec --spec '/private/tmp/spec-ro.json'\n`)

      const replay: HookEvent = { command: marked }
      await vfs.fire(vfs.shell, "create.before", replay)
      expect(String(replay.command)).toContain(prompt("refusal.vfs.shell_not_admitted_command"))
      expect(replay.shell).toBeUndefined()

      const approval: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", source: toolSource("s1") }
      await vfs.fire(vfs.permission, "evaluate", approval)
      expect([approval.effect, approval.message]).toEqual(["allow", undefined])
      // Compound commands invoke permission.evaluate once per sub-command with the same toolKey;
      // the hook is idempotent and reuses the single shell-continue decision.
      const repeat: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", source: toolSource("s1") }
      await vfs.fire(vfs.permission, "evaluate", repeat)
      expect([repeat.effect, repeat.message]).toEqual(["allow", undefined])
      const evalContinuations = vfs.requests("vfs", "shell-continue").filter((request) => request.phase === "evaluate")
      expect(evalContinuations).toHaveLength(1)

      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "s1" })
      expect(existsSync(dirname(String(created.shell)))).toBe(false)
      expect(vfs.requests("vfs","shell-release")).toHaveLength(1)
      expect(vfs.requests("vfs","shell-complete")).toHaveLength(0)
    } finally { await vfs.stop() }
  })

  test("a bound specialist's captured command is imported as a staged delta", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      await vfs.run("vfs_bind", { scope: ["src/a.go"] })
      const marked = await admit(vfs, shellEvent())
      const [prepare] = vfs.requests("vfs", "shell-prepare")
      const created: HookEvent = { command: marked }
      await vfs.fire(vfs.shell, "create.before", created)
      const wrapper = readFileSync(String(created.shell), "utf8")
      expect(wrapper).toBe(`#!/bin/sh\nexec '${TAKT_AI}' vfs exec --spec '/private/tmp/spec-${String(prepare.call_id)}.json'\n`)
      // A capturable mutation needs no approval.
      const approval: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", source: toolSource("s1") }
      await vfs.fire(vfs.permission, "evaluate", approval)
      expect(approval.effect).toBe("allow")
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "s1" })
      expect(vfs.requests("vfs", "shell-complete")).toEqual([{ session_id: "root", caller_session: "dispatch", caller_agent: "dev", call_id: prepare.call_id }])
    } finally { await vfs.stop() }
  })

  test("a shell call's workdir reaches the core, which places it", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      await admit(vfs, shellEvent({ id: "s-wd", input: { command, workdir: "services/api" } }))
      expect(vfs.requests("vfs", "shell-prepare")[0]).toMatchObject({ command, workdir: "services/api" })
    } finally { await vfs.stop() }
  })

  test("a captured command's output names what it reverted outside the claim", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => call.command === "shell-complete" ? json({ ok: true, revision: 5, delta_hash: "d5", reverted: [".venv/"] }) : importOk(call) })
    try {
      await vfs.run("vfs_bind", { scope: ["src/a.go"] })
      const marked = await admit(vfs, shellEvent())
      await vfs.fire(vfs.shell, "create.before", { command: marked })
      const after = { tool: "shell", sessionID: "dispatch", id: "s1", status: "completed", result: { content: "built" } }
      await vfs.fire(vfs.tool, "execute.after", after)
      expect(after.result.content).toStartWith("built\n\nReverted this command's changes outside your claimed paths: .venv/.")
    } finally { await vfs.stop() }
  })

  test("a command imported when its session goes idle still names what it reverted", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => call.command === "shell-complete" ? json({ ok: true, revision: 5, delta_hash: "d5", reverted: [".venv/"] }) : importOk(call) })
    try {
      await vfs.run("vfs_bind", { scope: ["src/a.go"] })
      const marked = await admit(vfs, shellEvent())
      await vfs.fire(vfs.shell, "create.before", { command: marked })
      vfs.publish({ id: "evt-idle", created: 1, type: "session.idle", data: { sessionID: "dispatch" } })
      await until(() => vfs.log.synthetics.length > 0)
      expect(vfs.log.synthetics.map((notice) => notice.sessionID)).toEqual(["dispatch"])
      expect(vfs.log.synthetics[0].text).toStartWith("Reverted this command's changes outside your claimed paths: .venv/.")
    } finally { await vfs.stop() }
  })

  test("a child going idle imports its captured command before its delegation can finish", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      await vfs.run("vfs_bind", { scope: ["src/a.go"] })
      const marked = await admit(vfs, shellEvent())
      await vfs.fire(vfs.shell, "create.before", { command: marked })
      vfs.publish({ id: "evt-idle", created: 1, type: "session.idle", data: { sessionID: "dispatch" } })
      await until(() => vfs.requests("vfs", "shell-complete").length === 1 && vfs.requests("dispatch", "finish").length === 1)
      const order = vfs.calls.map((call) => `${call.kind}:${call.command}`)
      const imported = order.indexOf("vfs:shell-complete")
      const finished = order.indexOf("dispatch:finish")
      expect(imported).toBeGreaterThanOrEqual(0)
      expect(finished).toBeGreaterThanOrEqual(0)
      expect(imported).toBeLessThan(finished)
    } finally { await vfs.stop() }
  })

  test("an import the core refuses because the staged work moved reaches the caller unchanged", async () => {
    const moved = "the staged work changed while the command ran; run the command again"
    const vfs = await startVfs({
      sessions: unitSessions,
      respond: (call) => (call.command === "shell-prepare" || call.command === "shell-continue") ? shellReply({ capture: true }) : call.command === "shell-complete" ? json({ ok: false, error: moved }) : undefined,
    })
    try {
      await vfs.fire(vfs.shell, "create.before", { command: await admit(vfs, shellEvent()) })
      await expect(vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "s1", agent: "dev" })).rejects.toThrow(new RegExp(`^${moved}$`))
      expect(Object.keys(vfs.requests("vfs", "shell-complete")[0]).sort()).toEqual(["call_id", ...CALLER_FIELDS].sort())
    } finally { await vfs.stop() }
  })

  test("a plan that omits what it must carry refuses the command", async () => {
    let reply: Reply = json({ ok: true })
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => call.command === "shell-prepare" ? reply : undefined })
    try {
      await expect(vfs.fire(vfs.tool, "execute.before", shellEvent())).rejects.toThrow("takt-ai vfs shell-prepare returned a malformed response")
      reply = json({ ok: true, shell: {} })
      await expect(vfs.fire(vfs.tool, "execute.before", shellEvent())).rejects.toThrow("takt-ai vfs shell-prepare returned a malformed response")
    } finally { await vfs.stop() }
  })

  test("identical commands from different calls both run, each supervised with its own import", async () => {
    const vfs = await startVfs({ sessions: { ...unitSessions, other: { parentID: "root", title: "unit-b" } }, respond: importOk })
    try {
      const first = await admit(vfs, shellEvent())
      const second = await admit(vfs, shellEvent({ sessionID: "other", id: "s2" }))
      const third = await admit(vfs, shellEvent({ id: "s3" }))
      expect(new Set([first, second, third]).size).toBe(3)
      const [p1, p2, p3] = vfs.requests("vfs", "shell-prepare")
      const [a, b, c]: HookEvent[] = [{ command: first }, { command: second }, { command: third }]
      await Promise.all([a, b, c].map((created) => vfs.fire(vfs.shell, "create.before", created)))
      const preparedPairs: Array<[HookEvent, Record<string, unknown>]> = [[a, p1], [b, p2], [c, p3]]
      for (const [created, prepare] of preparedPairs) {
        expect(created.command).toBe(command)
        expect(readFileSync(String(created.shell), "utf8")).toContain(`spec-${prepare.call_id}.json`)
      }
      expect(new Set([a.shell, b.shell, c.shell]).size).toBe(3)
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "other", id: "s2" })
      expect(vfs.requests("vfs", "shell-complete")).toEqual([expect.objectContaining({ caller_session: "other", call_id: p2.call_id })])
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "s1" })
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "s3" })
      expect(vfs.requests("vfs", "shell-complete").map((request) => String(z.object({ call_id: z.unknown().optional() }).loose().parse(request).call_id))).toEqual([p2, p1, p3].map((prepare) => String(prepare.call_id)))
    } finally { await vfs.stop() }
  })

  test("two interleaved create.before events for one call: only one runs", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      const marked = await admit(vfs, shellEvent())
      const [prepare] = vfs.requests("vfs", "shell-prepare")
      const one: HookEvent = { command: marked }
      const two: HookEvent = { command: marked }
      await Promise.all([vfs.fire(vfs.shell, "create.before", one), vfs.fire(vfs.shell, "create.before", two)])
      const ran = [one, two].filter((event) => event.shell !== undefined)
      expect(ran).toHaveLength(1)
      expect(String([one, two].find((event) => event.shell === undefined)?.command)).toContain(prompt("refusal.vfs.shell_not_admitted_command"))
      expect(readFileSync(String(ran[0].shell), "utf8")).toContain(`spec-${prepare.call_id}.json`)
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "s1" })
      expect(vfs.requests("vfs", "shell-complete")).toEqual([expect.objectContaining({ call_id: prepare.call_id })])
    } finally { await vfs.stop() }
  })

  test("interleaved create.before events of two calls with the same text keep their own plans", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      const first = await admit(vfs, shellEvent())
      const second = await admit(vfs, shellEvent({ id: "s2" }))
      const [p1, p2] = vfs.requests("vfs", "shell-prepare")
      const a: HookEvent = { command: first }
      const b: HookEvent = { command: second }
      await Promise.all([vfs.fire(vfs.shell, "create.before", b), vfs.fire(vfs.shell, "create.before", a)])
      expect(readFileSync(String(a.shell), "utf8")).toContain(`spec-${p1.call_id}.json`)
      expect(readFileSync(String(b.shell), "utf8")).toContain(`spec-${p2.call_id}.json`)
    } finally { await vfs.stop() }
  })

  test("a failed preparation releases the reservation", async () => {
    let reply: Reply = json({ ok: true })
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => call.command === "shell-prepare" ? reply : undefined })
    try {
      const failed = shellEvent()
      await expect(vfs.fire(vfs.tool, "execute.before", failed)).rejects.toThrow("takt-ai vfs shell-prepare returned a malformed response")
      const late: HookEvent = { command: z.object({ command: z.string() }).loose().parse(failed.input).command, shell: "/bin/sh" }
      await vfs.fire(vfs.shell, "create.before", late)
      expect(String(late.command)).toContain(prompt("refusal.vfs.shell_not_admitted_command"))
      expect(String(late.command)).toMatch(/exit 122$/)
      expect(late.shell).toBe("/bin/sh")
      reply = shellReply()
      await vfs.fire(vfs.tool, "execute.before", shellEvent({ id: "s2" }))
    } finally { await vfs.stop() }
  })

  test("a user shell can never consume an orchestrator's admission", async () => {
    const vfs = await startVfs({ sessions: unitSessions })
    try {
      const marked = await admit(vfs, shellEvent({ agent: ORCHESTRATOR, sessionID: "root", id: "d1", input: { command: "pwd" } }))
      const user: HookEvent = { command: "pwd" }
      await vfs.fire(vfs.shell, "create.before", user)
      expect(user.command).toBe("pwd")
      const guess: HookEvent = { command: `pwd\n#takt-call:${"0".repeat(32)}` }
      await vfs.fire(vfs.shell, "create.before", guess)
      expect(String(guess.command)).toContain(prompt("refusal.vfs.shell_not_admitted_command"))
      // The orchestrator's own call still has its admission.
      const own: HookEvent = { command: marked }
      await vfs.fire(vfs.shell, "create.before", own)
      expect(own.command).toBe("pwd")
      expect(own.shell).toBeUndefined()
    } finally { await vfs.stop() }
  })

  test("the orchestrator's shell keeps OpenCode's native permissions and never touches the VFS", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      const direct = shellEvent({ agent: ORCHESTRATOR, sessionID: "root", id: "d1", input: { command: "npm create vite@latest" } })
      const created: HookEvent = { command: await admit(vfs, direct), env: { HOME: "/home/real" }, shell: "/bin/sh" }
      await vfs.fire(vfs.shell, "create.before", created)
      expect(created.command).toBe("npm create vite@latest")
      expect(created.shell).toBe("/bin/sh")
      expect(created.env).toEqual({ HOME: "/home/real" })
      for (const effect of ["allow", "deny"]) {
        const evaluated: HookEvent = { action: "shell", effect, sessionID: "root", agent: ORCHESTRATOR, source: toolSource("d1") }
        await vfs.fire(vfs.permission, "evaluate", evaluated)
        expect(evaluated.effect).toBe(effect)
      }
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "root", id: "d1" })
      expect(vfs.calls.filter((call) => call.kind === "vfs")).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a direct admission and a specialist admission of the same text never mix", async () => {
    const vfs = await startVfs({ sessions: unitSessions })
    try {
      const direct = admit(vfs, shellEvent({ agent: ORCHESTRATOR, sessionID: "root", id: "d1" }))
      const specialist = admit(vfs, shellEvent())
      const [directMarked, specialistMarked] = [await direct, await specialist]
      const own: HookEvent = { command: specialistMarked }
      await vfs.fire(vfs.shell, "create.before", own)
      expect(own.shell).toBeDefined()
      const native: HookEvent = { command: directMarked }
      await vfs.fire(vfs.shell, "create.before", native)
      expect(native.shell).toBeUndefined()
      expect(native.command).toBe(command)
    } finally { await vfs.stop() }
  })

  test("a call that ends in error releases its reservation and its wrapper directory", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      const marked = await admit(vfs, shellEvent())
      const created: HookEvent = { command: marked }
      await vfs.fire(vfs.shell, "create.before", created)
      expect(existsSync(dirname(String(created.shell)))).toBe(true)
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "s1", status: "error", error: { message: "failed" } })
      expect(existsSync(dirname(String(created.shell)))).toBe(false)
      const replay: HookEvent = { command: marked }
      await vfs.fire(vfs.shell, "create.before", replay)
      expect(String(replay.command)).toContain(prompt("refusal.vfs.shell_not_admitted_command"))
    } finally { await vfs.stop() }
  })

  test("a call whose execute.after never fires is released when its session goes idle or is deleted", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: importOk })
    try {
      const idleCreated: HookEvent = { command: await admit(vfs, shellEvent()) }
      await vfs.fire(vfs.shell, "create.before", idleCreated)
      const [prepare] = vfs.requests("vfs", "shell-prepare")
      vfs.publish({ id: "evt-idle", created: 1, type: "session.idle", data: { sessionID: "dispatch" } })
      await until(() => !existsSync(dirname(String(idleCreated.shell))) && vfs.requests("vfs", "shell-complete").length === 1)
      expect(vfs.requests("vfs", "shell-complete")).toEqual([expect.objectContaining({ call_id: prepare.call_id })])

      const goneCreated: HookEvent = { command: await admit(vfs, shellEvent({ id: "s2" })) }
      await vfs.fire(vfs.shell, "create.before", goneCreated)
      vfs.callStatus("root:call-r","error")
      vfs.publish({ id: "evt-gone", created: 2, type: "session.deleted", data: { sessionID: "dispatch" } })
      await until(() => !existsSync(dirname(String(goneCreated.shell))))
      expect(vfs.requests("vfs", "shell-complete")).toHaveLength(1)
    } finally { await vfs.stop() }
  })

  test("evaluate correlates by tool call, not by session", async () => {
    const vfs = await startVfs({
      sessions: unitSessions,
      respond: (call) => call.command === "shell-prepare" ? shellReply() : undefined,
    })
    try {
      const first: HookEvent = { command: await admit(vfs, shellEvent()) }
      const second: HookEvent = { command: await admit(vfs, shellEvent({ id: "s2" })) }
      await vfs.fire(vfs.shell, "create.before", first)
      // s2 has not started: evaluating it is refused, s1's admission stays intact.
      const early: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", source: toolSource("s2") }
      await vfs.fire(vfs.permission, "evaluate", early)
      expect(early.effect).toBe("deny")
      await vfs.fire(vfs.shell, "create.before", second)
      const unrelated: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", source: toolSource("s9") }
      await vfs.fire(vfs.permission, "evaluate", unrelated)
      expect(unrelated.effect).toBe("deny")
      const sourceless: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev" }
      await vfs.fire(vfs.permission, "evaluate", sourceless)
      expect(sourceless.effect).toBe("deny")
      for (const id of ["s2", "s1"]) {
        const own: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", source: toolSource(id) }
        await vfs.fire(vfs.permission, "evaluate", own)
        expect([own.effect, own.message]).toEqual(["allow", undefined])
      }
    } finally { await vfs.stop() }
  })

  test("evaluate never weakens ask, and a failed evaluation tightens it to deny", async () => {
    let evalFails = false
    const vfs = await startVfs({
      sessions: unitSessions,
      respond: (call) => {
        if (call.command === "shell-prepare") return shellReply()
        if (call.command !== "shell-continue") return undefined
        const phase = z.object({ phase: z.string().optional() }).loose().parse(call.request).phase
        return phase === "evaluate" && evalFails ? json({ ok: false, error: "plan-deny" }) : shellReply()
      },
    })
    try {
      const keepAsk: HookEvent = { command: await admit(vfs, shellEvent({ id: "m1" })) }
      await vfs.fire(vfs.shell, "create.before", keepAsk)
      const keepDeny: HookEvent = { action: "shell", effect: "deny", message: "blocked by rule", sessionID: "dispatch", agent: "dev", source: toolSource("m1") }
      await vfs.fire(vfs.permission, "evaluate", keepDeny)
      expect([keepDeny.effect, keepDeny.message]).toEqual(["deny", "blocked by rule"])
      const evalAsk: HookEvent = { action: "shell", effect: "ask", message: "confirm push", sessionID: "dispatch", agent: "dev", source: toolSource("m1") }
      await vfs.fire(vfs.permission, "evaluate", evalAsk)
      expect([evalAsk.effect, evalAsk.message]).toEqual(["ask", "confirm push"])

      evalFails = true
      const tightenDeny: HookEvent = { command: await admit(vfs, shellEvent({ id: "m2" })) }
      await vfs.fire(vfs.shell, "create.before", tightenDeny)
      const evalDeny: HookEvent = { action: "shell", effect: "ask", message: "confirm push", sessionID: "dispatch", agent: "dev", source: toolSource("m2") }
      await vfs.fire(vfs.permission, "evaluate", evalDeny)
      expect(evalDeny.effect).toBe("deny")
      expect(String(evalDeny.message)).toContain("plan-deny")
    } finally { await vfs.stop() }
  })

  test("a direct reservation whose call ends without create.before cannot be consumed later", async () => {
    const vfs = await startVfs()
    try {
      const marked = await admit(vfs, shellEvent({ agent: ORCHESTRATOR, sessionID: "root", id: "d1", input: { command: "pwd" } }))
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "root", id: "d1" })
      const user: HookEvent = { command: marked }
      await vfs.fire(vfs.shell, "create.before", user)
      expect(String(user.command)).toContain(prompt("refusal.vfs.shell_not_admitted_command"))
    } finally { await vfs.stop() }
  })

  test("the orchestrator's direct commands pass once per admission", async () => {
    const vfs = await startVfs()
    try {
      const first = await admit(vfs, shellEvent({ agent: ORCHESTRATOR, input: { command: "pwd" } }))
      const second = await admit(vfs, shellEvent({ agent: ORCHESTRATOR, id: "s2", input: { command: "pwd" } }))
      const passes: HookEvent[] = [{ command: first }, { command: second }, { command: first }]
      await passes.reduce((chain, event) => chain.then(() => vfs.fire(vfs.shell, "create.before", event)), Promise.resolve())
      expect(passes.map(({ command: text }) => String(text).includes(prompt("refusal.vfs.shell_not_admitted_command")))).toEqual([false, false, true])
      expect(passes[0].command).toBe("pwd")
      expect(vfs.actions("vfs")).not.toContain("shell-prepare")
    } finally { await vfs.stop() }
  })

  test("result-agent shell routes through confined wrapper, evaluates permissions, and settles outbox or denied calls", async () => {
    let outboxEnabled = false
    const vfs = await startVfs({
      sessions: unitSessions,
      respond: (call) => {
        if (call.command === "shell-prepare" || call.command === "shell-continue") {
          return shellReply({ capture: false, outbox: outboxEnabled, spec_path: `/private/tmp/spec-${String(call.request.call_id)}.json` })
        }
        // The core's exact answer for an unbound caller: omitempty drops the empty delta hash.
        if (call.command === "shell-complete") return json({ ok: true, revision: 0, reverted: [] })
        return undefined
      },
    })
    try {
      const resultCall = shellEvent({ agent: RESULT_AGENT, id: "ra-env", input: { command: "env" } })
      const created: HookEvent = { command: await admit(vfs, resultCall) }
      await vfs.fire(vfs.shell, "create.before", created)
      expect(created.command).toBe("env")
      expect(typeof created.shell).toBe("string")
      const wrapperDir = dirname(String(created.shell))
      expect(readFileSync(String(created.shell), "utf8")).toMatch(new RegExp(`^#!/bin/sh\nexec '${TAKT_AI}' vfs exec --spec '.*'\n$`))
      expect(vfs.actions("vfs")).not.toContain("shell-guard")
      const evalResult: HookEvent = { action: "shell", effect: "allow", sessionID: "dispatch", agent: RESULT_AGENT, source: toolSource("ra-env") }
      await vfs.fire(vfs.permission, "evaluate", evalResult)
      expect(evalResult.effect).toBe("allow")
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "ra-env" })
      expect(existsSync(wrapperDir)).toBe(false)
      expect(vfs.requests("vfs", "shell-release")).toHaveLength(1)

      // Unbound outbox-eligible calls settle via shell-complete so outbox artifacts publish
      // and never-invoked (statically denied) calls retire cleanly in the core.
      outboxEnabled = true
      const outboxCreated: HookEvent = { command: await admit(vfs, shellEvent({ agent: RESULT_AGENT, id: "ra-outbox", input: { command: "cp a .takt-outbox/b" } })) }
      await vfs.fire(vfs.shell, "create.before", outboxCreated)
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "ra-outbox" })
      expect(vfs.requests("vfs", "shell-complete")).toHaveLength(1)

      const deniedCreated: HookEvent = { command: await admit(vfs, shellEvent({ agent: RESULT_AGENT, id: "ra-denied", input: { command: "git push" } })) }
      await vfs.fire(vfs.shell, "create.before", deniedCreated)
      // OpenCode does not invoke permission.evaluate for an explicit static deny;
      // execute.after still retires the prepared view through shell-complete.
      await vfs.fire(vfs.tool, "execute.after", { tool: "shell", sessionID: "dispatch", id: "ra-denied" })
      expect(vfs.requests("vfs", "shell-release")).toHaveLength(1)
      expect(vfs.requests("vfs", "shell-complete")).toHaveLength(2)

      const orchCreated: HookEvent = { command: await admit(vfs, shellEvent({ agent: ORCHESTRATOR, sessionID: "root", id: "orch-env", input: { command: "echo direct" } })) }
      await vfs.fire(vfs.shell, "create.before", orchCreated)
      expect(orchCreated.command).toBe("echo direct")
      expect(orchCreated.shell).toBeUndefined()
    } finally {
      await vfs.stop()
    }
  })

})

describe("delegated VFS context", () => {
  const grants = [
    { action: "*", resource: "*", effect: "deny" },
    { action: "vfs_bind", resource: "*", effect: "allow" },
    { action: "vfs_write", resource: "vfs_write", effect: "allow" },
  ]
  const contextFor = (extra: HookEvent = {}) => ({
    tools: Object.fromEntries([...VFS_TOOL_NAMES, "read"].map((name) => [name, {}])),
    sessionID: "dispatch", agent: "dev", system: systemEntries(), ...extra,
  })
  const toolNames = (event: { tools: Record<string, unknown> }) => Object.keys(event.tools)

  test("an exact claim grants only the tools the agent explicitly allows and names its scope", async () => {
    const vfs = await startVfs({ sessions: unitSessions, permissions: { dev: grants }, claims: [claim({ active: true, scope: ["src/a.go", "src/b.go"] })] })
    try {
      const event = contextFor()
      await vfs.fire(vfs.session, "context", event)
      expect(toolNames(event)).toEqual(["vfs_write", "read"])
      expect(JSON.stringify(event.system)).not.toContain("vfs_delete")
      expect(JSON.stringify(event.system)).not.toContain("vfs_read")
      expect(event.system.map(part => part.text).join("\n")).not.toContain("verdict")
      expect(event.system).toHaveLength(2)
      expect(event.system).toContainEqual({ type: "text", text: prompt("context.author_notice", { unit: "unit-a", scope: "src/a.go, src/b.go", unbound: "", conduct: prompt("context.author_conduct_write") }) })
    } finally { await vfs.stop() }
  })

  test("an author whose unit reads beyond its scope is told what it reads", async () => {
    const readers = [...grants, { action: "vfs_read", resource: "vfs_read", effect: "allow" }]
    const vfs = await startVfs({ sessions: unitSessions, permissions: { dev: readers }, claims: [claim({ active: true, scope: ["src/a.go"], reads: ["docs/", "free"] })] })
    try {
      const event = contextFor()
      await vfs.fire(vfs.session, "context", event)
      const notice = event.system.map(part => part.text).join("\n")
      expect(notice).toContain("docs/")
      expect(notice).toContain(prompt("context.author_reads_free"))
    } finally { await vfs.stop() }
  })

  test("an author arrives bound to the scope the harness assigned; a refused bind leaves vfs_bind with its reason", async () => {
    const scope = ["src/a.go", "src/b.go"]
    for (const refused of [false, true]) {
      const vfs = await startVfs({ sessions: unitSessions, permissions: { dev: grants }, claims: [claim({ pending: true, scope })],
        respond: (call) => refused && call.command === "bind" ? json({ ok: false, error: "no admission yet" }) : undefined })
      try {
        const event = contextFor()
        await vfs.fire(vfs.session, "context", event)
        expect(vfs.requests("vfs", "bind")).toEqual([expect.objectContaining({ work_unit_id: "unit-a", scope })])
        expect(toolNames(event)).toEqual(refused ? ["vfs_bind", "vfs_write", "read"] : ["vfs_write", "read"])
        const text = event.system.map(part => part.text).join("\n")
        expect(text.includes("no admission yet")).toBe(refused)
        expect(text).not.toContain("author_key")
      } finally { await vfs.stop() }
    }
  })

  test("a claim naming an author turns the grant into a judging assignment", async () => {
    const vfs = await startVfs({ sessions: unitSessions, permissions: { dev: grants }, claims: [claim({ pending: true, author_key: "author-9" })] })
    try {
      const event = contextFor()
      await vfs.fire(vfs.session, "context", event)
      expect(event.system.map(part=>part.text).join("\n")).toContain(prompt("context.gate_notice", { unit: "unit-a", reading: "", verdict: "", gates: "" }))
    } finally { await vfs.stop() }
  })

  // remainingTools is what a delegated session keeps under the given setup.
  const remainingTools = async (options: Options, extra: HookEvent = {}) => {
    const vfs = await startVfs({ sessions: unitSessions, ...options })
    try {
      const event = contextFor(extra)
      await vfs.fire(vfs.session, "context", event)
      return toolNames(event)
    } finally { await vfs.stop() }
  }

  test("without a claim, an explicit allowance or a working lookup, every VFS tool is removed", async () => {
    expect(await remainingTools({ permissions: { dev: grants } })).toEqual(["read"])
    expect(await remainingTools({ permissions: { dev: grants }, claims: [claim({ pending: true, target_instance: "other" })] })).toEqual(["read"])
    expect(await remainingTools({ permissions: { dev: grants }, claims: [claim({ pending: true, work_unit_id: "unit-other" })] })).toEqual(["read"])
    expect(await remainingTools({ claims: [claim({ active: true })] })).toEqual(["read"])
    const brokenClaim = claim({ agent_id: BROKEN_AGENT, target_instance: BROKEN_AGENT, active: true })
    expect(await remainingTools({ claims: [brokenClaim] }, { agent: BROKEN_AGENT })).toEqual(["read"])
  })

  test("root sessions remain untouched and CodeMode contexts still resolve claims", async () => {
    const vfs = await startVfs({ sessions: unitSessions, permissions: { dev: grants } })
    try {
      const root = contextFor({ sessionID: "root" })
      await vfs.fire(vfs.session, "context", root)
      expect(toolNames(root)).toHaveLength(VFS_TOOL_NAMES.length + 1)
      await vfs.fire(vfs.session, "context", { sessionID: "dispatch", agent: "dev", system: [] })
      expect(vfs.actions("vfs")).toEqual(["claims"])
    } finally { await vfs.stop() }
  })
})

describe("orchestrator questions",()=>{
  test("an orchestrator question has no delegation correlation to resolve",async()=>{
    const vfs=await startVfs({respond:call=>call.kind==="dispatch"&&call.command==="resolve"?{code:1,err:"queries unavailable"}:undefined})
    try {
      const before=vfs.requests("dispatch","resolve").length
      await vfs.fire(vfs.tool,"execute.before",{tool:"question",sessionID:"root",agent:ORCHESTRATOR,id:"question",input:{}})
      await vfs.fire(vfs.tool,"execute.after",{tool:"question",sessionID:"root",agent:ORCHESTRATOR,id:"question",status:"completed"})
      expect(vfs.requests("dispatch","resolve")).toHaveLength(before)
    }finally{await vfs.stop()}
  })
})

test("a vanished child and an expired owner never prove termination of a running native call",async()=>{
  const vfs=await startVfs({missing:["gone"],nativeCalls:{"old:call":"running"},history:{executions:saved({"old:call":{unit:"orphan",root:"root",child:"gone",owner:"expired"}})}})
  const launch=async(unit:string)=>{await vfs.run("dispatch_inputs",{work_unit_id:unit,result_ids:[]},orchestrator);await vfs.fire(vfs.tool,"execute.before",{tool:"subagent",sessionID:"root",agent:ORCHESTRATOR,id:unit,input:{description:unit,agent:RESULT_AGENT}})}
  try {
    await launch("first")
    await until(()=>vfs.errors.some(e=>e[0]==="Takt native delegation reconciliation"))
    expect(vfs.history.executions["old:call"].settled).toBeFalsy()
    vfs.callStatus("old:call","error")
    await launch("second")
    expect(vfs.history.executions["old:call"].settled).toBe(true)
  }finally{await vfs.stop()}
})

test("a completed background launch with a verified deleted child can compensate its exact attempt",async()=>{
  const vfs=await startVfs({missing:["gone"],nativeCalls:{"old:call":"completed"},history:{executions:saved({"old:call":{unit:"orphan",root:"root",child:"gone",owner:"expired"}})}})
  try {
    await vfs.run("dispatch_inputs",{work_unit_id:"next",result_ids:[]},orchestrator)
    await vfs.fire(vfs.tool,"execute.before",{tool:"subagent",sessionID:"root",agent:ORCHESTRATOR,id:"next",input:{description:"next",agent:RESULT_AGENT}})
    expect(vfs.history.executions["old:call"].settled).toBe(true)
    expect(vfs.requests("dispatch","finish")).toContainEqual(expect.objectContaining({dispatch:"old:call",attempt:"1"}))
  }finally{await vfs.stop()}
})

test("a background delegation whose launch call left the caller's context still settles when its child is idle",async()=>{
  const vfs=await startVfs({history:{executions:saved({"old:call":{unit:"orphan",root:"root",child:"idle",owner:"expired"}})}})
  try {
    await vfs.run("dispatch_inputs",{work_unit_id:"next",result_ids:[]},orchestrator)
    await vfs.fire(vfs.tool,"execute.before",{tool:"subagent",sessionID:"root",agent:ORCHESTRATOR,id:"next",input:{description:"next",agent:RESULT_AGENT}})
    await until(()=>!!vfs.history.executions["old:call"].settled)
    expect(vfs.requests("dispatch","finish")).toContainEqual(expect.objectContaining({dispatch:"old:call",attempt:"1"}))
  }finally{await vfs.stop()}
})

test("a launch left unlinked by a failed attach is linked from its native call",async()=>{
  const vfs=await startVfs({nativeCalls:{"old:call":"completed"},nativeMetadata:{"old:call":{sessionID:"child-l"}},history:{executions:saved({"old:call":{unit:"orphan",root:"root",owner:"expired"}})}})
  try {
    await vfs.run("dispatch_inputs",{work_unit_id:"next",result_ids:[]},orchestrator)
    await vfs.fire(vfs.tool,"execute.before",{tool:"subagent",sessionID:"root",agent:ORCHESTRATOR,id:"next",input:{description:"next",agent:RESULT_AGENT}})
    expect(vfs.requests("dispatch","attach_child")).toContainEqual(expect.objectContaining({dispatch:"old:call",attempt:"1",child:"child-l"}))
    expect(vfs.history.executions["old:call"].child).toBe("child-l")
  }finally{await vfs.stop()}
})

test("a failed background child wait is not proof of termination",async()=>{
  const vfs=await startVfs({nativeCalls:{"old:call":"completed"},wait:async()=>{throw Error("host unavailable")},history:{executions:saved({"old:call":{unit:"orphan",root:"root",child:"live",owner:"expired"}})}})
  try {
    await vfs.run("dispatch_inputs",{work_unit_id:"next",result_ids:[]},orchestrator)
    await vfs.fire(vfs.tool,"execute.before",{tool:"subagent",sessionID:"root",agent:ORCHESTRATOR,id:"next",input:{description:"next",agent:RESULT_AGENT}})
    await until(()=>vfs.errors.some(e=>e[0]==="Takt native delegation reconciliation"))
    expect(vfs.history.executions["old:call"].settled).toBeFalsy()
    expect(vfs.requests("dispatch","finish")).not.toContainEqual(expect.objectContaining({dispatch:"old:call"}))
  }finally{await vfs.stop()}
})

describe("native inspection lifecycle", () => {
  test("native read reserves before execution and returns the original result", async () => {
    let enter!:()=>void
    let finish!:()=>void
    const entered = new Promise<void>(resolve=>{enter=resolve})
    const gate = new Promise<void>(resolve=>{finish=resolve})
    const vfs = await startVfs({ sessions: unitSessions, nativeRead: async input => { enter(); await gate; return {content:"native read",original:input} }, respond: call => {
      if (call.command === "native-inspection-start" || call.command === "native-inspection-end") return json({ok:true})
      return undefined
    } })
    try {
      const input = {filePath:"own.go",offset:2,limit:1}
      const running = vfs.run("read",input,{...author,id:"read-1"})
      await entered
      expect(vfs.requests("vfs","native-inspection-start")).toHaveLength(1)
      expect(vfs.requests("vfs","native-inspection-end")).toHaveLength(0)
      finish()
      expect(await running).toMatchObject({content:"native read",original:input})
      expect(vfs.requests("vfs","native-inspection-end")).toHaveLength(1)
      expect(vfs.requests("vfs","native-inspection-start")[0]).toMatchObject({tool:"read",path:"own.go"})
    } finally { finish?.(); await vfs.stop() }
  })

  test("native errors still end the reservation and release failures remain visible", async () => {
    const vfs = await startVfs({ sessions:unitSessions, nativeRead:async()=>{throw new Error("native read failed")}, respond:call=>{
      if (call.command === "native-inspection-start") return json({ok:true})
      if (call.command === "native-inspection-end") return {code:1,err:"release failed"}
      return undefined
    } })
    try {
      await expect(vfs.run("read",{filePath:"own.go"},{...author,id:"read-2"})).rejects.toThrow("native inspection and reservation release failed")
      expect(vfs.requests("vfs","native-inspection-end")).toHaveLength(1)
    } finally { await vfs.stop() }
  })

  test("an author's native read without a host call id reserves nothing and is refused", async () => {
    const vfs = await startVfs({ sessions:unitSessions })
    try {
      await expect(vfs.run("read",{filePath:"own.go"},author)).rejects.toThrow(prompt("refusal.vfs.native_read_no_call_id", { tool: "read" }))
      expect(vfs.requests("vfs","native-inspection-start")).toHaveLength(0)
    } finally { await vfs.stop() }
  })

  test("reconciliation releases a reservation whose caller session is gone, never a live one", async () => {
    const inspections = [
      {call_id:"gone-call",session_id:"root",caller_session:"gone",caller_agent:VFS_AUTHOR},
      {call_id:"live-call",session_id:"root",caller_session:"live",caller_agent:VFS_AUTHOR},
    ]
    const vfs = await startVfs({ missing:["gone"], respond: call => call.command === "native-inspections" ? json({ok:true,inspections}) : undefined })
    try {
      await vfs.run("dispatch_inputs",{work_unit_id:"next",result_ids:[]},orchestrator)
      await vfs.fire(vfs.tool,"execute.before",{tool:"subagent",sessionID:"root",agent:ORCHESTRATOR,id:"next",input:{description:"next",agent:RESULT_AGENT}})
      await until(()=>vfs.requests("vfs","native-inspection-end").length > 0)
      expect(vfs.requests("vfs","native-inspection-end")).toEqual([expect.objectContaining({call_id:"gone-call",caller_session:"gone"})])
    } finally { await vfs.stop() }
  })

  test("a non-author's native read reserves nothing", async () => {
    const vfs = await startVfs({ sessions:unitSessions, nativeRead:async input=>({content:"native read",original:input}) })
    try {
      expect(await vfs.run("read",{filePath:"own.go"},{sessionID:"dispatch",agent:RESULT_AGENT})).toMatchObject({content:"native read"})
      expect(vfs.requests("vfs","native-inspection-start")).toHaveLength(0)
      expect(vfs.requests("vfs","native-inspection-end")).toHaveLength(0)
    } finally { await vfs.stop() }
  })
})

describe("caller identity", () => {
  const caller = (ctx: Ctx, unit?: string) => ({ session_id: "root", caller_session: ctx.sessionID, caller_agent: ctx.agent, ...(unit ? { work_unit_id: unit } : {}) })

  test("a bind speaks for its caller whatever identity the model supplies, and reports the harness's version and key", async () => {
    const vfs = await startVfs({ sessions: unitSessions, respond: (call) => call.command === "bind" ? json({ ok: true, key: "opaque-1", attempt_id: "1", invariants_version: "inv1:test" }) : undefined })
    try {
      const bound = await vfs.run("vfs_bind", { scope: ["file.txt"], agent_id: "impostor", specialist: "impostor" })
      expect(vfs.requests("vfs", "bind")).toEqual([{ ...caller(dev, "unit-a"), scope: ["file.txt"] }])
      expect(bound.content).toBe(prompt("directive.vfs_bind_ok", {
        agent: "dev", scope: JSON.stringify(["file.txt"]), unit: "unit-a", attempt: "1",
        invariants: prompt("directive.vfs_bind_invariants_none"), version: "inv1:test", key: "opaque-1",
      }))
    } finally { await vfs.stop() }
  })

  test("vfs_bind sends the key an author names to the core and refuses a verifier that names one", async () => {
    const vfs = await startVfs({
      sessions: { ...unitSessions, "verify-child": { parentID: "root", title: "gate" } },
      respond: (call) => call.command === "bind" ? json({ ok: true, key: "own", attempt_id: "1", invariants_version: "inv1:test" }) : undefined,
    })
    try {
      await vfs.run("vfs_bind", { scope: ["file.txt"], author_key: "own" })
      expect(vfs.requests("vfs", "bind").at(-1)).toMatchObject({ scope: ["file.txt"], author_key: "own" })
      const sent = vfs.requests("vfs", "bind").length
      await expect(vfs.run("vfs_bind", { scope: ["file.txt"], author_key: "own" }, { sessionID: "verify-child", agent: "verify" }))
        .rejects.toThrow(prompt("refusal.vfs.vfs_bind_verifier"))
      expect(vfs.requests("vfs", "bind")).toHaveLength(sent)
    } finally { await vfs.stop() }
  })

  test.each([
    [{ sessionID: "review-a", agent: "unbound-agent" }],
    [{ sessionID: "unbound-session", agent: "verify" }],
    [{ sessionID: "review-b", agent: "verify" }],
  ])("a verdict from %j reaches the core once, and its refusal is the answer", async (ctx) => {
    const refusal = "not assigned to this verifier delegation; return to the orchestrator to declare author_keys"
    const vfs = await startVfs({
      sessions: { "review-a": { parentID: "root", title: "review-a" }, "review-b": { parentID: "root", title: "review-b" }, "unbound-session": { parentID: "root", title: "unbound" } },
      respond: (call) => call.command === "verify" ? json({ ok: false, error: refusal }) : undefined,
    })
    try {
      await expect(vfs.run("vfs_verify", { author_key: "author-a", pass: true, finding: "" }, ctx)).rejects.toThrow(refusal)
      expect(vfs.calls.filter((call) => call.kind === "vfs")).toHaveLength(1)
      expect(vfs.requests("vfs", "verify")).toEqual([{ ...caller(ctx), call_id: expect.any(String), author_key: "author-a", pass: true, finding: "" }])
    } finally { await vfs.stop() }
  })

  test("a plugin that never bound writes under its caller's identity, as one restarted mid-attempt does", async () => {
    const vfs = await startVfs({ sessions: unitSessions })
    try {
      await vfs.run("vfs_write", { path: "file.txt", content: "x", call_id: "after-restart" })
      expect(vfs.actions("vfs")).toEqual(["op"])
      expect(vfs.requests("vfs", "op")).toEqual([{ ...caller(dev), call_id: expect.any(String), action: "create", path: "file.txt", content: "x" }])
    } finally { await vfs.stop() }
  })
})

describe("dispatch tools", () => {
  test("dispatch_commit forwards the plan with its prerequisites, base version and withdrawals, to the root orchestrator alone", async () => {
    const vfs = await startVfs({ sessions: { child: { parentID: "root" } } })
    try {
      await vfs.run("dispatch_commit", { version: "v1", plan: [{ unit: "u1", contract: "c1" }] }, orchestrator)
      await vfs.run("dispatch_commit", { version: "v2", base_version: "v1", plan: [{ unit: "u4", contract: "c4" }], withdraw: ["u1"] }, orchestrator)
      await vfs.run("dispatch_commit", { version: "v3", base_version: "v2", plan: [], rationale: "scope grew" }, orchestrator)
      await expect(vfs.run("dispatch_commit", { version: "v4", plan: [] }, { sessionID: "child", agent: "dev" })).rejects.toThrow(prompt("refusal.vfs.root_orchestrator_only", { operation: "dispatch_commit" }))
      expect(vfs.requests("dispatch", "commit")).toEqual([
        { action: "commit", session: "root", version: "v1", plan: [{ unit: "u1", contract: "c1", prerequisites: [] }] },
        { action: "commit", session: "root", version: "v2", base_version: "v1", plan: [{ unit: "u4", contract: "c4", prerequisites: [] }], withdrawals: ["u1"] },
        { action: "commit", session: "root", version: "v3", base_version: "v2", plan: [], rationale: "scope grew" },
      ])
    } finally { await vfs.stop() }
  })

  test("dispatch_status and enriched dispatch_commit return the core payload to the root orchestrator alone", async () => {
    const commitReply = { ok: true, plan_version: "v1", remaining: 1, ready: ["u1"], blocked: [], in_flight: [] }
    const statusReply = { plan_version: "v1", slot_capacity: 2, remaining: 1, ready: ["u1"], blocked: [], in_flight: [], settled: [] }
    const vfs = await startVfs({
      sessions: { child: { parentID: "root" } },
      respond: (call) => {
        if (call.kind === "dispatch" && call.command === "commit") return json(commitReply)
        if (call.kind === "dispatch" && call.command === "plan_status") return json(statusReply)
        return undefined
      },
    })
    try {
      await expect(vfs.run("dispatch_status", {}, { sessionID: "child", agent: "dev" })).rejects.toThrow(prompt("refusal.vfs.root_orchestrator_only", { operation: "dispatch_status" }))
      expect(vfs.requests("dispatch", "plan_status")).toEqual([])
      const committed = await vfs.run("dispatch_commit", { version: "v1", plan: [{ unit: "u1", contract: "c1" }] }, orchestrator)
      expect(JSON.parse(committed.content)).toEqual(commitReply)
      const status = await vfs.run("dispatch_status", {}, orchestrator)
      expect(JSON.parse(status.content)).toEqual(statusReply)
      expect(vfs.requests("dispatch", "plan_status")).toEqual([{ action: "plan_status", session: "root" }])
    } finally { await vfs.stop() }
  })

  test("recovery and contest tools send the core the request it reads", async () => {
    const vfs = await startVfs()
    try {
      await vfs.run("dispatch_declare_recovery", { objective: "obj1", result: "res1", scope: ["u1"], actions: 5, attempts: 2 }, orchestrator)
      await vfs.run("dispatch_close_recovery", { objective: "obj1", evidence: "ev1", demonstrated: true }, orchestrator)
      await vfs.run("dispatch_restore", { objective: "obj1" }, orchestrator)
      await vfs.run("dispatch_contest", { event: "u1" }, orchestrator)
      expect(vfs.requests("dispatch", "recovery")).toEqual([{ action: "recovery", session: "root", event: "obj1", objective: "obj1", result: "res1", scope: ["u1"], actions: 5, attempts: 2 }])
      expect(vfs.requests("dispatch", "recovered")).toEqual([{ action: "recovered", session: "root", event: "obj1", objective: "obj1", evidence: "ev1", pass: true }])
      expect(vfs.requests("dispatch", "restore")).toEqual([{ action: "restore", session: "root", objective: "obj1" }])
      expect(vfs.requests("dispatch", "contest")).toEqual([{ action: "contest", session: "root", event: "u1", attempt: "" }])
    } finally { await vfs.stop() }
  })

  test("an exception nobody agrees to records nothing, and a finished activity names one of three outcomes", async () => {
    const vfs = await startVfs()
    try {
      await expect(vfs.run("dispatch_exception", { bound: "budget/unplanned-units", allowance: 1, evidence: "four units pending" }, orchestrator)).rejects.toThrow("no user to ask")
      expect(vfs.requests("dispatch", "exception")).toEqual([])
      expect(vfs.schema("dispatch_activity_finish")?.properties?.outcome).toMatchObject({ enum: ["completed", "failed", "interrupted"] })
    } finally { await vfs.stop() }
  })

  test("a consolidation the core refuses says why through stderr", async () => {
    const vfs = await startVfs({ respond: (call) => call.command === "consolidate" ? { code: 1, err: "no passed verdict" } : undefined })
    try {
      await expect(vfs.run("vfs_consolidate", { author_key: "k1", checkpoint: "cp" }, orchestrator)).rejects.toThrow("no passed verdict")
    } finally { await vfs.stop() }
  })

  test("the orchestrator's context carries no maintenance notice", async () => {
    const vfs = await startVfs()
    try {
      const event = { agent: ORCHESTRATOR, sessionID: "root", system: systemEntries() }
      await vfs.fire(vfs.session, "context", event)
      expect(event.system).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a delegation forwards its description as written, and ends under the unit the core keys", async () => {
    const vfs = await startVfs({ sessions: { u1: { parentID: "root", title: "u1" } } })
    try {
      await vfs.run("dispatch_inputs", { work_unit_id: "u1", result_ids: [] }, orchestrator)
      const call = { tool: "subagent", sessionID: "root", agent: ORCHESTRATOR, id: "call-1", input: { agent: RESULT_AGENT, description: "  u1  ", prompt: "p" } }
      await vfs.fire(vfs.tool, "execute.before", call)
      await vfs.fire(vfs.tool, "execute.after", { ...call, status: "completed", result: { metadata: { sessionID: "u1", status: "running" } } })
      expect(vfs.history.executions["root:call-1"].settled).toBeUndefined()
      vfs.publish({ id: "idle-u1", created: 1, type: "session.idle", data: { sessionID: "u1" } })
      await until(() => vfs.history.executions["root:call-1"].settled === true)
      const lifecycle = vfs.calls.filter((c) => c.kind === "dispatch" && ["prepare", "finish"].includes(c.command))
      expect(lifecycle.map((c) => [c.command, c.request.event, c.request.dispatch])).toEqual([["prepare", "  u1  ", "root:call-1"], ["finish", "u1", "root:call-1"]])
    } finally { await vfs.stop() }
  })

  test("every refusal is observed as a dispatch decision with its reason class, specialist and unit", async () => {
    const vfs = await startVfs({
      sessions: unitSessions, claims: [claim({ pending: true, scope: ["a.txt"] })],
      respond: (call) => call.kind === "dispatch" && call.command === "prepare" && call.request.event === "brief-2" ? { code: 1, err: "concurrent specialist ceiling of 4 reached" } : undefined,
    })
    const delegate = (unit: string, agent: string) => vfs.fire(vfs.tool, "execute.before", { tool: "subagent", sessionID: "root", id: `call-${unit}`, input: { description: unit, agent } })
    try {
      const held = { action: "edit", effect: "allow", resources: ["/workspace/a.txt"], sessionID: "root", agent: ORCHESTRATOR }
      await vfs.fire(vfs.permission, "evaluate", held)
      expect(held.effect).toBe("deny")
      await expect(delegate("   ", "dev")).rejects.toThrow(prompt("refusal.vfs.missing_unit"))
      await vfs.run("dispatch_inputs", { work_unit_id: "u9", result_ids: [] }, orchestrator)
      await expect(delegate("u9", "dev")).rejects.toThrow("no matching pending clean claim")
      await vfs.run("dispatch_inputs", { work_unit_id: "brief-2", result_ids: [] }, orchestrator)
      await expect(delegate("brief-2", "pm")).rejects.toThrow("ceiling")
      await until(() => vfs.requests("obs", "ingest").filter((r) => attrsOf(r.attributes).decision === "refused").length >= 4)
      const refusals = vfs.requests("obs", "ingest").filter((r) => attrsOf(r.attributes).decision === "refused")
        .map((r) => [attrsOf(r.attributes).reason_code, attrsOf(r.attributes).specialist, r.work_unit_id])
      for (const want of [["path_guard_unavailable", ORCHESTRATOR, ""], ["missing_unit", "dev", ""], ["missing_claim", "dev", "u9"], ["admission_denied", "pm", "brief-2"]]) {
        expect(refusals).toContainEqual(want)
      }
    } finally { await vfs.stop() }
  })
})

describe("producer delivery protocol", () => {
  type Vfs = Awaited<ReturnType<typeof startVfs>>
  // A child's turn lasts until the test ends it, as a live host's does.
  const ended = new Set<string>()
  const waiting = new Map<string, Array<() => void>>()
  beforeEach(() => { ended.clear(); waiting.clear() })
  const turn = async (sessionID: string) => {
    if (!ended.has(sessionID)) await new Promise<void>((resolve) => waiting.set(sessionID, [...(waiting.get(sessionID) ?? []), resolve]))
  }
  const start = (options: Options) => startVfs({ wait: turn, ...options })
  const sessionsOf = (...units: string[]) => Object.fromEntries(units.map((unit) => [unit, { parentID: "root", title: unit }]))
  // launch is a native launch as the host performs it: admitted, then returned while the child still runs.
  const launch = async (vfs: Vfs, unit: string, id = unit, agent = RESULT_AGENT, extra: Record<string, unknown> = {}) => {
    await vfs.run("dispatch_inputs", { work_unit_id: unit, result_ids: [] }, orchestrator)
    const event = { tool: "subagent", sessionID: "root", agent: ORCHESTRATOR, id, input: { agent, description: unit, prompt: "p", ...extra } }
    await vfs.fire(vfs.tool, "execute.before", event)
    await vfs.fire(vfs.tool, "execute.after", { ...event, status: "completed", result: { content: "Working", metadata: { sessionID: unit, status: "running" } } })
    expect(vfs.history.executions[`root:${id}`].settled).toBeUndefined()
  }
  const finishes = (vfs: Vfs) => vfs.requests("dispatch", "finish")
  // idle ends the child's turn and waits for the finish that records it.
  const idle = async (vfs: Vfs, child: string) => {
    const before = finishes(vfs).length
    ended.add(child)
    for (const resolve of waiting.get(child) ?? []) resolve()
    waiting.delete(child)
    vfs.publish({ id: `idle-${child}-${before}`, created: 1, type: "session.idle", data: { sessionID: child } })
    expect(await until(() => finishes(vfs).length > before)).toBe(true)
  }
  const deliver = (vfs: Vfs, child: string, ids: number[], agent = RESULT_AGENT, blocker?: boolean) =>
    vfs.run("deliver_result", { result_ids: ids, ...(blocker ? { blocker } : {}) }, { sessionID: child, agent })

  test("a delivery the core refuses is an ordinary failed call, and the retry is credited like the first", async () => {
    let refuse = false
    const vfs = await start({
      sessions: sessionsOf("clean", "retry"),
      respond: (call) => refuse && call.kind === "dispatch" && call.command === "deliver" ? { code: 1, err: "handoff requires a memory entry ID" } : undefined,
    })
    try {
      await launch(vfs, "clean")
      await deliver(vfs, "clean", [1])
      await idle(vfs, "clean")
      await launch(vfs, "retry")
      refuse = true
      await expect(deliver(vfs, "retry", [])).rejects.toThrow("memory entry ID")
      refuse = false
      await deliver(vfs, "retry", [2])
      await idle(vfs, "retry")
      expect(Object.keys(finishes(vfs)[0]).sort()).toEqual(Object.keys(finishes(vfs)[1]).sort())
      expect(vfs.history.executions["root:retry"].delivery).toEqual([2])
      expect(vfs.log.prompts).toEqual([])
    } finally { await vfs.stop() }
  })

  test.each([
    ["pm", [2]],
    ["tpm", [2]],
    ["pm", []],
  ])("a %s producer's delivery %j is credited without ending its child, which only going idle does", async (agent, delivered) => {
    const vfs = await start({ sessions: sessionsOf("producer") })
    try {
      await launch(vfs, "producer", "producer", agent)
      expect(finishes(vfs)).toEqual([])
      if (delivered.length) await deliver(vfs, "producer", delivered, agent)
      expect(finishes(vfs)).toEqual([])
      await idle(vfs, "producer")
      expect(vfs.history.executions["root:producer"].delivery ?? []).toEqual(delivered)
      expect(vfs.log.prompts).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a failed wait for the idle child is no termination, and the next idle settles it", async () => {
    let reachable = false
    const vfs = await start({ sessions: sessionsOf("unreachable"), wait: async () => { if (!reachable) throw new Error("host unavailable") } })
    try {
      await launch(vfs, "unreachable")
      vfs.publish({ id: "idle-down", created: 1, type: "session.idle", data: { sessionID: "unreachable" } })
      expect(await until(() => vfs.log.waits.length > 0)).toBe(true)
      await sleep(DRAIN_MS)
      expect(finishes(vfs)).toEqual([])
      reachable = true
      await idle(vfs, "unreachable")
      expect(vfs.log.prompts).toEqual([])
    } finally { await vfs.stop() }
  })

  test("concurrent producers are credited and ended each by its own child", async () => {
    const vfs = await start({ sessions: sessionsOf("first", "second") })
    try {
      await launch(vfs, "first")
      await launch(vfs, "second")
      await deliver(vfs, "second", [2])
      await deliver(vfs, "first", [1])
      await idle(vfs, "second")
      expect(finishes(vfs).map((request) => request.event)).toEqual(["second"])
      await idle(vfs, "first")
      expect(finishes(vfs).map((request) => request.event)).toEqual(["second", "first"])
      expect([vfs.history.executions["root:first"].delivery, vfs.history.executions["root:second"].delivery]).toEqual([[1], [2]])
    } finally { await vfs.stop() }
  })

  test("a launch callback repeated before and after the child ended finishes its delegation once", async () => {
    const vfs = await start({ sessions: sessionsOf("repeat") })
    const callback = { tool: "subagent", sessionID: "root", agent: ORCHESTRATOR, id: "repeat", status: "completed", input: { agent: RESULT_AGENT, description: "repeat" }, result: { content: "Working", metadata: { sessionID: "repeat", status: "running" } } }
    try {
      await launch(vfs, "repeat")
      await vfs.fire(vfs.tool, "execute.after", callback)
      await deliver(vfs, "repeat", [3])
      await idle(vfs, "repeat")
      await vfs.fire(vfs.tool, "execute.after", callback)
      vfs.publish({ id: "idle-repeat-again", created: 2, type: "session.idle", data: { sessionID: "repeat" } })
      await sleep(DRAIN_MS)
      expect(finishes(vfs)).toHaveLength(1)
      expect(vfs.log.prompts).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a planning lane is admitted without a claim, and its delivery sits between its admission and its end", async () => {
    const vfs = await start({ sessions: sessionsOf("brief", "missing-result") })
    const lifecycle = () => vfs.actions("dispatch").filter((action) => ["prepare", "deliver", "finish"].includes(action))
    try {
      await launch(vfs, "brief")
      await deliver(vfs, "brief", [123, 456])
      await idle(vfs, "brief")
      expect(lifecycle()).toEqual(["prepare", "deliver", "finish"])
      expect(vfs.requests("dispatch", "deliver")[0].result_ids).toEqual([123, 456])
      await launch(vfs, "missing-result")
      await idle(vfs, "missing-result")
      expect(lifecycle()).toEqual(["prepare", "deliver", "finish", "prepare", "finish"])
      expect(vfs.history.executions["root:missing-result"].delivery ?? []).toEqual([])
    } finally { await vfs.stop() }
  })

  test("a verifier that also delivers judges the staged author; neither its verdict nor its delivery ends it", async () => {
    const claims: TestClaim[] = [{ key: "author-1", root_session_id: "root", work_unit_id: "writer", agent_id: "dev", target_instance: "dev", active: true, scope: ["a.go"] }]
    const grants = ["vfs_bind", "vfs_read", "vfs_verify"].map((name) => ({ action: name, resource: name, effect: "allow" }))
    const vfs = await start({
      sessions: sessionsOf("review"), claims, permissions: { verify: grants },
      respond: (call) => {
        if (call.command !== "adopt-gates") return undefined
        const gate = claims.find((c) => c.agent_id === "verify" && c.pending)
        return json({ ok: true, gates: gate ? [{ key: gate.key, author_key: "author-1", scope: ["a.go"] }] : [] })
      },
    })
    const reviewer: Ctx = { sessionID: "review", agent: "verify" }
    try {
      await launch(vfs, "review", "review", "verify", { author_keys: ["author-1"] })
      const context = { agent: "verify", sessionID: "review", tools: {}, system: systemEntries() }
      await vfs.fire(vfs.session, "context", context)
      const notice = context.system.map((part) => part.text).join("\n")
      expect(notice).toContain(promptChunks("context.gate_notice")[0])
      expect(notice).toContain(prompt("context.deliver_result_reminder", { unit: "review" }))
      await vfs.run("vfs_verify", { author_key: "author-1", pass: true, finding: "reviewed" }, reviewer)
      expect(vfs.history.executions["root:review"].delivery ?? []).toEqual([])
      expect(finishes(vfs)).toEqual([])
      await deliver(vfs, "review", [55], "verify")
      await idle(vfs, "review")
      expect(vfs.history.executions["root:review"].delivery).toEqual([55])
    } finally { await vfs.stop() }
  })

  test("an author is never reminded to deliver, and marks the blocker that ends its unit through deliver_result", async () => {
    const grants = ["vfs_bind", "vfs_write"].map((name) => ({ action: name, resource: "*", effect: "allow" }))
    const vfs = await start({
      sessions: sessionsOf("writer"), permissions: { dev: grants },
      claims: [claim({ work_unit_id: "writer", pending: true, scope: ["a.go"] })],
    })
    try {
      await launch(vfs, "writer", "writer", "dev")
      const context = { agent: "dev", sessionID: "writer", tools: {}, system: systemEntries() }
      await vfs.fire(vfs.session, "context", context)
      const notice = context.system.map((part) => part.text).join("\n")
      expect(notice).toContain(prompt("context.author_notice", { unit: "writer", scope: "a.go", unbound: "", conduct: prompt("context.author_conduct_write") }))
      expect(notice).not.toContain("deliver_result")
      await deliver(vfs, "writer", [7], "dev", true)
      expect(vfs.history.executions["root:writer"].delivery).toEqual([7])
      expect(vfs.requests("dispatch", "deliver").at(-1)).toMatchObject({ blocker: true })
      await idle(vfs, "writer")
      expect(vfs.log.prompts).toEqual([])
    } finally { await vfs.stop() }
  })
})
