import { afterAll, beforeAll, describe, expect, mock, test } from "bun:test"
import * as solid from "solid-js"
import { testRender } from "@opentui/solid"
import type { JSX } from "solid-js"
import dagPlugin from "./takt-dag/tui"
import { TAKT_AI, must, patchGlobal, prompt, setupPluginSync } from "./test-support"

const FRAME = { width: 100, height: 40 }
const title = (detail: string) => prompt("dag.title_with_detail", { detail })
const SETTLE_ATTEMPTS = 100
const SETTLE_STEP_MS = 2

type Reply = { out?: string; err?: string; code?: number; hang?: boolean }
type Rendered = { data?: { sessionID?: string } }
type RenderFn = (input: { sessionID: string }) => JSX.Element
 type Slot = { append?: string; prepend?: string; render: RenderFn }

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))
const until = async (ready: () => boolean, attempts = SETTLE_ATTEMPTS): Promise<void> => {
  if (ready() || attempts === 0) return
  await sleep(SETTLE_STEP_MS)
  return until(ready, attempts - 1)
}

// Under Bun's node condition solid-js resolves to its server build, where
// effects, mounts and cleanups never run. The views' lifecycle is what these
// tests exercise, so effects and mounts run once, immediately, and cleanups are
// kept for the test to run when it unmounts. Signals are plain in that build, so
// a view shows the state as of its render: the tests remount to read the result
// of a poll, which is the documented way a view picks up the last snapshot.
const cleanups: Array<() => void> = []
const unmount = () => cleanups.splice(0).forEach((cleanup) => cleanup())
beforeAll(() => {
  mock.module("solid-js", () => ({
    ...solid,
    createEffect: (run: () => void) => { run() },
    onMount: (run: () => void) => { run() },
    onCleanup: (run: () => void) => { cleanups.push(run) },
  }))
})
afterAll(() => {
  mock.module("solid-js", () => solid)
})
const snapshot = (extra: Record<string, unknown> = {}) => ({
  projection_revision: 4, history_position: 4, session_id: "root", capture: "current", plan_version: "plan-7",
  counts: { planned: 0, in_flight: 0, completed: 1, failed: 0, backtracked: 0, interrupted: 0, withdrawn: 0 },
  nodes: [{ id: "unit-a", state: "settled", outcome: "completed", launched: true, layer: 0 }], edges: [], activities: [], ...extra,
})
const reply = (value: unknown): Reply => ({ out: JSON.stringify(value) })

// startDag mounts the real plugin against a scripted takt-ai; each poll is one
// spawn, so the recorded argv shows exactly what the view asked for.
function startDag(respond: () => Reply, opts: { confirm?: boolean; current?: string; interruptFails?: boolean; syntheticFails?: boolean } = {}) {
  const spawned: string[][] = []
  const killed: number[] = []
  let route: { render: (input: Rendered) => JSX.Element } | undefined
  let sidebar: Slot | undefined
  let app: Slot | undefined
  const layers: Array<() => { commands?: Array<{ id?: string; bind?: string; slash?: { name: string }; run: () => void }> }> = []
  const navigated: unknown[] = []
  const toasts: Array<{ variant?: string; message: string }> = []
  const interrupts: string[] = []
  const synthetics: Array<{ sessionID: string; text: string }> = []
  const confirms: unknown[] = []
  const restoreSpawn = patchGlobal(Bun, "spawn", (argv: string[]) => {
    spawned.push(argv)
    const answer = respond()
    return { stdout: answer.out ?? "", stderr: answer.err ?? "", exited: answer.hang ? new Promise<number>(() => {}) : Promise.resolve(answer.code ?? 0), kill() { killed.push(spawned.length) } }
  })
  const cleanup = setupPluginSync(dagPlugin.setup, {
    location: { directory: "/workspace" },
    data: { location: { default: () => ({ directory: "/workspace" }) }, session: { root: (id: string) => id } },
    theme: { text: { base: "white", muted: "gray", feedback: { error: { base: "red" } } } },
    client: { session: {
      async interrupt(input: { sessionID: string }) { interrupts.push(input.sessionID); if (opts.interruptFails) throw new Error("interrupt failed") },
      async synthetic(input: { sessionID: string; text: string }) { synthetics.push(input); if (opts.syntheticFails) throw new Error("notice failed") },
    } },
    ui: {
      router: { register(value: typeof route) { route = value; return () => {} }, current: () => ({ type: "session", sessionID: opts.current ?? "root" }), navigate(destination: unknown) { navigated.push(destination) } },
      dialog: { async confirm(options: unknown) { confirms.push(options); return opts.confirm ?? true } },
      toast: { show(options: { variant?: string; message: string }) { toasts.push(options) } },
      slot(value: Slot) {
        if (value.append === "sidebar.footer") sidebar = value
        if (value.append === "app") app = value
        return () => {}
      },
    },
    keymap: { layer: (input: (typeof layers)[number]) => { layers.push(input) } },
  })
  return {
    spawned, killed, layers, navigated, toasts, interrupts, synthetics, confirms,
    route: (sessionID: string | undefined) => must(route, "route registration").render({ data: { sessionID } }),
    sidebar: (sessionID: string) => must(sidebar, "sidebar registration").render({ sessionID }),
    app: () => must(app, "app registration").render({ sessionID: "root" }),
    stop() {
      cleanup()
      restoreSpawn()
    },
  }
}

// visit mounts a view, lets its poll land, unmounts it, and remounts to read
// what the poll left behind.
async function visit(respond: () => Reply, view: (dag: ReturnType<typeof startDag>) => JSX.Element) {
  const dag = startDag(respond)
  try {
    const first = await testRender(() => view(dag), FRAME)
    await until(() => dag.spawned.length > 0)
    await sleep(SETTLE_STEP_MS * 5)
    first.renderer.destroy()
    unmount()
    const second = await testRender(() => view(dag), FRAME)
    try {
      await second.renderOnce()
      return { frame: second.captureCharFrame(), spawned: dag.spawned }
    } finally {
      second.renderer.destroy()
      unmount()
    }
  } finally {
    dag.stop()
  }
}

describe("DAG route view", () => {
  test("polls the session's snapshot and shows its header, graph and legend", async () => {
    const { frame, spawned } = await visit(() => reply(snapshot()), (d) => d.route("root"))
    expect(frame).toContain(title(`1 ${prompt("dag.count.done")}`))
    expect(frame).toContain("unit-a")
    expect(frame).not.toContain("projection")
    expect(spawned[0]).toEqual([
      TAKT_AI, "dag", "status", "--workspace", "/workspace",
      "--session", "root", "--format", "json",
    ])
  })

  test("a failing query with nothing to keep leaves the DAG unavailable and says why", async () => {
    const { frame } = await visit(() => ({ code: 2, err: " store locked\n" }), (d) => d.route("root"))
    expect(frame).toContain(title("unavailable"))
    expect(frame).toContain("store locked")
    expect(frame).toContain(prompt("dag.state.none"))
  })

  test("an exit code without stderr is reported by its code", async () => {
    const { frame } = await visit(() => ({ code: 9 }), (d) => d.route("root"))
    expect(frame).toContain(prompt("dag.status.exited", { code: "9" }))
  })

  test("output that is not JSON is reported as a failed query", async () => {
    const { frame } = await visit(() => ({ out: "not json" }), (d) => d.route("root"))
    expect(frame).toContain(title("unavailable"))
    expect(frame).toContain(prompt("dag.state.none"))
  })

  test("a snapshot that does not match the wire contract is reported as a failed query", async () => {
    const { frame } = await visit(() => reply({ capture: "current", nodes: [], edges: [] }), (d) => d.route("root"))
    expect(frame).toContain("invalid DAG snapshot JSON")
    expect(frame).toContain(title("unavailable"))
  })

  test("takt answering that it cannot project is unavailable, not a failure", async () => {
    const { frame } = await visit(() => reply({ capture: "unavailable" }), (d) => d.route("root"))
    expect(frame).toContain(prompt("dag.status.unavailable"))
    expect(frame).toContain(title("unavailable"))
  })

  test("a snapshot with a broken topology is rejected as invalid", async () => {
    const twins = snapshot({ nodes: [{ id: "a", state: "planned", launched: false, layer: 0 }, { id: "a", state: "planned", launched: false, layer: 0 }] })
    const { frame } = await visit(() => reply(twins), (d) => d.route("root"))
    expect(frame).toContain(prompt("dag.status.rejected", { reason: "duplicate node identity" }))
    expect(frame).toContain(title("invalid"))
    expect(frame).toContain(prompt("dag.state.none"))
  })

  test("a confirmed empty DAG says there is no planned work", async () => {
    const { frame } = await visit(() => reply(snapshot({ capture: "empty", nodes: [] })), (d) => d.route("root"))
    expect(frame).toContain(title("empty"))
    expect(frame).toContain(prompt("dag.state.empty"))
  })

  test("waits for a session before asking takt anything", async () => {
    const { frame, spawned } = await visit(() => reply(snapshot()), (d) => d.route(undefined))
    expect(frame).toContain(title("waiting"))
    expect(frame).toContain(prompt("dag.state.waiting"))
    expect(spawned).toEqual([])
  })
})

describe("DAG route entry", () => {
  test("<leader>d and /takt-dag open the route for the current session", () => {
    const dag = startDag(() => ({ hang: true }))
    try {
      dag.app()
      const open = dag.layers.flatMap((layer) => layer().commands ?? []).find((command) => command.id === "takt.dag.open")
      expect(open?.bind).toBe("<leader>d")
      expect(open?.slash?.name).toBe("takt-dag")
      must(open, "open command").run()
      expect(dag.navigated).toEqual([{ type: "plugin", name: "takt.dag", data: { sessionID: "root" } }])
    } finally { dag.stop() }
  })
})

describe("/takt-abort", () => {
  const command = (dag: ReturnType<typeof startDag>) => {
    dag.app()
    return dag.layers.flatMap((layer) => layer().commands ?? []).find((entry) => entry.id === "takt.interlocutor.abort")
  }
  const aborted = { envelope: { result: "Aborted", additional_context: "the user ran /takt-abort", extra_artifacts: [], memory: { entries: [] } }, root: "root", child: "child", notice: "The interface is back from pm, whose lent session was aborted." }

  test("the user's confirmed abort is recorded with the user as origin, stops the lent session and returns the notice", async () => {
    const dag = startDag(() => reply(aborted), { current: "child" })
    try {
      const abort = command(dag)
      expect(abort?.slash?.name).toBe("takt-abort")
      must(abort, "abort command").run()
      await until(() => dag.synthetics.length > 0)
      expect(dag.spawned).toEqual([[
        TAKT_AI, "dispatch", "--workspace", "/workspace",
        "--request", JSON.stringify({ action: "abort_switch", child: "child", evidence: "the user ran /takt-abort", origin: "user" }),
      ]])
      expect(dag.interrupts).toEqual(["child"])
      expect(dag.synthetics).toEqual([{ sessionID: "root", text: aborted.notice }])
      expect(dag.toasts.at(-1)?.variant).toBe("success")
    } finally { dag.stop() }
  })

  test("a failed stop still hands the notice to the convening agent and reports the failure", async () => {
    const dag = startDag(() => reply(aborted), { current: "child", interruptFails: true })
    try {
      must(command(dag), "abort command").run()
      await until(() => dag.toasts.length > 0)
      expect(dag.interrupts).toEqual(["child"])
      expect(dag.synthetics).toEqual([{ sessionID: "root", text: `${aborted.notice}\nStopping the lent session failed; it may still be running.` }])
      expect(dag.toasts.at(-1)?.variant).toBe("error")
      expect(dag.toasts.at(-1)?.message).toContain("interrupt failed")
    } finally { dag.stop() }
  })

  test("a failed stop and a failed notice report both failures", async () => {
    const dag = startDag(() => reply(aborted), { current: "child", interruptFails: true, syntheticFails: true })
    try {
      must(command(dag), "abort command").run()
      await until(() => dag.toasts.length > 0)
      expect(dag.toasts.at(-1)?.variant).toBe("error")
      expect(dag.toasts.at(-1)?.message).toContain("interrupt failed")
      expect(dag.toasts.at(-1)?.message).toContain("notice failed")
    } finally { dag.stop() }
  })

  test("a declined confirmation aborts nothing", async () => {
    const dag = startDag(() => reply(aborted), { confirm: false, current: "child" })
    try {
      must(command(dag), "abort command").run()
      await until(() => dag.confirms.length > 0)
      await sleep(SETTLE_STEP_MS * 5)
      expect(dag.spawned).toEqual([])
      expect(dag.interrupts).toEqual([])
    } finally { dag.stop() }
  })

  test("a refusal from the core is shown and stops nothing", async () => {
    const dag = startDag(() => ({ out: JSON.stringify({ ok: false, error: "no interlocutor switch is active for this session; nothing to abort" }), code: 1 }), { current: "root" })
    try {
      must(command(dag), "abort command").run()
      await until(() => dag.toasts.length > 0)
      expect(dag.toasts).toEqual([{ variant: "error", message: "no interlocutor switch is active for this session; nothing to abort" }])
      expect(dag.interrupts).toEqual([])
      expect(dag.synthetics).toEqual([])
    } finally { dag.stop() }
  })
})

describe("DAG route exit", () => {
  test("Esc on the full-screen route returns to the session it was opened from", async () => {
    const dag = startDag(() => ({ hang: true }))
    try {
      const view = await testRender(() => dag.route("root"), FRAME)
      const close = dag.layers.flatMap((layer) => layer().commands ?? []).find((command) => command.id === "takt.dag.close")
      expect(close?.bind).toBe("escape")
      const legend = dag.layers.flatMap((layer) => layer().commands ?? []).find((command) => command.id === "takt.dag.legend")
      expect(legend?.bind).toBe("?")
      must(close, "close command").run()
      expect(dag.navigated).toEqual([{ type: "session", sessionID: "root" }])
      view.renderer.destroy()
      unmount()
    } finally { dag.stop() }
  })

  test("? consumes its key both when it shows and when it hides the legend", async () => {
    const dag = startDag(() => ({ hang: true }))
    try {
      const view = await testRender(() => dag.route("root"), FRAME)
      const legend = must(dag.layers.flatMap((layer) => layer().commands ?? []).find((command) => command.id === "takt.dag.legend"), "legend command")
      expect(legend.run()).not.toBe(false)
      expect(legend.run()).not.toBe(false)
      view.renderer.destroy()
      unmount()
    } finally { dag.stop() }
  })
})

describe("DAG sidebar view", () => {
  test("shows the one-line header and the graph of the confirmed projection", async () => {
    const running = snapshot({
      counts: { planned: 0, in_flight: 1, completed: 1, failed: 0, backtracked: 0, interrupted: 0, withdrawn: 0 },
      nodes: [
        { id: "unit-a", state: "settled", outcome: "completed", launched: true, layer: 0 },
        { id: "unit-b", state: "in_flight", flight: "observed_running", launched: true, layer: 1 },
      ],
      edges: [{ from: "unit-a", to: "unit-b" }],
    })
    const { frame, spawned } = await visit(() => reply(running), (d) => d.sidebar("root"))
    expect(frame).toContain("DAG ✓1 ●1")
    expect(frame).toContain("● unit-b")
    expect(frame).not.toContain("unit-a")
    expect(spawned[0]).toContain("root")
  })

  test("shows only the health and the problem while nothing is confirmed", async () => {
    const { frame } = await visit(() => ({ code: 1, err: "no store" }), (d) => d.sidebar("root"))
    expect(frame).toContain("DAG unavailable")
    expect(frame).toContain("no store")
    expect(frame).not.toContain("unit-a")
  })
})

describe("DAG polling lifetime", () => {
  test("views share one poll, and the last one out kills the query still in flight", async () => {
    const dag = startDag(() => ({ hang: true }))
    try {
      const route = await testRender(() => dag.route("root"), FRAME)
      const sidebar = await testRender(() => dag.sidebar("root"), FRAME)
      await until(() => dag.spawned.length > 0)
      expect(dag.spawned).toHaveLength(1)
      route.renderer.destroy()
      sidebar.renderer.destroy()
      expect(dag.killed).toEqual([])
      unmount()
      expect(dag.killed).toEqual([1])
    } finally { dag.stop() }
  })

  test("following another session drops the query still in flight and asks for the new one", async () => {
    const dag = startDag(() => ({ hang: true }))
    try {
      const first = await testRender(() => dag.route("root"), FRAME)
      await until(() => dag.spawned.length > 0)
      const second = await testRender(() => dag.sidebar("other"), FRAME)
      await until(() => dag.spawned.length > 1)
      expect(dag.killed).toEqual([1])
      expect(dag.spawned[1]).toContain("other")
      expect(dag.spawned[1]).not.toContain("root")
      first.renderer.destroy()
      second.renderer.destroy()
      unmount()
    } finally { dag.stop() }
  })
})
