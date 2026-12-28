import { afterAll, beforeAll, describe, expect, test } from "bun:test"
import { mkdtempSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { Error as ToolError } from "@opencode/plugin/promise/tool"
import { z } from "zod"
import { CONFIRM, TAKT_AI, patchGlobal, prompt, promptChunks, setupPlugin } from "./test-support"

// The plugin is rendered the way the deployment renders it (the Go renderer), so the hook runs against a
// fake /admin on a real Unix socket of this test's own.
const WORKSPACE = "/workspace"
const KEY = "ws-key"
const dir = mkdtempSync(join(tmpdir(), "takt-memory-test-"))
const SOCKET = join(dir, "memory.sock")
let memoryPlugin: { setup: (ctx: never) => unknown }

beforeAll(async () => { memoryPlugin = (await import("./takt-memory")).default })
afterAll(() => { rmSync(dir, { recursive: true, force: true }) })

type AdminCall = { tool: string; args: Record<string, unknown> }
type HookEvent = { tool: string; sessionID: string; agent: string; messageID: string; id: string; input: unknown }
type AfterEvent = HookEvent & ({ status: "completed"; result: unknown } | { status: "error"; error: ToolError })

// BindAnswer is what the fake service answers a bind: its structured result, or the refusal it returns.
type BindAnswer = { result: Record<string, unknown> } | { refusal: string }
// serviceBind answers as the service does: a record to check carries its own title, which the matrix keeps.
const serviceBind = (args: Record<string, unknown>): BindAnswer =>
  ({ result: args.record && typeof args.record === "object" && "title" in args.record ? { title: args.record.title } : {} })

// fakeAdmin answers /admin as the service does: it requires the headers the Streamable HTTP transport requires.
function fakeAdmin(answer: (args: Record<string, unknown>) => BindAnswer = serviceBind) {
  const calls: AdminCall[] = []
  const server = Bun.serve({
    unix: SOCKET,
    async fetch(req) {
      const accept = req.headers.get("accept") ?? ""
      if (req.headers.get("content-type") !== "application/json" || !accept.includes("application/json") || !accept.includes("text/event-stream")) return new Response("bad headers", { status: 400 })
      const body = z.object({ id: z.string(), params: z.object({ name: z.string(), arguments: z.record(z.string(), z.unknown()) }) }).parse(await req.json())
      calls.push({ tool: body.params.name, args: body.params.arguments })
      const answered = answer(body.params.arguments)
      if ("refusal" in answered) return Response.json({ jsonrpc: "2.0", id: body.id, result: { isError: true, content: [{ type: "text", text: answered.refusal }] } })
      return Response.json({ jsonrpc: "2.0", id: body.id, result: { content: [{ type: "text", text: JSON.stringify(answered.result) }], structuredContent: answered.result } })
    },
  })
  return { calls, stop: () => server.stop(true) }
}

type Options = {
  sessions?: Record<string, { parentID?: string }>
  effects?: Array<"allow" | "deny">
  // Whether the service is already running when the plugin starts; otherwise `start` brings it up on the nth run.
  running?: boolean
  startsService?: boolean
  bind?: (args: Record<string, unknown>) => BindAnswer
}

async function startMemory(options: Options = {}) {
  const spawns: string[][] = []
  const cwds: Array<string | undefined> = []
  let admin = options.running === false ? undefined : fakeAdmin(options.bind)
  const created: Array<{ action: string; resources: string[]; metadata: Record<string, unknown> }> = []
  const effects = [...(options.effects ?? [])]
  const restoreSpawn = patchGlobal(Bun, "spawn", (argv: string[], spawnOptions: { cwd?: string }) => {
    // Refusal telemetry is not a service start.
    if (argv[1] === "obs") return { stdin: { write() {}, end() {} }, stdout: "", stderr: "", exited: Promise.resolve(0) }
    spawns.push(argv)
    cwds.push(spawnOptions.cwd)
    if (options.startsService && spawns.length > 1) admin = fakeAdmin(options.bind)
    return { stdout: `${JSON.stringify({ workspace: KEY, socket: SOCKET })}\n`, stderr: "", exited: Promise.resolve(0) }
  })
  let hook: (event: HookEvent) => Promise<void> = async () => {}
  let after: (event: AfterEvent) => Promise<void> = async () => {}
  const hookNames: string[] = []
  const cleanup = await setupPlugin(memoryPlugin.setup, {
    location: { directory: WORKSPACE },
    session: { async get({ sessionID }: { sessionID: string }) { return { id: sessionID, ...options.sessions?.[sessionID] } } },
    tool: { async hook(name: string, callback: unknown) {
      hookNames.push(name)
      if (typeof callback !== "function") throw new Error(`hook ${name} is not callable`)
      const run = async (event: unknown) => { await Reflect.apply(callback, undefined, [event]) }
      if (name === "execute.after") after = async (event: AfterEvent) => { await run(event) }
      else hook = async (event: HookEvent) => { await run(event) }
      return { dispose() {} }
    } },
    permission: { async assert(request: { action: string; resources: string[]; metadata: Record<string, unknown> }) {
      created.push(request)
      if (effects.shift() === "deny") throw new Error(`Permission denied: ${request.action}`)
    } },
  })
  return {
    spawns, cwds, created, hookNames, hook: (event: HookEvent) => hook(event),
    after: async (event: AfterEvent) => { await after(event); return event },
    calls: () => admin?.calls ?? [],
    run: (tool: string, input: unknown, agent = "dev", sessionID = "root") =>
      hook({ tool: `takt_memory_${tool}`, sessionID, agent, messageID: "message", id: "tool-call", input }),
    stop() { cleanup(); admin?.stop(); restoreSpawn() },
  }
}

const record = (extra: Record<string, unknown> = {}) => ({ nature: "observation", scope: "workspace", title: "t", content: "c", evidence: "e", ...extra })
const globalRecord = record({ scope: "global", nature: "decision", title: "prefers tabs", content: "always tabs" })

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
      expect(memory.spawns).toEqual([[TAKT_AI, "memory", "start"]])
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
      await expect(memory.run("record", record(), "intruder")).rejects.toThrow(prompt("refusal.memory.non_crew_agent", { agent: "intruder" }))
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
    const memory = await startMemory({ running: false, sessions: { child: { parentID: "root" } } })
    try {
      await expect(memory.run("search", { query: "x", scope: "workspace" })).rejects.toThrow(promptChunks("refusal.memory.service_unavailable")[0])
      await expect(memory.run("search", { query: "x", scope: "workspace" }, "dev", "child")).rejects.toThrow("End your turn stating this failure.")
      expect(memory.spawns).toHaveLength(3)
    } finally { memory.stop() }
  })
})

describe("global tier", () => {
  test("workspace content in a global record is refused, naming workspace scope", async () => {
    const memory = await startMemory()
    try {
      for (const field of [{ content: "see\n```go\nx\n```" }, { title: `in ${WORKSPACE}/src` }, { evidence: `${WORKSPACE}/a.go` }]) {
        await expect(memory.run("record", { ...globalRecord, ...field })).rejects.toThrow(prompt("refusal.memory.global_tier_workspace_content"))
      }
      expect(memory.created).toEqual([])
      expect(memory.calls()).toEqual([])
    } finally { memory.stop() }
  })

  test("a global record is checked, asks the user, then binds the approved arguments as its grant", async () => {
    const memory = await startMemory()
    try {
      await memory.run("record", globalRecord)
      expect(memory.created).toMatchObject([{ action: `${CONFIRM}memory_global`, resources: ["prefers tabs"], metadata: { title: "prefers tabs", content: "always tabs" } }])
      expect(memory.calls()).toEqual([
        { tool: "bind", args: expect.objectContaining({ record: globalRecord }) },
        { tool: "bind", args: expect.objectContaining({ grants: [globalRecord] }) },
      ])
    } finally { memory.stop() }
  })

  test("the user approves the title the service says the record will carry", async () => {
    const resolved = "Traceability Matrix: ship it: Owning node"
    const memory = await startMemory({ bind: (args) => ({ result: args.record ? { title: resolved } : {} }) })
    try {
      await memory.run("record", record({ title: "Owning node", user_order: true }), "tpm")
      expect(memory.created).toMatchObject([{ resources: [resolved], metadata: { title: resolved } }])
    } finally { memory.stop() }
  })

  test("a record the service refuses never asks the user and leaves no grant", async () => {
    const refusal = "only qa creates the matrix root"
    const memory = await startMemory({ bind: (args) => (args.record ? { refusal } : serviceBind(args)) })
    try {
      await expect(memory.run("record", { ...globalRecord, user_order: true }, "tpm")).rejects.toThrow(refusal)
      expect(memory.created).toEqual([])
      expect(memory.calls().some(call => "grants" in call.args)).toBe(false)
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

  test("a denial throws and no grant is bound", async () => {
    const memory = await startMemory({ effects: ["deny"] })
    try {
      await expect(memory.run("record", globalRecord)).rejects.toThrow(`Permission denied: ${CONFIRM}memory_global`)
      expect(memory.calls().some(call => "grants" in call.args)).toBe(false)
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
