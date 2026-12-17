import { z } from "zod"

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
