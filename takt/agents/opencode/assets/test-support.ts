import { readdirSync, readFileSync } from "node:fs"
import { resolve } from "node:path"
import { z } from "zod"
import { renderTemplate } from "./takt-lib/shared.ts"

// The takt-ai the plugins are rendered for: a stand-in unless a test runs against a real build.
export const TAKT_AI = process.env.TAKT_TEST_BINARY ?? "/test/takt-ai"
// CONFIRM is the prefix of every consent the plugins assert.
export const CONFIRM = "takt_confirm_"

// The registry the plugins are rendered from: runtime prompts and tool texts (takt/prompts/assets) and
// the plugin UI texts. Tests name a text by its id and render it as the plugin does, so wording lives
// in the registry alone; a wrong prompt or a wrong variable still fails.
const Registry = z.object({
  entries: z.array(z.object({ id: z.string(), text: z.string() })).default([]),
  tools: z.array(z.object({ name: z.string(), description: z.string().optional(), params: z.record(z.string(), z.string()).default({}) })).default([]),
})
const PROMPTS_DIR = resolve(import.meta.dir, "../../../prompts/assets")
const REGISTRY_FILES = [...readdirSync(PROMPTS_DIR).map((file) => resolve(PROMPTS_DIR, file)), resolve(import.meta.dir, "../plugin_ui.yaml")]
const TEXTS: Record<string, string> = {}
for (const file of REGISTRY_FILES) {
  const { entries, tools } = Registry.parse(Bun.YAML.parse(readFileSync(file, "utf8")))
  for (const { id, text } of entries) TEXTS[id] = text
  for (const { name, description, params } of tools) {
    if (description !== undefined) TEXTS[`tool.${name}.description`] = description
    for (const [param, text] of Object.entries(params)) TEXTS[`tool.${name}.param.${param}`] = text
  }
}
// prompt renders the registry text id with vars, exactly as a plugin renders it.
export function prompt(id: string, vars: Record<string, string> = {}): string {
  return renderTemplate(TEXTS, "text", id, vars)
}
// promptChunks are the fixed passages of a registry text between its variables, for assertions on
// a text whose variables the test does not control.
export function promptChunks(id: string): string[] {
  const template = TEXTS[id]
  if (template === undefined) throw new Error(`missing Takt text template: ${id}`)
  return template.split(/\{\{[a-z0-9_]+\}\}/).filter((chunk) => chunk.trim() !== "")
}

export function must<T>(value: T | undefined | null, label: string): T {
  if (value === undefined || value === null) throw new Error(`missing ${label}`)
  return value
}

export function patchGlobal(target: object, key: string, value: unknown): () => void {
  const original = Reflect.get(target, key)
  if (!Reflect.set(target, key, value)) throw new Error(`cannot replace ${key}`)
  return () => { Reflect.set(target, key, original) }
}

export function setupPluginSync(setup: (context: never) => unknown, context: object): () => void {
  const cleanup = Reflect.apply(setup, undefined, [context])
  return typeof cleanup === "function" ? () => { Reflect.apply(cleanup, undefined, []) } : () => {}
}

export async function setupPlugin(setup: (context: never) => unknown, context: object): Promise<() => void> {
  const cleanup = await Reflect.apply(setup, undefined, [context])
  return typeof cleanup === "function" ? () => { Reflect.apply(cleanup, undefined, []) } : () => {}
}

export const ContractsSchema = z.object({
  inspect_page_limit: z.number(),
  vfs_bind: z.object({ ok: z.boolean(), key: z.string(), attempt_id: z.string(), invariants_version: z.string() }),
  vfs_claims: z.object({ ok: z.boolean(), claims: z.array(z.unknown()) }),
  vfs_op: z.object({ ok: z.boolean(), content: z.string(), revision: z.number(), delta_hash: z.string(), outdated_paths: z.array(z.string()) }),
  dispatch_ack: z.object({ ok: z.boolean() }),
  handoff: z.object({
    envelope: z.object({ result: z.string(), additional_context: z.string(), extra_artifacts: z.array(z.string()), memory: z.array(z.number()) }),
    child: z.string(), notice: z.string(),
  }),
  abort: z.object({
    envelope: z.object({ result: z.string(), additional_context: z.string(), extra_artifacts: z.array(z.string()), memory: z.array(z.number()) }),
    child: z.string(), root: z.string(), notice: z.string(),
  }),
  dispatch_null: z.null(),
  dag_normal: z.unknown(),
  dag_states: z.unknown(),
  dag_activity_unmonitored: z.unknown(),
  dag_unavailable: z.unknown(),
  dispatch_request: z.object({ action: z.string() }).loose(),
  dispatch_switch_request: z.object({ action: z.string(), requirements: z.null() }).loose(),
  dispatch_validate_request: z.object({ action: z.string() }).loose(),
  dispatch_inputs_request: z.object({ action: z.string(), event: z.string(), result_ids: z.array(z.number()) }).loose(),
})

export const ClaimSchema = z.object({
  key: z.string().optional(), root_session_id: z.string().optional(), work_unit_id: z.string().optional(),
  agent_id: z.string().optional(), target_instance: z.string().optional(),
  pending: z.boolean().optional(), active: z.boolean().optional(), staged: z.boolean().optional(),
  scope: z.array(z.string()).optional(), reads: z.array(z.string()).optional(), author_key: z.string().optional(),
}).loose()
export type TestClaim = z.infer<typeof ClaimSchema>

export const DispatchCallSchema = z.object({ action: z.string() }).loose()
export const OpenCodeEventSchema = z.object({ type: z.string(), data: z.record(z.string(), z.unknown()) }).loose()
export const ToolResultSchema = z.object({ content: z.string(), metadata: z.record(z.string(), z.unknown()).optional() }).loose()
