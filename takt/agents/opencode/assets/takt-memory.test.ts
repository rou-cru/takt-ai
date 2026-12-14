import { afterAll, beforeAll, describe, expect, test } from "bun:test"
import { mkdtempSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { Error as ToolError } from "@opencode/plugin/promise/tool"

// CONFIRM is the unrendered prefix of every consent the plugin asserts.
const CONFIRM = "__TAKT_CONFIRMATION_PREFIX__"
// The plugin is rendered the way the deployment renders it (test-render.ts), so the hook runs against a
// fake /admin on a real Unix socket of this test's own.
const WORKSPACE = "/workspace"
const KEY = "ws-key"
const dir = mkdtempSync(join(tmpdir(), "takt-memory-test-"))
const SOCKET = join(dir, "memory.sock")
let memoryPlugin: { setup: (ctx: never) => unknown }

beforeAll(async () => { memoryPlugin = (await import("./takt-memory")).default })
afterAll(() => { rmSync(dir, { recursive: true, force: true }) })

type Described = { id: number; exists: boolean; title?: string; outgoing?: Array<{ entry: number; kind: string }> }
type AdminCall = { tool: string; args: Record<string, unknown> }
type HookEvent = { tool: string; sessionID: string; agent: string; messageID: string; id: string; input: unknown }
type AfterEvent = HookEvent & ({ status: "completed"; result: unknown } | { status: "error"; error: ToolError })

// fakeAdmin answers /admin as the service does: it requires the headers the Streamable HTTP transport requires.
function fakeAdmin(entries: Described[]) {
  const calls: AdminCall[] = []
  const server = Bun.serve({
    unix: SOCKET,
    async fetch(req) {
      const accept = req.headers.get("accept") ?? ""
      if (req.headers.get("content-type") !== "application/json" || !accept.includes("application/json") || !accept.includes("text/event-stream")) return new Response("bad headers", { status: 400 })
      const body = await req.json() as { id: string; params: { name: string; arguments: Record<string, unknown> } }
      calls.push({ tool: body.params.name, args: body.params.arguments })
      const structured = body.params.name === "describe"
        ? { entries: (body.params.arguments.ids as number[]).map(id => entries.find(e => e.id === id) ?? { id, exists: false }) }
        : {}
      return Response.json({ jsonrpc: "2.0", id: body.id, result: { content: [{ type: "text", text: "{}" }], structuredContent: structured } })
    },
  })
  return { calls, stop: () => server.stop(true) }
}

type Options = {
  entries?: Described[]
  sessions?: Record<string, { parentID?: string }>
  effects?: Array<"allow" | "deny">
  // Whether the service is already running when the plugin starts; otherwise `start` brings it up on the nth run.
  running?: boolean
  startsService?: boolean
  // The agents the host defines; the plugin may add rules to them at setup.
  agents?: AgentDouble[]
}

type AgentDouble = { id: string; permissions: Array<{ action: string; resource: string; effect: string }> }

async function startMemory(options: Options = {}) {
  const runtime = globalThis as unknown as { Bun: { spawn: (...args: never[]) => unknown } }
  const originalSpawn = runtime.Bun.spawn
  const spawns: string[][] = []
  const cwds: Array<string | undefined> = []
  let admin = options.running === false ? undefined : fakeAdmin(options.entries ?? [])
  const created: Array<{ action: string; resources: string[]; metadata: Record<string, unknown> }> = []
  const effects = [...(options.effects ?? [])]
  runtime.Bun.spawn = ((argv: string[], spawnOptions: { cwd?: string }) => {
    spawns.push(argv)
    cwds.push(spawnOptions.cwd)
    if (options.startsService && spawns.length > 1) admin = fakeAdmin(options.entries ?? [])
    return { stdout: `${JSON.stringify({ workspace: KEY, socket: SOCKET })}\n`, stderr: "", exited: Promise.resolve(0) }
  }) as typeof originalSpawn
  let hook: (event: HookEvent) => Promise<void> = async () => {}
  let after: (event: AfterEvent) => Promise<void> = async () => {}
  const hookNames: string[] = []
  const agents = options.agents ?? []
  const cleanup = await memoryPlugin.setup({
    location: { directory: WORKSPACE },
    agent: { async transform(callback: (editor: { list(): AgentDouble[]; update(id: string, change: (agent: AgentDouble) => void): void }) => void) {
      callback({ list: () => agents, update: (id, change) => { const agent = agents.find((candidate) => candidate.id === id); if (agent) change(agent) } })
      return { dispose() {} }
    } },
    session: { async get({ sessionID }: { sessionID: string }) { return { id: sessionID, ...options.sessions?.[sessionID] } } },
    tool: { async hook(name: string, callback: typeof hook) { hookNames.push(name); if (name === "execute.after") after = callback as never; else hook = callback; return { dispose() {} } } },
    permission: { async assert(request: { action: string; resources: string[]; metadata: Record<string, unknown> }) {
      created.push(request)
      if (effects.shift() === "deny") throw new Error(`Permission denied: ${request.action}`)
    } },
  } as never)
  return {
    spawns, cwds, created, hookNames, agents, hook: (event: HookEvent) => hook(event),
    after: async (event: AfterEvent) => { await after(event); return event },
    calls: () => admin?.calls ?? [],
    run: (tool: string, input: unknown, agent = "dev", sessionID = "root") =>
      hook({ tool: `takt_memory_${tool}`, sessionID, agent, messageID: "message", id: "tool-call", input }),
    stop() { if (typeof cleanup === "function") cleanup(); admin?.stop(); runtime.Bun.spawn = originalSpawn },
  }
}

const record = (extra: Record<string, unknown> = {}) => ({ nature: "observation", scope: "workspace", title: "t", content: "c", evidence: "e", ...extra })
const globalRecord = record({ scope: "global", nature: "decision", title: "prefers tabs", content: "always tabs" })
const MATRIX = "Traceability Matrix: ship it"

describe("binding", () => {
  test("every memory call binds its caller first and no process runs per call", async () => {
    const memory = await startMemory({ sessions: { child: { parentID: "mid" }, mid: { parentID: "top" } } })
    try {
      await memory.run("search", { query: "x", scope: "workspace" }, "dev", "child")
      await memory.run("read", { id: 1 }, "dev", "child")
      await memory.run("record", record(), "takt", "top")
      expect(memory.hookNames).toEqual(["execute.before", "execute.after"])
      expect(memory.calls()).toEqual([
        { tool: "bind", args: { host_session: "child", agent: "dev", claimed_root: "top", workspace: KEY } },
        { tool: "bind", args: { host_session: "child", agent: "dev", claimed_root: "top", workspace: KEY } },
        { tool: "bind", args: { host_session: "top", agent: "takt", claimed_root: "top", workspace: KEY } },
      ])
      expect(memory.spawns).toEqual([["takt-ai", "memory", "start"]])
      expect(memory.cwds).toEqual([WORKSPACE])
    } finally { memory.stop() }
  })

  test("a tool that is not a memory tool is left alone", async () => {
    const memory = await startMemory()
    try {
      await memory.run("record", record(), "dev")
      const before = memory.calls().length
      await memory.hook({ tool: "shell", sessionID: "root", agent: "dev", messageID: "m", id: "i", input: {} })
      expect(memory.calls()).toHaveLength(before)
    } finally { memory.stop() }
  })

  test("an author outside the crew roster is refused and nothing is bound", async () => {
    const memory = await startMemory()
    try {
      await expect(memory.run("record", record(), "intruder")).rejects.toThrow('"intruder" is not a Takt crew member')
      expect(memory.calls()).toEqual([])
    } finally { memory.stop() }
  })
})

describe("recovery through start", () => {
  test("a silent socket makes the call start the service once and retry", async () => {
    const memory = await startMemory({ running: false, startsService: true })
    try {
      await memory.run("search", { query: "x", scope: "workspace" })
      expect(memory.spawns).toHaveLength(2)
      expect(memory.calls().map(c => c.tool)).toEqual(["bind"])
    } finally { memory.stop() }
  })

  test("a service that still does not answer refuses the call as unavailable after one start", async () => {
    const memory = await startMemory({ running: false })
    try {
      await expect(memory.run("search", { query: "x", scope: "workspace" })).rejects.toThrow("The Takt memory service is unavailable")
      expect(memory.spawns).toHaveLength(2)
    } finally { memory.stop() }
  })
})

describe("consent rule", () => {
  test("every agent asks the user for each confirmation last, and only once", async () => {
    const consent = { action: `${CONFIRM}*`, resource: "*", effect: "ask" }
    const allowAll = { action: "*", resource: "*", effect: "allow" }
    const memory = await startMemory({ agents: [{ id: "dev", permissions: [allowAll] }, { id: "qa", permissions: [allowAll, consent] }] })
    try {
      expect(memory.agents).toEqual([{ id: "dev", permissions: [allowAll, consent] }, { id: "qa", permissions: [allowAll, consent] }])
    } finally { memory.stop() }
  })
})

describe("global tier", () => {
  test("workspace content in a global record is refused, naming workspace scope", async () => {
    const memory = await startMemory()
    try {
      for (const field of [{ content: "see\n```go\nx\n```" }, { title: `in ${WORKSPACE}/src` }, { evidence: `${WORKSPACE}/a.go` }]) {
        await expect(memory.run("record", { ...globalRecord, ...field })).rejects.toThrow("scope workspace")
      }
      expect(memory.created).toEqual([])
      expect(memory.calls()).toEqual([])
    } finally { memory.stop() }
  })

  test("a global record asks the user, then binds the approved arguments as its grant", async () => {
    const memory = await startMemory()
    try {
      await memory.run("record", globalRecord)
      expect(memory.created).toMatchObject([{ action: `${CONFIRM}memory_global`, resources: ["prefers tabs"], metadata: { title: "prefers tabs", content: "always tabs" } }])
      expect(memory.calls()).toEqual([{ tool: "bind", args: expect.objectContaining({ grants: [globalRecord] }) }])
    } finally { memory.stop() }
  })

  test("a user-ordered record asks its own question; a global one asks twice", async () => {
    const memory = await startMemory()
    try {
      await memory.run("record", record({ user_order: true }))
      await memory.run("record", { ...globalRecord, user_order: true })
      expect(memory.created.map(c => c.action)).toEqual(["memory_user_order", "memory_global", "memory_user_order"].map(action => `${CONFIRM}${action}`))
      expect(memory.created[0].metadata).toMatchObject({ question: "Did you order recording this?" })
    } finally { memory.stop() }
  })

  test("a denial throws and nothing is bound", async () => {
    const memory = await startMemory({ effects: ["deny"] })
    try {
      await expect(memory.run("record", globalRecord)).rejects.toThrow(`Permission denied: ${CONFIRM}memory_global`)
      expect(memory.calls()).toEqual([])
    } finally { memory.stop() }
  })

  test("an ordinary workspace record asks nothing and carries no grant", async () => {
    const memory = await startMemory()
    try {
      await memory.run("record", record())
      expect(memory.created).toEqual([])
      expect(memory.calls()[0].args).not.toHaveProperty("grants")
    } finally { memory.stop() }
  })
})

describe("traceability matrix", () => {
  const entries: Described[] = [
    { id: 1, exists: true, title: MATRIX },
    { id: 2, exists: true, title: `${MATRIX}: Owning node`, outgoing: [{ entry: 1, kind: "supplements" }] },
    // An external revision of the column keeps the chain; it is the head the next version supersedes.
    { id: 3, exists: true, title: "revised by hand", outgoing: [{ entry: 2, kind: "supersedes" }] },
    { id: 4, exists: true, title: `${MATRIX}: Evidence`, outgoing: [{ entry: 1, kind: "supplements" }] },
    { id: 9, exists: true, title: "an unrelated fact" },
  ]
  const column = (title: string, relates_to?: unknown) => record({ title, relates_to })
  const refused = async (agent: string, input: unknown, message: string) => {
    const memory = await startMemory({ entries })
    try {
      await expect(memory.run("record", input, agent)).rejects.toThrow(message)
      expect(memory.calls().filter(c => c.tool === "bind")).toEqual([])
    } finally { memory.stop() }
  }
  const accepted = async (agent: string, input: unknown) => {
    const memory = await startMemory({ entries })
    try {
      await memory.run("record", input, agent)
      expect(memory.calls().at(-1)?.tool).toBe("bind")
    } finally { memory.stop() }
  }

  test("only qa creates the root, titled with its objective", async () => {
    await accepted("qa", column(MATRIX))
    await refused("tpm", column(MATRIX), "Only qa creates the traceability matrix root")
    await refused("qa", column("Traceability Matrix"), `\`${"Traceability Matrix: "}<objective>\``)
    await refused("dev", column(MATRIX), "Only qa, tpm and verify write the traceability matrix")
  })

  test("a column's first version supplements the root under its exact title", async () => {
    await accepted("tpm", column(`${MATRIX}: Owning node`, { id: 1, relation: "supplements" }))
    await accepted("verify", column(`${MATRIX}: Evidence`, { id: 1, relation: "supplements" }))
    await refused("tpm", column("Owning node", { id: 1, relation: "supplements" }), `Title this entry exactly \`${MATRIX}: Owning node\``)
    await refused("verify", column(`${MATRIX}: Owning node`, { id: 1, relation: "supplements" }), `\`${MATRIX}: Evidence\``)
    await refused("tpm", column(`${MATRIX}: Owning node`), "supplements")
    await refused("tpm", column(`${MATRIX}: Owning node`, { id: 1, relation: "exception-to" }), "supplements for its first version or supersedes")
  })

  test("a later version supersedes the head of its own chain, whoever wrote that head", async () => {
    await accepted("tpm", column(`${MATRIX}: Owning node`, { id: 3, relation: "supersedes" }))
    await refused("tpm", column(`${MATRIX}: Owning node`, { id: 4, relation: "supersedes" }), "which is not yours")
    await refused("tpm", column(`${MATRIX}: Owning node`, { id: 9, relation: "supersedes" }), "not a matrix column chain")
  })

  test("a record the matrix refuses never asks the user", async () => {
    const memory = await startMemory({ entries })
    try {
      await expect(memory.run("record", { ...column(MATRIX), scope: "global" }, "tpm")).rejects.toThrow("Only qa creates the traceability matrix root")
      expect(memory.created).toEqual([])
    } finally { memory.stop() }
  })

  test("a dispute and an unrelated record stay open to any author", async () => {
    await accepted("dev", record({ title: "the matrix is wrong", relates_to: { id: 2, relation: "disputes" } }))
    await accepted("dev", record({ relates_to: { id: 9, relation: "supplements" } }))
  })
})

describe("rejected arguments", () => {
  const INVALID = 'Invalid arguments for tool "takt_memory_record":\n- nature: Missing key\n\nUpdate the arguments and call the tool again.'
  const failed = (tool: string, message: string): AfterEvent =>
    ({ tool, sessionID: "root", agent: "architect", messageID: "m", id: "i", input: {}, status: "error", error: new ToolError({ message, metadata: { kept: true } }) })
  const messageOf = (event: AfterEvent) => event.status === "error" ? event.error.message : ""

  test("a memory call the host rejected for its arguments learns where the contract is", async () => {
    const memory = await startMemory()
    try {
      const event = await memory.after(failed("takt_memory_record", INVALID))
      expect(messageOf(event)).toStartWith(INVALID)
      expect(messageOf(event)).toContain('return search({ query: "takt_memory_record" })')
      expect(event.status === "error" && event.error).toBeInstanceOf(ToolError)
      expect(event).toMatchObject({ error: { metadata: { kept: true } } })
    } finally { memory.stop() }
  })

  test("any other outcome is left as it was", async () => {
    const memory = await startMemory()
    try {
      const refusal = "a decision requires evidence; state what it rests on"
      expect(messageOf(await memory.after(failed("takt_memory_record", refusal)))).toBe(refusal)
      expect(messageOf(await memory.after(failed("shell", INVALID)))).toBe(INVALID)
      const completed: AfterEvent = { tool: "takt_memory_record", sessionID: "root", agent: "architect", messageID: "m", id: "i", input: {}, status: "completed", result: { content: [] } }
      expect(await memory.after(completed)).toEqual({ ...completed })
    } finally { memory.stop() }
  })
})
