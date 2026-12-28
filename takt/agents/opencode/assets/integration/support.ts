import { mkdirSync, mkdtempSync } from "node:fs"
import { tmpdir } from "node:os"
import { join, resolve } from "node:path"
import { expect } from "bun:test"
import { TAKT_AI, ToolResultSchema, must, patchGlobal } from "../test-support"

// These tests run the rendered plugin against the real takt-ai CLI and memory service the Go launcher
// started (TAKT_TEST_BINARY, TAKT_MEMORY_DIR, HOME), so they belong to the container.
export const HOME = must(process.env.HOME, "HOME")
const MEMORY_SOCKET = resolve(must(process.env.TAKT_MEMORY_DIR, "TAKT_MEMORY_DIR"), "memory.sock")

// scratch makes the workspace and the state root the CLI under test writes to.
export function scratch() {
  const root = mkdtempSync(join(tmpdir(), "takt-integration-"))
  const workspace = join(root, "workspace")
  const stateRoot = join(root, "takt-state")
  mkdirSync(workspace)
  mkdirSync(HOME, { recursive: true })
  process.env.HOST_PID = String(process.pid)
  process.env.TAKT_STATE_DIR = stateRoot
  return { workspace, stateRoot }
}

export function cli(argv: string[], cwd?: string): string {
  const run = Bun.spawnSync([TAKT_AI, ...argv], { env: process.env, cwd, stderr: "pipe" })
  if (run.exitCode !== 0) throw new Error(`takt-ai ${argv.join(" ")} exited ${run.exitCode}: ${run.stderr.toString()}`)
  return run.stdout.toString()
}

// coordination asks the history what it recorded, as the plugin's own requests do.
export const coordination = (workspace: string, request: Record<string, unknown>) =>
  JSON.parse(cli(["dispatch", "--workspace", workspace, "--request", JSON.stringify(request)]))

// withoutCodegraph runs every takt-ai command for real except CodeGraph indexing, which would acquire an indexer.
// Each command takes the environment as scratch left it: Bun.spawn would otherwise start from the one this process began with.
export function withoutCodegraph(reply: { stderr: string; exitCode: number }): () => void {
  const real = Bun.spawn
  return patchGlobal(Bun, "spawn", (argv: string[], options: object) =>
    argv[1] === "codegraph" ? { stdout: "", stderr: reply.stderr, exited: Promise.resolve(reply.exitCode) } : Reflect.apply(real, Bun, [argv, { env: process.env, ...options }]))
}

// memoryCall speaks to the real memory service over its socket, as the crew integration does: a bind on /admin
// and a record on /crew.
export async function memoryCall(path: string, name: string, args: Record<string, unknown>, meta?: Record<string, unknown>) {
  const body = JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args, ...(meta && { _meta: meta }) } })
  const response = await fetch(`http://memory${path}`, {
    unix: MEMORY_SOCKET, method: "POST", body, headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream" },
  })
  const text = await response.text()
  const reply = JSON.parse(text)
  expect(!reply.error && !reply.result.isError, text).toBe(true)
  return reply.result
}

export type Ctx = { sessionID: string; agent: string; id?: string; messageID?: string }
export type Tools = Map<string, object>

// call invokes a callback the plugin registered with the host.
export function call(callback: unknown, ...args: unknown[]) {
  if (typeof callback !== "function") throw new Error("the plugin registered a callback that is not callable")
  return Reflect.apply(callback, undefined, args)
}

export async function run(tools: Tools, name: string, input: unknown, ctx: Ctx) {
  return ToolResultSchema.parse(await call(Reflect.get(tools.get(name) ?? {}, "execute"), input, ctx))
}

// toolEditor is the registry the host hands to tool.transform: it collects what the plugin adds.
export const toolEditor = (tools: Tools) => ({
  list: () => [], get: () => undefined, update() {}, namespace() {}, remove() {},
  add(definition: { name: string }) { tools.set(definition.name, definition) },
})
