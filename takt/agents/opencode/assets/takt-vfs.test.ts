import { describe, expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { z } from "zod"
import { resolve } from "node:path"
import vfsPlugin from "./takt-vfs"
import {historyFixture} from "../testdata/history-fixture.mjs"
import { ContractsSchema, OpenCodeEventSchema, ToolResultSchema, patchGlobal, setupPlugin } from "./test-support"
import {
  asString,
  isBoolean,
  isHandoffEnvelope,
  isInterlocutorReturn,
  isOptional,
  isResponseObject,
  isString,
  isStringArray,
  isToolInput,
  orchestratorOnly,
  parseClaim,
  parseCoordinationResponse,
  parseVFSShell,
  responseObject,
  toolInput,
  vfsResponse,
} from "./takt-vfs"

const contracts = ContractsSchema.parse(JSON.parse(readFileSync(resolve(import.meta.dir, "../testdata/contracts.json"), "utf8")))

describe("plugin setup", () => {
  test("registers the VFS and dispatch tools and hooks", async () => {
    const tools = new Map<string, { execute?: (...args: never[]) => unknown }>()
    const hooks = new Map<string, unknown[]>()
    const toolHooks = new Map<string, unknown[]>()
    const permissionHooks = new Map<string, unknown[]>()
    const shellHooks = new Map<string, unknown[]>()
    const storage = new Map<string, unknown>()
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
          if (command === "claims") return JSON.stringify({ ok: true, claims: [{ key: "claim-1", root_session_id: "root", work_unit_id: "unit-a", agent_id: "dev", target_instance: "dev", active: true, scope: ["src/held.ts"] }] })
          if (argv[1] === "dispatch" && request.action === "switch") return JSON.stringify({ ok: true })
          if (argv[1] === "dispatch") return JSON.stringify({ ok: true })
          if (command === "shell-prepare" || command === "shell-continue") return JSON.stringify({ ok: true, shell: { decision: "ask", reason: "review each run", mode: "readonly", spec_path: "/private/tmp/spec.json", cwd: "/workspace", scratch: "/private/tmp", confirm: "/private/tmp/confirm", capture: false } })
          if (command === "scan-secrets") return JSON.stringify({ ok: true, paths: [] })
          if (command === "path-guard") {
            if (request.action === "edit") return JSON.stringify({ ok: false, error: "src/held.ts is held by work unit unit-a" })
            return JSON.stringify({ ok: true })
          }
          if (command === "bind") return JSON.stringify({ ok: true, key: request.agent_id === "verify" ? "verifier-1" : "author-1", attempt_id: "attempt-1", invariants_version: "invariants-1", revision: 0, delta_hash: "delta-0" })
          return JSON.stringify({ ok: true, key: "claim-1", revision: 2, delta_hash: "delta-2", content: "staged content" })
        },
        stderr: "",
        exited: Promise.resolve(0),
      }
    })

    try {
      const cleanup = await setupPlugin(vfsPlugin.setup, {
        location: { directory: "/workspace" },
        storage: { async get(key: string) { return storage.get(key) }, async set(key: string, value: unknown) { storage.set(key, value) }, async remove(key: string) { storage.delete(key) } },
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
      await expect(execute("dispatch_commit", { version: "v1", plan: [] })).rejects.toThrow("dispatch_commit belongs to the root orchestrator")
      await expect(execute("vfs_discard", { author_key: "claim-1" })).rejects.toThrow("vfs_discard belongs to the orchestrator")
      await expect(execute("vfs_consolidate", { author_key: "claim-1", checkpoint: "checkpoint" })).rejects.toThrow("vfs_consolidate belongs to the orchestrator")
      const orchestrator = { sessionID: "root", agent: "__TAKT_ORCHESTRATOR_ID__" }
      expect((await execute("claim_list", {}, orchestrator)).content).toContain("claim-1")
      await execute("claim_release", { claim_key: "claim-1" }, orchestrator)
      await execute("dispatch_inputs", { work_unit_id: "unit-b", result_ids: [] }, orchestrator)
      await execute("claim_assign", { work_unit_id: "unit-b", agent: "test", scope: ["src/new.ts"] }, orchestrator)
      await execute("dispatch_commit", { version: "plan-1", plan: [{ unit: "unit-b", contract: "unit tests" }] }, orchestrator)
      const qaRound = { objective: "acceptance/cart", units: ["unit-b"] }
      await execute("dispatch_commit", { version: "plan-2", base_version: "plan-1", qa_round: qaRound, plan: [{ unit: "unit-b", contract: "unit tests" }] }, orchestrator)
      expect(requests.some(({ request }) => request.version === "plan-2" && JSON.stringify(request.qa_round) === JSON.stringify(qaRound))).toBe(true)
      await execute("dispatch_activity_start", { activity_id: "activity-1", node_kind: "orchestrator" }, orchestrator)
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
      expect(unadmittedShell.command).toContain("shell command was not admitted")
      const directShell = { command: "echo direct" }
      const directShellCall = { tool: "shell", input: { command: directShell.command }, sessionID: "dispatch", agent: "__TAKT_ORCHESTRATOR_ID__" }
      await invokeHook(toolHooks, "execute.before", 1, directShellCall)
      directShell.command = String(directShellCall.input.command)
      await invokeHook(shellHooks, "create.before", 0, directShell)
      expect(directShell.command).toBe("echo direct")
      // RESULT_AGENTS is untemplated here, so this placeholder self-matches via .includes().
      const resultAgentShell: { command: string; shell?: string } = { command: "echo result-agent" }
      const resultAgentShellCall = { tool: "shell", input: { command: resultAgentShell.command }, sessionID: "dispatch", id: "ra-1", agent: "__TAKT_RESULT_AGENTS__" }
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
      expect(rejectedPermission.message).toContain("it was not admitted")
      const admittedShell: { command: string; shell?: string } = { command: "echo governed" }
      const admittedCall = { tool: "shell", input: { command: admittedShell.command }, sessionID: "dispatch", id: "g1", agent: "dev" }
      await invokeHook(toolHooks, "execute.before", 1, admittedCall)
      admittedShell.command = String(admittedCall.input.command)
      expect(requests.map(({ command }) => command)).toContain("shell-prepare")
      await invokeHook(shellHooks, "create.before", 0, admittedShell)
      if (admittedShell.shell) {
        const shellPermission = { action: "shell", effect: "allow", sessionID: "dispatch", agent: "dev", message: "", source: { type: "tool", messageID: "m1", id: "g1" } }
        await invokeHook(permissionHooks, "evaluate", 0, shellPermission)
        expect(shellPermission.effect).toBe("ask")
        expect(shellPermission.message).toBe("review each run")
      } else {
        expect(admittedShell.command).toContain("shell plan unavailable")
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
      expect(permission.message).toContain("src/held.ts is held by work unit unit-a")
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
      disposePlugin?.()
      restoreSpawn()
    }
  })
})

describe("type guards", () => {
  test("isToolInput / toolInput", () => {
    expect(isToolInput({})).toBe(true)
    expect(isToolInput({ a: 1 })).toBe(true)
    expect(isToolInput([])).toBe(false)
    expect(isToolInput(null)).toBe(false)
    expect(isToolInput("x")).toBe(false)
    expect(toolInput({ a: 1 })).toEqual({ a: 1 })
    expect(() => toolInput("x")).toThrow("tool input must be an object")
  })

  test("isResponseObject / isStringArray / isOptional / isString / isBoolean", () => {
    expect(isResponseObject({})).toBe(true)
    expect(isResponseObject([])).toBe(false)
    expect(isResponseObject(null)).toBe(false)
    expect(isStringArray(["a", "b"])).toBe(true)
    expect(isStringArray(["a", 1])).toBe(false)
    expect(isStringArray("a")).toBe(false)
    expect(isOptional(undefined, isString)).toBe(true)
    expect(isOptional("x", isString)).toBe(true)
    expect(isOptional(1, isString)).toBe(false)
    expect(isString("x")).toBe(true)
    expect(isString(1)).toBe(false)
    expect(isBoolean(true)).toBe(true)
    expect(isBoolean("true")).toBe(false)
  })

  test("orchestratorOnly", () => {
    const ORCHESTRATOR_ID = "__TAKT_ORCHESTRATOR_ID__"
    expect(() => orchestratorOnly({ agent: ORCHESTRATOR_ID }, "claim")).not.toThrow()
    expect(() => orchestratorOnly({ agent: "someone-else" }, "claim")).toThrow("claim belongs to the orchestrator")
    expect(() => orchestratorOnly({}, "claim")).toThrow("claim belongs to the orchestrator")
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

describe("parseVFSShell", () => {
  test("accepts a well-formed shell decision with every optional field", () => {
    const raw = z.object({ decision: z.enum(["allow", "ask", "deny"]), reason: z.string(), mode: z.string(), spec_path: z.string(), cwd: z.string(), scratch: z.string(), confirm: z.string(), capture: z.boolean(), outbox: z.boolean() }).parse({ decision: "ask", reason: "confirm", mode: "staged", spec_path: "/tmp/s.json", cwd: "/work", scratch: "/tmp/x", confirm: "run it?", capture: true, outbox: true })
    expect(parseVFSShell(raw)).toEqual(raw)
  })
  test("accepts the minimal required shape", () => {
    expect(parseVFSShell({ decision: "deny", reason: "no" })).toEqual({ decision: "deny", reason: "no" })
  })
  test("rejects an invalid decision, a missing reason, or a wrongly typed optional field", () => {
    expect(parseVFSShell({ decision: "maybe", reason: "x" })).toBeUndefined()
    expect(parseVFSShell({ decision: "allow" })).toBeUndefined()
    expect(parseVFSShell({ decision: "allow", reason: "x", capture: "yes" })).toBeUndefined()
    expect(parseVFSShell({ decision: "allow", reason: "x", outbox: "yes" })).toBeUndefined()
    expect(parseVFSShell({ decision: "allow", reason: "x", scratch: 7 })).toBeUndefined()
    expect(parseVFSShell({ decision: "allow", reason: "x", confirm: ["c"] })).toBeUndefined()
    expect(parseVFSShell("not an object")).toBeUndefined()
  })
})

describe("parseClaim", () => {
  test("keeps a well-formed claim with its optional fields", () => {
    const raw = { key: "k", root_session_id: "r", work_unit_id: "u", agent_id: "a", target_instance: "t", pending: true, active: true, scope: ["x", 1], author_key: "auth" }
    expect(parseClaim(raw)).toEqual([{ key: "k", root_session_id: "r", work_unit_id: "u", agent_id: "a", target_instance: "t", pending: true, active: true, scope: ["x"], author_key: "auth" }])
  })
  test("drops anything missing a required field or not an object", () => {
    expect(parseClaim({ key: "k" })).toEqual([])
    expect(parseClaim("not an object")).toEqual([])
    expect(parseClaim(null)).toEqual([])
  })
})

describe("vfsResponse", () => {
  test("matches the real vfs_bind wire contract", () => {
    const { ok, ...rest } = contracts.vfs_bind
    expect(vfsResponse(rest, ok)).toEqual({ ok: true, key: "bind-opaque", attempt_id: "1", invariants_version: "inv1:abc" })
  })
  test("carries a shell decision and claims when present", () => {
    const parsed = { revision: 3, delta_hash: "h", shell: { decision: "allow", reason: "ok" }, claims: [{ key: "k", root_session_id: "r", work_unit_id: "u", agent_id: "a", target_instance: "t" }, "garbage"] }
    expect(vfsResponse(parsed, true)).toEqual({
      ok: true, revision: 3, delta_hash: "h",
      shell: { decision: "allow", reason: "ok" },
      claims: [{ key: "k", root_session_id: "r", work_unit_id: "u", agent_id: "a", target_instance: "t" }],
    })
  })
  test("omits every field the response does not set", () => {
    expect(vfsResponse({}, false)).toEqual({ ok: false })
  })
  test("preserves structured error_code when present", () => {
    expect(vfsResponse({ error: "refused", error_code: "base_changed" }, false)).toEqual({ ok: false, error: "refused", error_code: "base_changed" })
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
    expect(contracts.handoff.notice).toContain("The interface is back from pm.")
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
  test("rejects a response matching no known shape", () => {
    expect(() => parseCoordinationResponse({ garbage: true }, ["dispatch"], "handoff")).toThrow("dispatch handoff returned an unexpected response shape")
  })
  test("rejects a non-object response before shape matching", () => {
    expect(() => parseCoordinationResponse("not an object", ["vfs", "bind"], undefined)).toThrow("takt-ai vfs bind returned a non-object response")
  })
})
