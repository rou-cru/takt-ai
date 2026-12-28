import { describe, expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { Schema } from "effect"
import { resolve } from "node:path"
import vfsPlugin from "./takt-vfs"
import { isRecord } from "./takt-lib/shared"
import {historyFixture} from "./history-fixture"
import { ContractsSchema, OpenCodeEventSchema, ToolResultSchema, patchGlobal, prompt, promptChunks, setupPlugin } from "./test-support"
import {
  asString,
  isHandoffEnvelope,
  isInterlocutorReturn,
  parseCoordinationResponse,
  responseObject,
  toolInput,
  Refusal,
  VFS_ANSWERS,
} from "./takt-vfs"

// HELD_REFUSAL is the refusal the scripted core answers an edit over a held path with; the plugin hands it to the model as is.
const HELD_REFUSAL = "src/held.ts is held by work unit unit-a"
const contracts = ContractsSchema.parse(JSON.parse(readFileSync(resolve(import.meta.dir, "../testdata/contracts.json"), "utf8")))

describe("plugin setup", () => {
  test("registers the VFS and dispatch tools and hooks", async () => {
    const tools = new Map<string, { execute?: (...args: never[]) => unknown }>()
    const hooks = new Map<string, unknown[]>()
    const toolHooks = new Map<string, unknown[]>()
    const permissionHooks = new Map<string, unknown[]>()
    const shellHooks = new Map<string, unknown[]>()
    const owner=historyFixture({executions:{"existing-dev":{dispatch:"existing-dev",root:"root",unit:"unit-a",attempt:"1",agent:"dev",caller:"root",child:"dispatch",inputs:[],admitted_at:0}}})
    const requests: Array<{ command: string; request: Record<string, unknown> }> = []
    const eventQueue: Array<ReturnType<typeof OpenCodeEventSchema.parse>> = []
    let wakeEvent: (() => void) | undefined
    let eventsClosed = false
    let disposePlugin: (() => void) | undefined
    async function* subscribedEvents(): AsyncGenerator<ReturnType<typeof OpenCodeEventSchema.parse>> {
      while (!eventsClosed) {
        while (eventQueue.length === 0 && !eventsClosed) {
          await new Promise<void>((resolve) => { wakeEvent = resolve })
        }
        if (eventsClosed) return
        const event = eventQueue.shift()
        if (event) yield event
      }
    }
    const publishEvent = (event: unknown) => {
      eventQueue.push(OpenCodeEventSchema.parse(event))
      wakeEvent?.()
    }
    const restoreSpawn = patchGlobal(Bun, "spawn", (argv: string[]) => {
      let request: Record<string, unknown> = {}
      const command = argv[2]
      if (argv[1] === "dispatch") request = JSON.parse(argv[argv.indexOf("--request") + 1])
      return {
        stdin: { write(value: string) { request = JSON.parse(value) }, end() {} },
        get stdout() {
          requests.push({ command, request })
          if (command === "codegraph") return ""
          if (command === "ingest") return "{}"
          if (argv[1]==="dispatch") {
            const reply=owner.answer("dispatch",String(request.action),request)
            if(reply)return reply.out
          }
          if (command === "claims") return JSON.stringify({ ok: true, claims: [{ key: "claim-1", root_session_id: "root", work_unit_id: "unit-a", agent_id: "dev", target_instance: "dev", active: true, pending: false, scope: ["src/held.ts"] }] })
          if (argv[1] === "dispatch" && request.action === "switch") return JSON.stringify({ ok: true })
          if (argv[1] === "dispatch" && request.action === "plan_status") return JSON.stringify({ plan_version: "plan-2", remaining: 1, ready: ["unit-b"] })
          if (argv[1] === "dispatch") return JSON.stringify({ ok: true })
          if (command === "shell-prepare" || command === "shell-continue") return JSON.stringify({ ok: true, shell: { mode: "readonly", spec_path: "/private/tmp/spec.json", cwd: "/workspace", scratch: "/private/tmp", confirm: "/private/tmp/confirm", capture: false } })
          if (command === "path-guard") {
            if (request.action === "edit") return JSON.stringify({ ok: false, error: HELD_REFUSAL })
            return JSON.stringify({ ok: true })
          }
          if (command === "bind") return JSON.stringify({ ok: true, key: request.agent_id === "verify" ? "verifier-1" : "author-1", attempt_id: "attempt-1", invariants_version: "invariants-1", revision: 0, delta_hash: "delta-0" })
          if (command === "op") return JSON.stringify({ ok: true, content: "staged content", revision: 2, delta_hash: "delta-2", outdated_paths: [] })
          if (command === "consolidate") return JSON.stringify({ ok: true, seq: 1 })
          if (command === "assign") return JSON.stringify({ ok: true, key: "claim-1" })
          return JSON.stringify({ ok: true })
        },
        stderr: "",
        exited: Promise.resolve(0),
      }
    })

    try {
      const cleanup = await setupPlugin(vfsPlugin.setup, {
        location: { directory: "/workspace" },
        session: {
        context: async () => [],
          async get({ sessionID }: { sessionID: string }) {
            return sessionID === "dispatch" ? { id: sessionID, parentID: "root", title: "unit-a" }
              : sessionID === "verifier" ? { id: sessionID, parentID: "root", title: "unit-a-verify" }
                : { id: sessionID }
          },
          async hook(name: string, callback: unknown) { hooks.set(name, [...(hooks.get(name) ?? []), callback]); return { dispose() {} } },
          async wait() { return new Promise(() => {}) }, async create() { return { id: "child" } }, async prompt() {}, async interrupt() {}, async synthetic() {},
        },
        agent: { async get({ agentID }: { agentID: string }) { return { data: { id: agentID, permissions: [] } } } },
        // The user accepts every confirmation this flow raises (switch, abort).
        permission: { async hook(name: string, callback: unknown) { permissionHooks.set(name, [...(permissionHooks.get(name) ?? []), callback]); return { dispose() {} } }, async assert() {} },
        shell: { async hook(name: string, callback: unknown) { shellHooks.set(name, [...(shellHooks.get(name) ?? []), callback]); return { dispose() {} } } },
        tool: {
          async hook(name: string, callback: unknown) { toolHooks.set(name, [...(toolHooks.get(name) ?? []), callback]); return { dispose() {} } },
          async transform(callback: (editor: { list(): Array<{id:string}>; get(): undefined; update(): void; add(definition: { name: string; execute?: (...args: never[]) => unknown }): void }) => void) {
            await callback({ list() { return [...tools.keys()].map(id=>({id})) }, get() { return undefined }, update() {}, add(definition) { tools.set(definition.name, definition) } })
            return { dispose() {} }
          },
        },
        event: { subscribe({ signal }: { signal: AbortSignal }) {
          signal.addEventListener("abort", () => {
            eventsClosed = true
            wakeEvent?.()
          }, { once: true })
          return { [Symbol.asyncIterator]: subscribedEvents }
        } },
      })
      disposePlugin = cleanup

      expect(tools.has("vfs_bind")).toBe(true)
      expect(tools.has("vfs_write")).toBe(true)
      expect(tools.has("dispatch_commit")).toBe(true)
      expect(tools.has("dispatch_status")).toBe(true)
      expect(tools.has("dispatch_switch")).toBe(true)
      expect(hooks.has("context")).toBe(true)

      const execute = async (name: string, input: unknown, context = { sessionID: "dispatch", agent: "dev" }) => {
        const tool = tools.get(name)?.execute
        if (!tool) throw new Error(`missing tool ${name}`)
        return ToolResultSchema.parse(await Reflect.apply(tool, undefined, [input, context]))
      }
      const invokeHook = async (collection: Map<string, unknown[]>, name: string, index: number, event: Record<string, unknown>) => {
        const callback = collection.get(name)?.[index]
        if (typeof callback !== "function") throw new Error(`missing ${name} hook ${index}`)
        await Reflect.apply(callback, undefined, [event])
      }
      await expect(execute("dispatch_commit", { version: "v1", plan: [] })).rejects.toThrow(prompt("refusal.vfs.root_orchestrator_only", { operation: "dispatch_commit" }))
      await expect(execute("dispatch_status", {})).rejects.toThrow(prompt("refusal.vfs.root_orchestrator_only", { operation: "dispatch_status" }))
      const orchestrator = { sessionID: "root", agent: "takt" }
      expect((await execute("claim_list", {}, orchestrator)).content).toContain("claim-1")
      await execute("claim_release", { key: "claim-1" }, orchestrator)
      await execute("dispatch_inputs", { work_unit_id: "unit-b", result_ids: [] }, orchestrator)
      await execute("claim_assign", { work_unit_id: "unit-b", agent: "test", scope: ["src/new.ts"] }, orchestrator)
      await execute("dispatch_commit", { version: "plan-1", plan: [{ unit: "unit-b", contract: "unit tests" }] }, orchestrator)
      const qaRound = { objective: "acceptance/cart", units: ["unit-b"] }
      await execute("dispatch_commit", { version: "plan-2", base_version: "plan-1", qa_round: qaRound, plan: [{ unit: "unit-b", contract: "unit tests" }] }, orchestrator)
      expect(requests.some(({ request }) => request.version === "plan-2" && JSON.stringify(request.qa_round) === JSON.stringify(qaRound))).toBe(true)
      await execute("dispatch_commit", { version: "plan-3", base_version: "plan-2", withdraw: ["unit-b"] }, orchestrator)
      expect(requests.some(({ request }) => request.version === "plan-3" && !("plan" in request) && JSON.stringify(request.withdrawals) === JSON.stringify(["unit-b"]))).toBe(true)
      expect(JSON.parse((await execute("dispatch_status", {}, orchestrator)).content)).toEqual({ plan_version: "plan-2", remaining: 1, ready: ["unit-b"] })
      expect(requests.some(({ request }) => request.action === "plan_status" && request.session === "root")).toBe(true)
      await execute("dispatch_activity_start", { activity_id: "activity-1" }, orchestrator)
      await execute("dispatch_close_recovery", { objective: "restore", evidence: "tests pass", demonstrated: true }, orchestrator)
      await execute("dispatch_switch", { target_agent: "dev", objective: "Implement feature", requirements: [7], client: "review" }, orchestrator)
      // No agent holds an abort (IR-24): the user's /takt-abort command does.
      expect(tools.has("dispatch_abort_switch")).toBe(false)
      await invokeHook(toolHooks, "execute.before", 0, {
        tool: "subagent", sessionID: "dispatch", id: "delegation-1", input: { agent: "dev", description: "unit-a" },
      })
      await invokeHook(toolHooks, "execute.after", 2, {
        tool: "subagent", sessionID: "dispatch", id: "delegation-1", status: "completed", result: {},
      })
      // GC is no part of the session: no tool, hook or idle reaches it.
      await new Promise((resolve) => setTimeout(resolve, 10))
      expect([...tools.keys()].filter(name => name.startsWith("gc_"))).toEqual([])
      expect(requests.some(({ command }) => command === "coordinate")).toBe(false)
      await execute("vfs_bind", { scope: ["src/a.go"] })
      await execute("vfs_write", { path: "src/a.go", content: "hello" })
      expect((await execute("vfs_read", { path: "src/a.go" })).content).toBe("staged content")
      await execute("vfs_delete", { path: "src/a.go" })
      expect(requests.map(({ command }) => command)).toContain("op")
      expect(requests.some(({ request }) => request.action === "create")).toBe(true)
      expect(requests.some(({ request }) => request.action === "read")).toBe(true)
      expect(requests.some(({ request }) => request.action === "delete")).toBe(true)

      const unadmittedShell = { command: "echo outside dispatch" }
      await invokeHook(shellHooks, "create.before", 0, unadmittedShell)
      expect(unadmittedShell.command).toBe("echo outside dispatch")
      const directShell = { command: "echo direct" }
      const directShellCall = { tool: "shell", input: { command: directShell.command }, sessionID: "dispatch", agent: "takt" }
      await invokeHook(toolHooks, "execute.before", 1, directShellCall)
      directShell.command = String(directShellCall.input.command)
      await invokeHook(shellHooks, "create.before", 0, directShell)
      expect(directShell.command).toBe("echo direct")
      const resultAgentShell: { command: string; shell?: string } = { command: "echo result-agent" }
      const resultAgentShellCall = { tool: "shell", input: { command: resultAgentShell.command }, sessionID: "dispatch", id: "ra-1", agent: "pm" }
      await invokeHook(toolHooks, "execute.before", 1, resultAgentShellCall)
      resultAgentShell.command = String(resultAgentShellCall.input.command)
      await invokeHook(shellHooks, "create.before", 0, resultAgentShell)
      expect(resultAgentShell.command).toBe("echo result-agent")
      expect(typeof resultAgentShell.shell).toBe("string")
      await invokeHook(toolHooks, "execute.after", 2, { tool: "shell", sessionID: "dispatch", id: "ra-1" })
      const rejectedPermission: { action: string; effect: string; sessionID: string; agent: string; message?: string } = {
        action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev",
      }
      await invokeHook(permissionHooks, "evaluate", 0, rejectedPermission)
      expect(rejectedPermission.effect).toBe("deny")
      expect(rejectedPermission.message).toContain(prompt("refusal.vfs.shell_not_admitted_permission"))
      const admittedShell: { command: string; shell?: string } = { command: "echo governed" }
      const admittedCall = { tool: "shell", input: { command: admittedShell.command }, sessionID: "dispatch", id: "g1", agent: "dev" }
      await invokeHook(toolHooks, "execute.before", 1, admittedCall)
      admittedShell.command = String(admittedCall.input.command)
      expect(requests.map(({ command }) => command)).toContain("shell-prepare")
      await invokeHook(shellHooks, "create.before", 0, admittedShell)
      if (admittedShell.shell) {
        const shellPermission = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", message: "", source: { type: "tool", messageID: "m1", id: "g1" } }
        await invokeHook(permissionHooks, "evaluate", 0, shellPermission)
        expect(shellPermission.effect).toBe("allow")
      } else {
        expect(admittedShell.command).toContain(promptChunks("refusal.vfs.shell_plan_unavailable")[0])
      }
      await invokeHook(toolHooks, "execute.after", 2, { tool: "shell", sessionID: "dispatch", id: "shell-1" })
      await invokeHook(toolHooks, "execute.before", 1, { sessionID: "dispatch", id: "tool-1" })
      await invokeHook(toolHooks, "execute.after", 0, { sessionID: "dispatch", id: "tool-1", tool: "read", agent: "dev", status: "completed" })
      await invokeHook(toolHooks, "execute.before", 0, { sessionID: "dispatch", id: "other-1", tool: "read", agent: "dev", input: {} })

      const permission: { action: string; effect: string; resources: string[]; sessionID: string; agent: string; message?: string } = {
        action: "edit", effect: "allow", resources: ["/workspace/src/held.ts"], sessionID: "dispatch", agent: "dev",
      }
      await invokeHook(permissionHooks, "evaluate", 1, permission)
      expect(requests.map(({ command }) => command)).toContain("claims")
      expect(permission.effect).toBe("deny")
      expect(permission.message).toContain(HELD_REFUSAL)
      await invokeHook(permissionHooks, "evaluate", 1, { ...permission, effect: "deny" })
      const readPermission: { action: string; effect: string; resources: string[]; sessionID: string; agent: string; message?: string } = {
        ...permission, action: "read", effect: "allow", message: undefined,
      }
      await invokeHook(permissionHooks, "evaluate", 1, readPermission)
      expect(readPermission.effect).toBe("allow")
      expect(requests.some(({ command, request }) => command === "path-guard" && request.action === "read")).toBe(true)

      const contextEvent: { agent: string; system: Array<{ type: string; text: string }> } = { agent: "not-the-orchestrator", system: [] }
      await invokeHook(hooks, "context", 0, contextEvent)
      expect(contextEvent.system).toEqual([])

      const usageEvent = {
        id: "evt-usage-1",
        created: 1,
        type: "session.usage.updated",
        data: {
          sessionID: "dispatch",
          cost: 0.25,
          tokens: { input: 12, output: 8, reasoning: 2, cache: { read: 3, write: 1 } },
        },
      }
      publishEvent(usageEvent)
      publishEvent(usageEvent)
      await new Promise((resolve) => setTimeout(resolve, 10))

      const usageRequests = requests.filter(({ command, request }) => command === "ingest" && request.event_class === "model_usage")
      expect(usageRequests).toHaveLength(1)
      expect(usageRequests[0].request).toMatchObject({
        event_class: "model_usage",
        session_id: "dispatch",
        // Attribution comes from the exact history child link.
        agent: "dev",
        work_unit_id: "unit-a",
        attributes: {
          usage_event_id: "evt-usage-1",
          input_tokens: 12,
          output_tokens: 8,
          reasoning_tokens: 2,
          cache_read_tokens: 3,
          cache_write_tokens: 1,
          cost_usd: 0.25,
        },
      })
      expect(usageRequests[0].request).not.toHaveProperty("attributes.message_id")

      await execute("vfs_discard", { author_key: "author-1" }, orchestrator)
      await execute("vfs_bind", { scope: ["src/a.go"] })
      await execute("vfs_consolidate", { author_key: "author-1", checkpoint: "unit-a-verified" }, orchestrator)
    } finally {
      // The plugin observes its closure after disposal returns (PR-OBS-BUS-6):
      // its read of what is in flight reaches the scripted core before the stub goes.
      if (disposePlugin) {
        const disposedAt = requests.length
        disposePlugin()
        while (!requests.slice(disposedAt).some(r => r.request.action === "executions")) await Bun.sleep(1)
      }
      restoreSpawn()
    }
  })
})

describe("lost host stream", () => {
  // The core answers flights as history serializes them (history.flightWire), so an
  // orphaned activity already recorded unmonitored is not recorded again.
  test("an activity whose flight is unmonitored is read as unmonitored", async () => {
    const orphaned = (id: string, flight: string) => ({ activity_id: id, session_id: "root", state: "in_flight", flight, owner: "crashed" })
    const owner = historyFixture({ activities: { "lost-1": orphaned("lost-1", "unmonitored"), "open-1": orphaned("open-1", "observed_running") } })
    const marked: string[] = []
    // Every dispatch call is observed after it returns; the stub stays until each observation is ingested.
    // Counting starts at this plugin's first spawn, so an observation an earlier test deferred is not counted.
    let counting = false
    let dispatched = 0
    let ingested = 0
    const restoreSpawn = patchGlobal(Bun, "spawn", (argv: string[]) => {
      if (argv[1] === "codegraph") counting = true
      if (counting && argv[1] === "dispatch") dispatched++
      if (counting && argv[1] === "obs") ingested++
      const request: Record<string, unknown> = argv[1] === "dispatch" ? JSON.parse(argv[argv.indexOf("--request") + 1]) : {}
      if (request.action === "activity_unmonitored") marked.push(String(request.activity_id))
      const out = argv[1] === "dispatch" ? owner.answer("dispatch", String(request.action), request)?.out ?? JSON.stringify({ ok: true }) : "{}"
      return { stdin: { write() {}, end() {} }, stdout: argv[1] === "codegraph" ? "" : out, stderr: "", exited: Promise.resolve(0) }
    })
    const registered = { dispose() {} }
    let dispose: (() => void) | undefined
    try {
      dispose = await setupPlugin(vfsPlugin.setup, {
        location: { directory: "/workspace" },
        session: { async hook() { return registered }, async get({ sessionID }: { sessionID: string }) { return { id: sessionID } } },
        agent: { async get({ agentID }: { agentID: string }) { return { data: { id: agentID, permissions: [] } } } },
        permission: { async hook() { return registered }, async assert() {} },
        shell: { async hook() { return registered } },
        tool: {
          async hook() { return registered },
          async transform(callback: (editor: { list(): never[]; get(): undefined; update(): void; add(): void }) => void) {
            await callback({ list() { return [] }, get() { return undefined }, update() {}, add() {} })
            return registered
          },
        },
        // The host stream ends at once: its loss is reported for what is in flight.
        event: { subscribe() { return { async *[Symbol.asyncIterator]() {} } } },
      })
      while (!marked.includes("open-1")) await Bun.sleep(1)
      expect(marked).toEqual(["open-1"])
    } finally {
      dispose?.()
      while (ingested < dispatched) await Bun.sleep(1)
      restoreSpawn()
    }
  })

  test("an invalid native subagent schema fails the plugin's registration", async () => {
    const registered = { dispose() {} }
    const restoreSpawn = patchGlobal(Bun, "spawn", () => ({ stdin: { write() {}, end() {} }, stdout: "{}", stderr: "", exited: Promise.resolve(0) }))
    try {
      await expect(setupPlugin(vfsPlugin.setup, {
        location: { directory: "/workspace" },
        session: { async hook() { return registered }, async get({ sessionID }: { sessionID: string }) { return { id: sessionID } } },
        agent: { async get({ agentID }: { agentID: string }) { return { data: { id: agentID, permissions: [] } } } },
        permission: { async hook() { return registered }, async assert() {} },
        shell: { async hook() { return registered } },
        tool: {
          async hook() { return registered },
          // The host's callback is synchronous: it is called without awaiting its result.
          async transform(callback: (editor: { list(): never[]; get(): { input: () => void }; update(): void; add(): void }) => void) {
            callback({ list() { return [] }, get() { return { input() {} } }, update() {}, add() {} })
            return registered
          },
        },
        event: { subscribe() { return { async *[Symbol.asyncIterator]() {} } } },
      })).rejects.toThrow("subagent input is not a schema")
    } finally {
      restoreSpawn()
    }
  })
})

describe("type guards", () => {
  test("isRecord / toolInput", () => {
    expect(isRecord({})).toBe(true)
    expect(isRecord({ a: 1 })).toBe(true)
    expect(isRecord([])).toBe(false)
    expect(isRecord(null)).toBe(false)
    expect(isRecord("x")).toBe(false)
    expect(toolInput({ a: 1 })).toEqual({ a: 1 })
    expect(() => toolInput("x")).toThrow("tool input must be an object")
  })

  test("isRecord", () => {
    expect(isRecord({})).toBe(true)
    expect(isRecord([])).toBe(false)
    expect(isRecord(null)).toBe(false)
  })

  test("asString", () => {
    expect(asString("x", "fallback")).toBe("x")
    expect(asString(1, "fallback")).toBe("fallback")
    expect(asString(undefined, "fallback")).toBe("fallback")
  })
})

describe("responseObject", () => {
  test("passes an object through and rejects non-objects", () => {
    expect(responseObject({ a: 1 }, "vfs bind")).toEqual({ a: 1 })
    expect(() => responseObject("x", "vfs bind")).toThrow("takt-ai vfs bind returned a non-object response")
    expect(() => responseObject(null, "vfs bind")).toThrow("takt-ai vfs bind returned a non-object response")
    expect(() => responseObject([1], "vfs bind")).toThrow("takt-ai vfs bind returned a non-object response")
  })
})

describe("VFS answers", () => {
  const decode = <S extends Schema.Decoder<unknown>>(schema: S, value: unknown): S["Type"] => Schema.decodeUnknownSync(schema)(value)
  const claim = { key: "k", root_session_id: "r", work_unit_id: "u", agent_id: "a", target_instance: "t", active: false, pending: true, scope: ["x"] }
  const operation = { ok: true, content: "", revision: 0, delta_hash: "h", outdated_paths: [] }
  test("match the wire contract the binary answers", () => {
    expect<unknown>(decode(VFS_ANSWERS.bind, contracts.vfs_bind)).toEqual(contracts.vfs_bind)
    expect(decode(VFS_ANSWERS.claims, contracts.vfs_claims)).toEqual({ ok: true, claims: [] })
    expect<unknown>(decode(VFS_ANSWERS.op, contracts.vfs_op)).toEqual(contracts.vfs_op)
  })
  test("keep the optional fields a family answers on some calls", () => {
    const optional = { ...claim, staged: true, author_key: "auth", reads: ["y"] }
    expect(decode(VFS_ANSWERS.claims, { ok: true, claims: [optional] }).claims).toEqual([optional])
    expect(decode(VFS_ANSWERS.bind, { ...contracts.vfs_bind, revision: 0, delta_hash: "h" })).toMatchObject({ revision: 0, delta_hash: "h" })
    expect(decode(VFS_ANSWERS["shell-complete"], { ok: true, revision: 2, reverted: ["a"] })).toEqual({ ok: true, revision: 2, reverted: ["a"] })
    const shell = { mode: "staged", spec_path: "/tmp/s.json", cwd: "/work", scratch: "/tmp/x", confirm: "/tmp/c", capture: true, outbox: true }
    expect(decode(VFS_ANSWERS["shell-prepare"], { ok: true, shell }).shell).toEqual(shell)
  })
  test("reject the whole answer when a guaranteed field is missing or mistyped", () => {
    expect(() => decode(VFS_ANSWERS.claims, { ok: true })).toThrow()
    expect(() => decode(VFS_ANSWERS.claims, { ok: true, claims: ["garbage"] })).toThrow()
    expect(() => decode(VFS_ANSWERS.claims, { ok: true, claims: [{ ...claim, scope: ["x", 1] }] })).toThrow()
    expect(() => decode(VFS_ANSWERS.claims, { ok: true, claims: [{ ...claim, reads: "x" }] })).toThrow()
    expect(() => decode(VFS_ANSWERS["adopt-gates"], { ok: true, gates: [{ key: "k" }] })).toThrow()
    expect(() => decode(VFS_ANSWERS.op, { ...operation, outdated_paths: undefined })).toThrow()
    expect(() => decode(VFS_ANSWERS.op, { ...operation, revision: "1" })).toThrow()
    expect(() => decode(VFS_ANSWERS["native-inspections"], { ok: true })).toThrow()
    expect(() => decode(VFS_ANSWERS["shell-prepare"], { ok: true, shell: { spec_path: "", capture: true } })).toThrow()
    expect(() => decode(VFS_ANSWERS["shell-prepare"], { ok: true, shell: { spec_path: "/s", capture: "yes" } })).toThrow()
    expect(() => decode(VFS_ANSWERS.verify, { ok: false })).toThrow()
  })
  test("a refusal keeps its code and the repair it names", () => {
    expect(decode(Refusal, { ok: false, error: "refused", error_code: "base_changed" })).toEqual({ ok: false, error: "refused", error_code: "base_changed" })
    expect(() => decode(Refusal, { ok: false })).toThrow()
    expect(() => decode(Refusal, { ok: false, error: "refused", repair: { kind: "manifest" } })).toThrow()
  })
})

describe("isInterlocutorReturn", () => {
  test("matches the real handoff and abort wire contracts", () => {
    expect(isInterlocutorReturn(contracts.handoff)).toBe(true)
    expect(isInterlocutorReturn(contracts.abort)).toBe(true)
  })
  test("rejects an envelope that is not exactly the four IR-22 fields", () => {
    const envelope = { result: "Standard", additional_context: "x", extra_artifacts: [], memory: [] }
    expect(isHandoffEnvelope(envelope)).toBe(true)
    expect(isHandoffEnvelope({ ...envelope, extra_artifacts: [1] })).toBe(false)
    expect(isHandoffEnvelope({ ...envelope, memory: ["not a number"] })).toBe(false)
    expect(isHandoffEnvelope({ ...envelope, artifact_verified: true })).toBe(false)
    expect(isInterlocutorReturn(envelope)).toBe(false)
  })
})

describe("interlocutor return notice", () => {
  test("is the core's words, required beside the envelope", () => {
    expect(contracts.handoff.notice).toBe(prompt("interlocutor.return_notice", { from: "pm", envelope: JSON.stringify(contracts.handoff.envelope, null, 2) }))
    expect(isInterlocutorReturn({ ...contracts.handoff, notice: undefined })).toBe(false)
  })
})

describe("parseCoordinationResponse", () => {
  test("passes a null response through", () => {
    expect(parseCoordinationResponse(null, ["dispatch"], "execution")).toBeNull()
  })
  test("recognizes an interlocutor return regardless of verb", () => {
    expect(parseCoordinationResponse(contracts.handoff, ["dispatch"], "handoff")).toEqual(contracts.handoff)
  })
  test("treats an empty or ok dispatch switch/validate_results response as an acknowledgement", () => {
    expect(parseCoordinationResponse({}, ["dispatch"], "switch")).toBeNull()
    expect(parseCoordinationResponse({ ok: true }, ["dispatch"], "validate_results")).toBeNull()
  })
  test("accepts the acknowledgement for a dispatch action with nothing to report", () => {
    expect(parseCoordinationResponse(contracts.dispatch_ack, ["dispatch"], "commit")).toEqual(contracts.dispatch_ack)
  })
  test("passes enriched dispatch_commit and plan_status payloads through", () => {
    const commitPayload = { ok: true, plan_version: "v1", remaining: 1, ready: ["u1"] }
    expect(parseCoordinationResponse(commitPayload, ["dispatch"], "commit")).toEqual(commitPayload)
    const statusPayload = { plan_version: "v1", remaining: 1, ready: ["u1"], blocked: [], in_flight: [] }
    expect(parseCoordinationResponse(statusPayload, ["dispatch"], "plan_status")).toEqual(statusPayload)
  })
  test("rejects a response matching no known shape", () => {
    expect(() => parseCoordinationResponse({ garbage: true }, ["dispatch"], "handoff")).toThrow("dispatch handoff returned an unexpected response shape")
  })
  test("rejects a non-object response before shape matching", () => {
    expect(() => parseCoordinationResponse("not an object", ["vfs", "bind"], undefined)).toThrow("takt-ai vfs bind returned a non-object response")
  })
})
