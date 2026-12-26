import { expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { z } from "zod"
import vfsPlugin from "../takt-vfs"
import { must, prompt, promptChunks, setupPlugin } from "../test-support"
import { type Ctx, type Tools, call, coordination, cli, memoryCall, run, scratch, toolEditor, withoutCodegraph } from "./support"

const SessionSchema = z.object({ child: z.string().optional(), settled: z.boolean().optional(), attempt: z.string().optional() }).loose()
const PERMISSIONS = ["vfs_bind", "vfs_read", "vfs_write", "vfs_delete", "vfs_verify"].map((action) => ({ action, resource: "*", effect: "allow" }))
const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))

// Only native OpenCode and the CodeGraph index transport are doubles. Every admission, assignment, gate
// adoption, read, verdict and consolidation runs the rendered plugin against a fresh CLI process and
// durable core/history.
test("the rendered plugin keeps four authors across roots, adopts every gate, and settles on the live authorities", async () => {
  const { workspace } = scratch()
  const restoreSpawn = withoutCodegraph({ stderr: "", exitCode: 0 })
  const disposers: Array<() => void> = []

  const history = (request: Record<string, unknown>) => coordination(workspace, request)
  const execution = (dispatch: string) => SessionSchema.parse(history({ action: "execution", dispatch }))
  // recordResult records a crew entry as the crew integration does and returns its ID.
  async function recordResult(title: string) {
    const workspaceKey = JSON.parse(cli(["memory", "start"], workspace)).workspace
    await memoryCall("/admin", "bind", { host_session: "judge", agent: "verify", claimed_root: "root-b", workspace: workspaceKey })
    const res = await memoryCall("/crew", "record", { nature: "observation", scope: "workspace", title, content: "All four staged authors checked", evidence: "Read all staged files" }, { "ai.opencode/sessionID": "judge" })
    return Number(res.content[0].text.replace("Recorded #", ""))
  }

  const sessions = new Map<string, Record<string, unknown>>()
  const hostMessages = new Map<string, Array<Record<string, unknown>>>()
  const idleSessions = new Set<string>()
  const idleWaiters = new Map<string, Array<() => void>>()
  const markIdle = (child: string) => {
    idleSessions.add(child)
    for (const resolve of idleWaiters.get(child) ?? []) resolve()
    idleWaiters.delete(child)
  }
  const waitForIdle = async ({ sessionID }: { sessionID: string }) => {
    if (idleSessions.has(sessionID)) return
    await new Promise<void>((resolve) => idleWaiters.set(sessionID, [...(idleWaiters.get(sessionID) ?? []), resolve]))
  }

  async function start() {
    const tools: Tools = new Map()
    const hooks = new Map<string, unknown[]>()
    const contexts: unknown[] = []
    const events: Array<Record<string, unknown>> = []
    let wake: (() => void) | undefined
    async function* stream() {
      for (;;) {
        if (!events.length) await new Promise<void>((resolve) => { wake = resolve })
        while (events.length) yield events.shift()
      }
    }
    const dispose = async () => ({ dispose() {} })
    disposers.push(await setupPlugin(vfsPlugin.setup, {
      location: { directory: workspace },
      session: {
        get: async ({ sessionID }: { sessionID: string }) => sessions.get(sessionID) ?? { id: sessionID },
        context: async ({ sessionID }: { sessionID: string }) => hostMessages.get(sessionID) ?? [],
        hook: async (name: string, callback: unknown) => { if (name === "context") contexts.push(callback); return { dispose() {} } },
        wait: waitForIdle, interrupt: async () => {}, prompt: async () => {}, synthetic: async () => {},
      },
      agent: { get: async () => ({ data: { permissions: PERMISSIONS } }) },
      tool: {
        hook: async (name: string, callback: unknown) => { hooks.set(name, [...(hooks.get(name) ?? []), callback]); return { dispose() {} } },
        transform: async (callback: (editor: ReturnType<typeof toolEditor>) => void) => { callback(toolEditor(tools)); return { dispose() {} } },
      },
      permission: { hook: dispose, assert: () => Promise.reject(new Error("no user to ask")) },
      shell: { hook: dispose },
      event: { subscribe: () => ({ [Symbol.asyncIterator]: stream }) },
    }))
    return {
      tools,
      idle(child: string) { markIdle(child); events.push({ id: `idle-${child}`, type: "session.idle", data: { sessionID: child } }); wake?.() },
      async fire(name: string, event: Record<string, unknown>) { for (const callback of hooks.get(name) ?? []) await call(callback, event) },
      async context(sessionID: string, agent: string) {
        const system: Array<{ text: string }> = []
        const event = { sessionID, agent, system }
        for (const callback of contexts) await call(callback, event)
        return event
      },
    }
  }
  type Host = Awaited<ReturnType<typeof start>>

  try {
    const launchHosts = new Map<string, Host>()
    const a = await start()
    const rootA: Ctx = { sessionID: "root-a", agent: "takt" }
    const rootB: Ctx = { sessionID: "root-b", agent: "takt" }
    const units = Array.from({ length: 4 }, (_, i) => `author-${i}`)
    await run(a.tools, "dispatch_commit", { version: "a", plan: units.map((unit) => ({ unit, contract: `stage ${unit}` })) }, rootA)

    async function launch(p: Host, root: Ctx, unit: string, agent: string, id: string, extra: Record<string, unknown> = {}) {
      const event = { tool: "subagent", sessionID: root.sessionID, agent: "takt", id, input: { description: unit, agent, ...extra } }
      if (typeof extra.sessionID === "string") idleSessions.delete(extra.sessionID)
      await p.fire("execute.before", event)
      launchHosts.set(`${event.sessionID}:${event.id}`, p)
      return event
    }
    async function done(p: Host, event: Awaited<ReturnType<typeof launch>>) {
      const dispatch = `${event.sessionID}:${event.id}`
      const recorded = execution(dispatch)
      const content = hostMessages.get(event.sessionID)?.[0]?.content
      const kept = z.array(z.object({ id: z.string() }).loose()).catch([]).parse(content).filter((part) => part.id !== event.id)
      hostMessages.set(event.sessionID, [{ type: "assistant", content: [...kept, { type: "tool", name: "subagent", id: event.id, state: { status: "completed" } }] }])
      const callback = { ...event, status: "completed", result: { content: "running", metadata: { sessionID: recorded.child, status: "running" } } }
      await p.fire("execute.after", callback)
      // Earlier fixture hosts remain alive: their native callback and child idle
      // still reach the host that launched the call, even if another also sees it.
      const host = launchHosts.get(dispatch) ?? p
      if (host !== p) await host.fire("execute.after", callback)
      if (recorded.settled) return
      expect(execution(dispatch).settled, "launch return ended active child").toBeFalsy()
      host.idle(must(recorded.child, "child"))
      for (let i = 0; i < 100 && !execution(dispatch).settled; i++) await sleep(5)
      expect(execution(dispatch).settled, "idle did not terminate exact attempt").toBeTruthy()
    }

    const authors: string[] = []
    for (const [i, unit] of units.entries()) {
      await run(a.tools, "dispatch_inputs", { work_unit_id: unit, result_ids: [] }, rootA)
      const claim = JSON.parse((await run(a.tools, "claim_assign", { work_unit_id: unit, agent: "dev", scope: [`${i}.txt`] }, rootA)).content)
      const event = await launch(a, rootA, unit, "dev", `write-${i}`)
      const child = `dev-${i}`
      sessions.set(child, { id: child, parentID: "root-a", title: unit, time: { created: Date.now() } })
      await a.context(child, "dev")
      await run(a.tools, "vfs_bind", { scope: [`${i}.txt`] }, { sessionID: child, agent: "dev" })
      await run(a.tools, "vfs_write", { path: `${i}.txt`, content: `valid work ${i}` }, { sessionID: child, agent: "dev" })
      await done(a, event)
      authors.push(claim.key)
    }

    // A new plugin instance has no stored authority. Rehome all four author keys,
    // keeping their staged data, then deliver all gates in CodeMode (no tools map).
    const b = await start()
    await run(b.tools, "dispatch_commit", { version: "b", plan: [...units.map((unit) => ({ unit, contract: "continue" })), { unit: "review", contract: "judge four authors" }] }, rootB)
    for (const [i, unit] of units.entries()) {
      await run(b.tools, "dispatch_inputs", { work_unit_id: unit, result_ids: [] }, rootB)
      const reassigned = JSON.parse((await run(b.tools, "claim_assign", { work_unit_id: unit, agent: "dev", scope: [`${i}.txt`], author_key: authors[i] }, rootB)).content)
      expect(reassigned.key).toBe(authors[i])
    }
    await run(b.tools, "dispatch_inputs", { work_unit_id: "review", result_ids: [] }, rootB)
    const review = await launch(b, rootB, "review", "verify", "review-1", { author_keys: authors })
    sessions.set("judge", { id: "judge", parentID: "root-b", title: "review", time: { created: Date.now() } })
    const context = await b.context("judge", "verify")
    for (const [i, key] of authors.entries()) expect(context.system.some((part) => part.text.includes(prompt("context.gate_line", { author_key: key, scope: `${i}.txt`, refusal: "" }))), `missing gate ${key}`).toBe(true)
    const c = await start() // current links/gates survive another process/plugin
    const judge: Ctx = { sessionID: "judge", agent: "verify" }
    for (const [i, key] of authors.entries()) {
      const read = await run(c.tools, "vfs_read", { path: `${i}.txt`, author_key: key }, judge)
      expect(read.content).toContain(`valid work ${i}`)
      await run(c.tools, "vfs_verify", { author_key: key, pass: true, finding: "checked" }, judge)
      await run(c.tools, "vfs_consolidate", { author_key: key }, rootB)
      expect(readFileSync(resolve(workspace, `${i}.txt`), "utf8")).toBe(`valid work ${i}`)
    }
    const resultID = await recordResult("Independent verdict")
    await run(c.tools, "deliver_result", { result_ids: [resultID], blocker: true }, judge)
    await done(c, review)
    // A delayed callback cannot finish the new attempt, and a duplicate hook cannot
    // cancel an admission that might already have crossed the native launch boundary.
    const retry = await launch(c, rootB, "review", "verify", "review-2", { sessionID: "judge", author_keys: authors })
    await expect(launch(c, rootB, "review", "verify", "review-2", { sessionID: "judge", author_keys: authors })).rejects.toThrow(promptChunks("refusal.vfs.already_prepared")[1])
    await done(a, review)
    const second = execution("root-b:review-2")
    expect(second.attempt).toBe("2")
    expect(second.settled).toBeFalsy()
    // The retry is a new admission: it delivers an entry recorded after it, not the first attempt's.
    const retryResultID = await recordResult("Independent verdict, retry")
    await run(c.tools, "deliver_result", { result_ids: [retryResultID] }, judge)
    await done(c, retry)

    // A plugin restart alone cannot settle a prepared call with no observed child.
    // A terminal record of that exact native call does, allowing the existing retry.
    const rootC: Ctx = { sessionID: "root-c", agent: "takt" }
    await run(c.tools, "dispatch_commit", { version: "c", plan: [{ unit: "transport", contract: "recover interrupted native launch" }] }, rootC)
    await run(c.tools, "dispatch_inputs", { work_unit_id: "transport", result_ids: [] }, rootC)
    await launch(c, rootC, "transport", "pm", "orphan")
    const restarted = await start()
    const hostCall = (id: string, status: string) => [{ type: "assistant", content: [{ type: "tool", id, name: "subagent", state: { status } }] }]
    await expect(launch(restarted, rootC, "transport", "pm", "retry-absent")).rejects.toThrow()
    expect(execution("root-c:orphan").settled).toBeFalsy()
    hostMessages.set("root-c", hostCall("orphan", "running"))
    await expect(launch(restarted, rootC, "transport", "pm", "retry-running")).rejects.toThrow()
    expect(execution("root-c:orphan").settled).toBeFalsy()
    // A different tool call's error is not evidence about the orphan either.
    hostMessages.set("root-c", hostCall("other", "error"))
    await expect(launch(restarted, rootC, "transport", "pm", "retry-other")).rejects.toThrow()
    expect(execution("root-c:orphan").settled).toBeFalsy()
    hostMessages.set("root-c", hostCall("orphan", "error"))
    const recovered = await launch(restarted, rootC, "transport", "pm", "recovered")
    expect(execution("root-c:orphan").settled).toBeTruthy()
    expect(execution("root-c:recovered").attempt).toBe("2")
    await restarted.fire("execute.after", { ...recovered, status: "error", error: { message: "native failure" } })
  } finally {
    restoreSpawn()
    for (const dispose of disposers) dispose()
    await sleep(100)
  }
}, 90_000)
