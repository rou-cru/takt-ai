import { Database } from "bun:sqlite"
import { expect, test } from "bun:test"
import { createHash } from "node:crypto"
import { existsSync, mkdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs"
import { resolve } from "node:path"
import { z } from "zod"
import vfsPlugin from "../takt-vfs"
import { promptChunks, setupPlugin } from "../test-support"
import { type Ctx, type Tools, HOME, call, coordination, run, scratch, toolEditor, withoutCodegraph } from "./support"

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))
const sessionNotFound = () => Object.assign(new Error("session not found"), { _tag: "SessionNotFoundError" })
const StateSchema = z.object({
  Recovery: z.unknown().optional(), Interrupted: z.record(z.string(), z.unknown()).nullish(),
  Deltas: z.record(z.string(), z.object({ Files: z.record(z.string(), z.unknown()) }).loose()).nullish(),
}).loose()
const ExecutionSchema = z.object({ settled: z.boolean().optional(), ready: z.boolean().optional(), cancelling: z.boolean().optional(), child: z.string().optional() }).loose()

// Faults are injected only at the persisted-state/host boundary. The rendered plugin and all
// operation, ownership, repair and admission decisions are real.
test("normal flow repairs, orphan correlation and lent-interface repairs run through the real CLI", async () => {
  const { workspace, stateRoot } = scratch()
  const restoreSpawn = withoutCodegraph({ stderr: "index unavailable", exitCode: 1 })
  const wsStateRoot = resolve(stateRoot, "workspaces", createHash("sha256").update(realpathSync(workspace)).digest("hex").slice(0, 16))
  const dbPath = resolve(wsStateRoot, "vfs", "vfs.sqlite")
  // One short-lived handle per access: the CLI under test writes the same file.
  const withDB = <T>(use: (db: Database) => T): T => {
    const db = new Database(dbPath)
    try { db.exec("PRAGMA busy_timeout = 10000"); return use(db) } finally { db.close() }
  }
  const readState = () => StateSchema.parse(JSON.parse(withDB((db) => z.object({ data: z.string() }).parse(db.query("SELECT CAST(data AS TEXT) AS data FROM state WHERE id=1").get()).data)))
  const writeState = (state: unknown) => withDB((db) => db.query("UPDATE state SET data=? WHERE id=1").run(JSON.stringify(state)))
  const history = (request: Record<string, unknown>) => ExecutionSchema.parse(coordination(workspace, request))
  const dispatch = (request: Record<string, unknown>) => coordination(workspace, request)

  const events: Array<Record<string, unknown>> = []
  const hooks = new Map<string, unknown[]>()
  const contexts: unknown[] = []
  const tools: Tools = new Map()
  const sessions = new Map<string, Record<string, unknown>>([["root", {}], ["other-root", {}]])
  const messages = new Map<string, unknown[]>()
  let wake: (() => void) | undefined
  let finished = false
  let beforeApproval: (request: unknown) => Promise<void> | void = async () => {}
  let approvalCount = 0
  const idleSessions = new Set<string>()
  const idleWaiters = new Map<string, () => void>()
  const markIdle = (child: string) => { idleSessions.add(child); idleWaiters.get(child)?.(); idleWaiters.delete(child) }
  const waitForIdle = async ({ sessionID }: { sessionID: string }) => {
    if (sessions.get(sessionID)?.running && !idleSessions.has(sessionID) && !existsSync(resolve(HOME, "interrupted"))) await new Promise<void>((resolve) => idleWaiters.set(sessionID, resolve))
  }
  async function* stream() {
    for (;;) {
      if (events.length) { yield events.shift(); continue }
      if (finished) return
      await new Promise<void>((resolve) => { wake = resolve })
    }
  }
  const publish = (event: Record<string, unknown>) => { events.push(event); wake?.() }
  const missing = (sessionID: string) => { if (!sessions.has(sessionID)) throw sessionNotFound() }
  const dispose = async () => ({ dispose() {} })
  const cleanup = await setupPlugin(vfsPlugin.setup, {
    location: { directory: workspace },
    session: {
      get: async ({ sessionID }: { sessionID: string }) => { missing(sessionID); return sessions.get(sessionID) },
      context: async ({ sessionID }: { sessionID: string }) => { missing(sessionID); return messages.get(sessionID) ?? [] },
      hook: async (name: string, callback: unknown) => { if (name === "context") contexts.push(callback); return { dispose() {} } },
      interrupt: async ({ sessionID }: { sessionID: string }) => { markIdle(sessionID) },
      wait: waitForIdle, prompt: async () => {}, synthetic: async () => {},
      create: async () => { sessions.set("lent", {}); return { id: "lent" } },
    },
    agent: { get: async () => ({ data: { permissions: [{ action: "*", resource: "*", effect: "allow" }] } }) },
    tool: {
      hook: async (name: string, callback: unknown) => { hooks.set(name, [...(hooks.get(name) ?? []), callback]); return { dispose() {} } },
      transform: async (callback: (editor: ReturnType<typeof toolEditor>) => void) => { callback(toolEditor(tools)); return { dispose() {} } },
    },
    permission: { hook: dispose, assert: async (request: unknown) => { approvalCount++; await beforeApproval(request) } },
    shell: { hook: dispose },
    event: { subscribe: () => ({ [Symbol.asyncIterator]: stream }) },
  })
  const root: Ctx = { sessionID: "root", agent: "takt", id: "root-tool", messageID: "root-message" }
  const other: Ctx = { ...root, sessionID: "other-root" }
  const fire = async (name: string, event: Record<string, unknown>) => { for (const callback of hooks.get(name) ?? []) await call(callback, event) }
  const context = async (sessionID: string, agent: string) => { for (const callback of contexts) await call(callback, { sessionID, agent, system: [] }) }
  const base = (content: string) => ({ present: true, content: Buffer.from(content).toString("base64"), mode: 384 })
  const file = (name: string) => resolve(workspace, name)
  const execution = (dispatchID: string) => history({ action: "execution", dispatch: dispatchID })

  try {
    // The real CLI issues the attempt, claim, binding, and staged work.
    writeFileSync(file("a.txt"), "base", { mode: 0o600 })
    await run(tools, "dispatch_inputs", { work_unit_id: "author", result_ids: [] }, root)
    const key = JSON.parse((await run(tools, "claim_assign", { work_unit_id: "author", agent: "dev", scope: ["a.txt"] }, root)).content).key
    await fire("execute.before", { ...root, id: "author-call", tool: "subagent", input: { description: "author", agent: "dev" } })
    sessions.set("child", { parentID: "root", title: "author", time: { created: Date.now() } })
    await context("child", "dev")
    const child: Ctx = { sessionID: "child", agent: "dev" }
    await run(tools, "vfs_bind", { scope: ["a.txt"] }, child)
    await run(tools, "vfs_write", { path: "a.txt", content: "candidate" }, child)
    await fire("execute.after", { ...root, id: "author-call", tool: "subagent", status: "completed", result: { content: "running", metadata: { sessionID: "child", status: "running" } } })
    markIdle("child"); publish({ id: "author-idle", type: "session.idle", data: { sessionID: "child" } })
    for (let i = 0; i < 100 && !execution("root:author-call").settled; i++) await sleep(5)
    expect(execution("root:author-call").settled).toBeTruthy()
    const inject = async (content: string) => {
      const state = readState()
      state.Recovery = { Agent: key, Items: [{ Path: "a.txt", Temp: ".takt-test-temp", Before: base("base"), After: base("candidate") }], Intent: 1, Dirs: [] }
      writeState(state)
      writeFileSync(file("a.txt"), content, { mode: 0o600 })
    }
    await inject("candidate")
    // Specialist gets useful diagnostics, but no repair or consent is consumed.
    await expect(run(tools, "vfs_read", { path: "a.txt" }, { sessionID: "child", agent: "dev", id: "read", messageID: "m" })).rejects.toThrow(promptChunks("refusal.vfs.repair_non_interlocutor")[0])
    expect(approvalCount).toBe(0)
    expect(readState().Recovery).toBeTruthy()
    // A different root can approve the concrete restoration; ownership still
    // refuses consolidation of the previous root's work.
    await run(tools, "claim_list", {}, other)
    expect(readFileSync(file("a.txt"), "utf8")).toBe("base")
    expect(readState().Recovery).toBeNull()
    await expect(run(tools, "vfs_consolidate", { author_key: key }, other)).rejects.toThrow(/another root|does not belong|identity/)
    // State changed during approval: no restoration of the new physical content.
    await inject("candidate")
    beforeApproval = async () => writeFileSync(file("a.txt"), "external")
    await expect(run(tools, "claim_list", {}, root)).rejects.toThrow(/approval is stale/)
    expect(readFileSync(file("a.txt"), "utf8")).toBe("external")
    expect(readState().Recovery).toBeTruthy()
    beforeApproval = async () => {}
    await run(tools, "claim_list", {}, root)
    expect(readState().Recovery).toBeNull()
    expect(Object.keys(readState().Interrupted ?? {}).some((id) => id.startsWith("manifest/"))).toBe(true)
    await expect(run(tools, "vfs_consolidate", { author_key: key }, root)).rejects.toThrow(/physical base changed/)
    expect(readState().Deltas?.[key]?.Files["a.txt"]).toBeTruthy()
    await run(tools, "dispatch_inputs", { work_unit_id: "next", result_ids: [] }, root)
    const admission = { ...root, id: "next-call", tool: "subagent", input: { description: "next", agent: "spec" } }
    await fire("execute.before", admission)
    expect(execution("root:next-call").ready).toBe(true)
    // Native orphan correlation checks the exact call even after its child vanished.
    await fire("execute.after", { ...admission, status: "error", error: { message: "cancelled" } })
    await run(tools, "dispatch_inputs", { work_unit_id: "orphan", result_ids: [] }, root)
    dispatch({ action: "prepare", event: "orphan", session: "root", agent: "spec", dispatch: "root:orphan-call", caller: "root", owner: "dead" })
    dispatch({ action: "attach_child", dispatch: "root:orphan-call", child: "deleted-child", agent: "spec" })
    messages.set("root", [{ type: "assistant", content: [{ type: "tool", name: "subagent", id: "orphan-call", state: { status: "error" } }] }])
    await run(tools, "dispatch_inputs", { work_unit_id: "after-orphan", result_ids: [] }, root)
    await run(tools, "claim_assign", { work_unit_id: "after-orphan", agent: "dev", scope: ["b.txt"] }, root)
    await fire("execute.before", { ...root, id: "after-orphan", tool: "subagent", input: { description: "after-orphan", agent: "dev" } })
    expect(execution("root:orphan-call").settled).toBe(true)

    // Telemetry failure does not block repair or weaken VFS. Every decision still
    // uses the separate authoritative store and history.
    // An ingest still in flight may recreate the store between the two calls.
    const store = resolve(wsStateRoot, "events.db")
    for (let i = 0; ; i++) {
      rmSync(store, { recursive: true, force: true })
      try { mkdirSync(store); break } catch (error) {
        if (!(error instanceof Error && "code" in error && error.code === "EEXIST") || i >= 100) throw error
        await sleep(10)
      }
    }
    sessions.set("telemetry-child", { parentID: "root", title: "after-orphan", time: { created: Date.now() } })
    await context("telemetry-child", "dev")
    const writer: Ctx = { sessionID: "telemetry-child", agent: "dev" }
    await run(tools, "vfs_bind", { scope: ["b.txt"] }, writer)
    await run(tools, "vfs_write", { path: "b.txt", content: "governed" }, writer)
    await expect(run(tools, "vfs_write", { path: "outside", content: "bypass" }, writer)).rejects.toThrow(/scope|ownership/)
    expect(Object.values(readState().Deltas ?? {}).some((delta) => delta.Files["b.txt"])).toBe(true)

    // A pending repair met by a plan declaration is asked of the user, and the
    // declaration continues. When the user cannot be asked, the harness's own
    // error surfaces as is: no invented continuation, no command for the user.
    await inject("candidate")
    beforeApproval = () => { throw new Error("approval service down") }
    const offline = await run(tools, "dispatch_commit", { version: "v-repair", plan: [{ unit: "planned", contract: "c" }] }, root).then(() => "commit ran over a pending repair", (error: Error) => error.message)
    expect(offline).toMatch(/approval service down/)
    expect(offline).not.toMatch(/run:|could not be asked/)
    expect(readState().Recovery).toBeTruthy()
    beforeApproval = async () => {}
    const asked = approvalCount
    await run(tools, "dispatch_commit", { version: "v-repair", plan: [{ unit: "planned", contract: "c" }, { unit: "probe", contract: "c" }, { unit: "stuck", contract: "c" }] }, root)
    expect(approvalCount).toBe(asked + 1)
    expect(readState().Recovery).toBeNull()

    // Losing the caller is not proof of non-start. Retain the reservation
    // until the child is correlated and its absence has been confirmed.
    dispatch({ action: "inputs", session: "gone-root", event: "lost", result_ids: [] })
    dispatch({ action: "prepare", event: "lost", session: "gone-root", agent: "spec", dispatch: "gone-root:lost-call", caller: "gone-root", owner: "dead" })
    await run(tools, "dispatch_inputs", { work_unit_id: "probe", result_ids: [] }, root)
    await fire("execute.before", { ...root, id: "probe", tool: "subagent", input: { description: "probe", agent: "spec" } })
    const lost = execution("gone-root:lost-call")
    expect(lost.cancelling).toBe(true)
    expect(lost.settled).toBeFalsy()
    publish({ type: "session.tool.progress", data: { sessionID: "gone-root", id: "lost-call", metadata: { sessionID: "gone-child" } } })
    for (let i = 0; i < 100 && !execution("gone-root:lost-call").child; i++) await sleep(5)
    expect(execution("gone-root:lost-call").child).toBe("gone-child")
    await fire("execute.after", { ...root, id: "probe", tool: "subagent", status: "error", error: { message: "cancelled" } })

    // One that will never return although its caller lives is ended on the
    // orchestrator's decision without user confirmation; the unit can then be delegated again.
    await run(tools, "dispatch_inputs", { work_unit_id: "stuck", result_ids: [] }, root)
    dispatch({ action: "prepare", event: "stuck", session: "root", agent: "spec", dispatch: "root:stuck-call", caller: "root", owner: "dead" })
    dispatch({ action: "attach_child", dispatch: "root:stuck-call", child: "stuck-child", agent: "spec" })
    sessions.set("stuck-child", { parentID: "root", title: "stuck", running: true })
    await expect(fire("execute.before", { ...root, id: "stuck-retry", tool: "subagent", input: { description: "stuck", agent: "spec" } })).rejects.toThrow(/root:stuck-call/)
    expect(execution("gone-root:lost-call").settled).toBe(true)
    const before = approvalCount
    await run(tools, "dispatch_abandon", { unit: "stuck" }, root)
    expect(approvalCount).toBe(before)
    expect(execution("root:stuck-call").settled).toBe(true)
    await fire("execute.before", { ...root, id: "stuck-retry-2", tool: "subagent", input: { description: "stuck", agent: "spec" } })
    expect(execution("root:stuck-retry-2").ready).toBe(true)

    // While the interface is lent, its holder speaks with the user, so it asks
    // for a pending repair itself and hands the interface back.
    await run(tools, "dispatch_switch", { target_agent: "pm", objective: "shape the brief", requirements: [], client: "the user" }, root)
    await inject("candidate")
    const lentAsked = approvalCount
    await run(tools, "dispatch_handoff", { result: "EarlyHandoff", additional_context: "stopping early", extra_artifacts: [], result_ids: [] }, { sessionID: "lent", agent: "pm", id: "handoff", messageID: "lent-message" })
    // The user accepts the handoff itself, then the pending repair.
    expect(approvalCount).toBe(lentAsked + 2)
    expect(readState().Recovery).toBeNull()
    expect(dispatch({ action: "interlocutor", session: "root" }).holder).toBe("")
  } finally {
    restoreSpawn()
    cleanup()
    finished = true
    wake?.()
    await sleep(100)
  }
}, 90_000)
