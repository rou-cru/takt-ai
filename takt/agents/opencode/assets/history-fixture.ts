import { z } from "zod"
import type { TestClaim } from "./test-support"

// A transport fixture for the current history IPC, not plugin-local storage.
// Production behavior is additionally exercised against the real CLI in the integration tests.
export type FixtureExecution = {
  dispatch?: string; root?: string; unit?: string; attempt?: string; agent?: string; caller?: string
  child?: string; inputs?: number[]; delivery?: number[]; result?: number[]; blocker?: boolean; admitted_at?: number
  cancelling?: boolean; ready?: boolean; background?: boolean; settled?: boolean; cycle?: string; role?: string
  prompted?: string; launched?: boolean; owner?: string; undelivered?: string[]; pending_launch?: boolean
}
export type FixtureActivity = {
  activity_id?: string; session_id?: string; state?: string; flight?: string; outcome?: string; owner?: string
}
export type FixtureReply = { out?: string; err?: string; code?: number }
type Initial = {
  inputs?: Record<string, number[]>
  executions?: Record<string, FixtureExecution>
  holders?: Record<string, string>
  activities?: Record<string, FixtureActivity>
  leases?: string[]
}

const Planned = z.object({ unit: z.string(), prerequisites: z.array(z.string()).optional() }).loose()
const Request = z.object({
  session: z.string().optional(), event: z.string().optional(), units: z.array(z.string()).optional(),
  result_ids: z.array(z.number()).optional(), owner: z.string().optional(), child: z.string().optional(),
  agent: z.string().optional(), dispatch: z.string().optional(), caller: z.string().optional(),
  attempt: z.string().optional(), author_keys: z.unknown().optional(), created_at: z.number().optional(),
  blocker: z.boolean().optional(), activity_id: z.string().optional(), outcome: z.string().optional(),
  withdrawals: z.array(z.string()).optional(), scope: z.array(z.string()).optional(),
  plan: z.array(Planned).optional(), qa_round: z.object({ units: z.array(z.string()).optional() }).loose().optional(),
}).loose()
type Req = z.infer<typeof Request>

const key = (session: string | undefined, event: string | undefined) => `${session}\0${event}`
// takt-ai dispatch spells every unit name a request carries one way before
// any handler reads it (normalizeUnitNames): the plugin forwards them as is.
const unitName = (name: string) => name.trim().toLowerCase()
const unitNames = (list: string[] | undefined) => list?.map(unitName)
function normalized(r: Req): Req {
  return {
    ...r, event: r.event === undefined ? undefined : unitName(r.event), units: unitNames(r.units), withdrawals: unitNames(r.withdrawals), scope: unitNames(r.scope),
    ...(r.plan ? { plan: r.plan.map(u => ({ ...u, unit: unitName(u.unit), prerequisites: unitNames(u.prerequisites) })) } : {}),
    ...(r.qa_round ? { qa_round: { ...r.qa_round, units: unitNames(r.qa_round.units) } } : {}),
  }
}

export function historyFixture(initial: Initial = {}, stageAgents: string[] = ["dev", "fix", "simplify"]) {
  const inputs = new Map<string, number[]>(Object.entries(initial.inputs ?? {}).map(([name, ids]) => [name, ids]))
  const undelivered = new Map<string, string[]>()
  const executions: Record<string, FixtureExecution> = structuredClone(initial.executions ?? {})
  const holders: Record<string, string> = { ...initial.holders }
  // Direct orchestrator activities, keyed by activity_id, with their capturing instance.
  const activities: Record<string, FixtureActivity> = structuredClone(initial.activities ?? {})
  // Instances that renewed a lease; an execution whose owner never did is orphaned.
  const leases = new Set(initial.leases ?? [])
  const reply = (value: unknown): FixtureReply => ({ out: JSON.stringify(value), code: 0 })
  const denied = (err: string): FixtureReply => ({ err, code: 1 })
  const execution = (dispatch: string | undefined) => dispatch === undefined ? undefined : executions[dispatch]
  const activeChild = (child: unknown, agent?: string) => Object.values(executions).find(d => !d.settled && d.child === child && (!agent || d.agent === agent))
  const dropHolder = (r: Req) => { if (r.child !== undefined) delete holders[r.child]; return undefined }
  const handlers: Record<string, (r: Req, claims: TestClaim[]) => FixtureReply | undefined> = {
    inputs(r) {
      const ids = [...(r.result_ids ?? [])]
      const from: Array<string | undefined> = ids.map(() => undefined)
      const absent: string[] = []
      for (const unit of r.units ?? []) {
        const d = Object.values(executions).findLast(e => e.root === r.session && e.unit === unit && !e.cycle && e.result?.length && !e.blocker)
        if (!d) { absent.push(unit); continue }
        for (const id of d.result ?? []) { ids.push(id); from.push(unit) }
      }
      inputs.set(key(r.session, r.event), ids); undelivered.set(key(r.session, r.event), absent)
      return reply({ inputs: ids.map((id, i) => ({ id, title: `entry ${id}`, ...(from[i] ? { unit: from[i] } : {}) })), undelivered: absent })
    },
    lease(r) { if (r.owner !== undefined) leases.add(r.owner); return reply(null) },
    executions() {
      const open = Object.fromEntries(Object.entries(activities).filter(([, a]) => a.state === "in_flight"))
      return reply({
        executions, orphaned: Object.values(executions).filter(d => !d.settled && !(d.owner && leases.has(d.owner))).map(d => d.dispatch),
        activities: open, orphaned_activities: Object.keys(open).filter(id => !(open[id].owner && leases.has(open[id].owner))).sort((a, b) => a.localeCompare(b)),
      })
    },
    activity_start(r) {
      if (r.activity_id !== undefined) activities[r.activity_id] ??= { activity_id: r.activity_id, session_id: r.session, state: "in_flight", flight: "observed_running", ...(r.owner ? { owner: r.owner } : {}) }
      return undefined
    },
    activity_finish(r) {
      const a = r.activity_id === undefined ? undefined : activities[r.activity_id]
      if (a) { a.state = "settled"; delete a.flight; a.outcome = r.outcome }
      return undefined
    },
    activity_unmonitored(r) {
      const a = r.activity_id === undefined ? undefined : activities[r.activity_id]
      if (a?.state === "in_flight") a.flight = "unmonitored"
      return undefined
    },
    execution(r) {
      if (r.dispatch) return reply(execution(r.dispatch) ?? null)
      // Named by unit, the root's ordinary execution: the unsettled one first, else its latest.
      const own = Object.values(executions).filter(d => d.root === r.session && d.unit === r.event && !d.cycle)
      const d = own.find(e => !e.settled) ?? own.at(-1)
      return d ? reply(d) : denied(`unit ${r.event} names no ordinary delegation; use a work unit name as delegated or reported`)
    },
    resolve(r) { return reply(activeChild(r.child, r.agent) ?? (r.child !== undefined && holders[r.child] ? { root: holders[r.child] } : null)) },
    prepare(r, claims) {
      const ids = inputs.get(key(r.session, r.event)) ?? []
      if (r.agent !== undefined && stageAgents.includes(r.agent) && !claims.some(c => c.root_session_id === r.session && c.work_unit_id === r.event && c.agent_id === r.agent && c.pending)) {
        return { out: JSON.stringify({ ok: false, error_code: "missing_claim", error: `launch refused: no matching pending clean claim for session ${r.session}, work unit ${r.event}; call claim_assign` }), code: 0 }
      }
      const authorKeys: unknown = r.author_keys
      if (authorKeys !== undefined && (!Array.isArray(authorKeys) || !authorKeys.length || authorKeys.some(x => typeof x !== "string" || !x.trim()) || new Set(authorKeys).size !== authorKeys.length)) return denied("author_keys must list unique, nonempty staged author keys")
      const existing = execution(r.dispatch)
      if (existing) return reply({ execution: existing, launchable: false })
      if (Object.values(executions).some(d => !d.settled && d.root === r.session && d.unit === r.event)) return denied("unit already in flight")
      const attempt = String(1 + Object.values(executions).filter(d => d.root === r.session && d.unit === r.event).length)
      const missing = undelivered.get(key(r.session, r.event))
      const d: FixtureExecution = {
        dispatch: r.dispatch, root: r.session, unit: r.event, attempt, agent: r.agent, caller: r.caller, admitted_at: Date.now(), inputs: [...ids],
        ...(missing?.length ? { undelivered: missing } : {}), ...(r.child ? { child: r.child } : {}), ...(r.owner ? { owner: r.owner } : {}),
      }
      d.ready = true
      if (r.dispatch !== undefined) executions[r.dispatch] = d
      for (const author of Array.isArray(authorKeys) ? authorKeys : []) {
        claims.push({ key: `gate-${r.dispatch}-${author}`, root_session_id: r.session, work_unit_id: r.event, agent_id: r.agent, target_instance: r.agent, pending: true, scope: [], author_key: author })
      }
      return reply({ ...d, launchable: true })
    },
    attach_child(r) {
      const bound = activeChild(r.child, r.agent)
      if (r.dispatch) {
        const d = execution(r.dispatch)
        if (!d || d.settled || (r.attempt && r.attempt !== d.attempt) || (d.child && d.child !== r.child) || (bound && bound !== d)) return denied("native callback no longer names its prepared attempt")
        d.child = r.child; d.launched = true; delete d.pending_launch
        return reply(d)
      }
      if (bound) return reply(bound)
      if (Object.values(executions).some(d => d.child === r.child)) return reply(null)
      const d = Object.values(executions).find(d => !d.settled && !d.child && d.root === r.session && d.unit === r.event && d.agent === r.agent && d.caller === r.caller && (!r.created_at || r.created_at >= (d.admitted_at ?? 0) - 1000))
      if (!d) return reply(null)
      d.child = r.child; d.launched = true; delete d.pending_launch
      return reply(d)
    },
    deliver(r) {
      const d = activeChild(r.child, r.agent)
      if (!d || (r.dispatch && d.dispatch !== r.dispatch) || (r.attempt && d.attempt !== r.attempt)) return denied("deliver_result belongs to a running delegation; nothing was credited")
      const ids = r.result_ids ?? []
      d.delivery = [...new Set([...(d.delivery ?? []), ...ids])]; d.blocker = !!r.blocker
      if (!r.blocker) d.result = [...new Set([...(d.result ?? []), ...ids])]
      return reply({ result_ids: d.delivery })
    },
    cancel(r) {
      const d = execution(r.dispatch)
      if (!d || d.root !== r.session || d.attempt !== r.attempt || d.unit !== r.event) return denied("wrong attempt")
      if (!d.settled) d.cancelling = true
      return reply({ ok: true })
    },
    interrupt(r) {
      const d = execution(r.dispatch)
      if (!d || d.root !== r.session || d.attempt !== r.attempt || d.child !== r.child) return denied("wrong child")
      return reply({ ok: true })
    },
    finish(r) {
      const d = execution(r.dispatch)
      if (d && d.attempt === r.attempt && d.child === r.child) d.settled = true
      return undefined
    },
    abandon(r) {
      const d = execution(r.dispatch)
      if (!d || d.cycle) return denied(`unit ${r.event} names no ordinary delegation; use a work unit name as delegated or reported`)
      if (d.settled) return reply({ ok: true })
      if (!d.cancelling || d.attempt !== r.attempt) return denied("not cancelling")
      if ((d.child ?? "") !== (r.child ?? "")) {
        return { out: JSON.stringify({ ok: false, error: `session ${d.child ?? ""} attached to unit ${d.unit} while abandoning; stop session ${d.child ?? ""} before abandoning unit ${d.unit}` }), code: 0 }
      }
      d.settled = true
      return reply({ ok: true })
    },
    switch(r) { if (r.child !== undefined && r.session !== undefined) holders[r.child] = r.session; return reply(null) },
    session_deleted: dropHolder,
    handoff: dropHolder,
    abort_switch: dropHolder,
  }
  function answer(kind: string, command: string, request: Record<string, unknown>, claims: TestClaim[] = []): FixtureReply | undefined {
    const parsed = Request.safeParse(request)
    return kind === "dispatch" && parsed.success ? handlers[command]?.(normalized(parsed.data), claims) : undefined
  }
  return { inputs, executions, activities, holders, answer, activeChild, reply, denied }
}
