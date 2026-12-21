// A transport fixture for the current history IPC, not plugin-local storage.
// Production behavior is additionally exercised against the real CLI in ssot.
export function historyFixture(initial = {}, stageAgents = ["dev", "fix", "simplify"]) {
 const inputs = new Map(Object.entries(initial.inputs ?? {}))
 const undelivered = new Map()
 const executions = structuredClone(initial.executions ?? {})
 const holders = { ...initial.holders }
 // Direct orchestrator activities, keyed by activity_id, with their capturing instance.
 const activities = structuredClone(initial.activities ?? {})
 // Instances that renewed a lease; an execution whose owner never did is orphaned.
 const leases = new Set(initial.leases ?? [])
 const reply = value => ({ out: JSON.stringify(value), code: 0 })
 const denied = err => ({ err, code: 1 })
 function activeChild(child, agent) { return Object.values(executions).find(d => !d.settled && d.child === child && (!agent || d.agent === agent)) }
 const dropHolder = r => { delete holders[r.child] }
 const handlers = {
  inputs(r) {
   const ids = [...(r.result_ids ?? [])], from = ids.map(() => undefined), absent = []
   for (const unit of r.units ?? []) {
    const d = Object.values(executions).findLast(e => e.root === r.session && e.unit === unit && !e.cycle && e.result?.length && !e.blocker)
    if (!d) { absent.push(unit); continue }
    for (const id of d.result) { ids.push(id); from.push(unit) }
   }
   inputs.set(`${r.session}\0${r.event}`, ids); undelivered.set(`${r.session}\0${r.event}`, absent)
   return reply({ inputs: ids.map((id, i) => ({ id, title: `entry ${id}`, ...(from[i] ? { unit: from[i] } : {}) })), undelivered: absent })
  },
  lease(r) { leases.add(r.owner); return reply(null) },
  executions(r) {
   const open = Object.fromEntries(Object.entries(activities).filter(([, a]) => a.state === "in flight"))
   return reply({ executions, orphaned: Object.values(executions).filter(d => !d.settled && !(d.owner && leases.has(d.owner))).map(d => d.dispatch),
    activities: open, orphaned_activities: Object.keys(open).filter(id => !(open[id].owner && leases.has(open[id].owner))).sort((a, b) => a.localeCompare(b)) })
  },
  activity_start(r) { activities[r.activity_id] ??= { activity_id: r.activity_id, session_id: r.session, node_kind: r.node_kind, state: "in flight", flight: "observed running", ...(r.owner ? { owner: r.owner } : {}) }; return undefined },
  activity_finish(r) { const a = activities[r.activity_id]; if (a) { a.state = "settled"; delete a.flight; a.outcome = r.outcome }; return undefined },
  activity_unmonitored(r) { const a = activities[r.activity_id]; if (a?.state === "in flight") { a.flight = "capture unmonitored" }; return undefined },
  execution(r) {
   if (r.dispatch) return reply(executions[r.dispatch] ?? null)
   // Named by unit, the root's ordinary execution: the unsettled one first, else its latest.
   const own = Object.values(executions).filter(d => d.root === r.session && d.unit === r.event && !d.cycle)
   const d = own.find(e => !e.settled) ?? own.at(-1)
   return d ? reply(d) : denied(`unit ${r.event} names no ordinary delegation; use a work unit name as delegated or reported`)
  },
  resolve(r) { return reply(activeChild(r.child,r.agent) ?? (holders[r.child] ? {root:holders[r.child]} : null)) },
  prepare(r, claims) {
   const ids=inputs.get(`${r.session}\0${r.event}`)
   if (ids === undefined) return denied(`launch refused: inputs absent for root ${r.session} unit ${r.event}; call dispatch_inputs before delegating`)
   if (stageAgents.includes(r.agent) && !claims.some(c => c.root_session_id===r.session && c.work_unit_id===r.event && c.agent_id===r.agent && c.pending)) return {out:JSON.stringify({ok:false,error_code:'missing_claim',error:`launch refused: no matching pending clean claim for session ${r.session}, work unit ${r.event}; call claim_assign`}),code:0}
   if (r.author_keys !== undefined && (!Array.isArray(r.author_keys) || !r.author_keys.length || r.author_keys.some(x=>typeof x!=="string" || !x.trim()) || new Set(r.author_keys).size!==r.author_keys.length)) return denied("author_keys must list unique, nonempty staged author keys")
   if (executions[r.dispatch]) return reply({execution:executions[r.dispatch],launchable:false})
   if (Object.values(executions).some(d=>!d.settled && d.root===r.session && d.unit===r.event)) return denied("unit already in flight")
   const attempt=String(1+Object.values(executions).filter(d=>d.root===r.session && d.unit===r.event).length)
   const d={dispatch:r.dispatch,root:r.session,unit:r.event,attempt,agent:r.agent,caller:r.caller,admitted_at:Date.now(),inputs:[...ids],...(undelivered.get(`${r.session}\0${r.event}`)?.length?{undelivered:undelivered.get(`${r.session}\0${r.event}`)}:{}),...(r.child?{child:r.child}:{}),...(r.owner?{owner:r.owner}:{})}
   d.ready=true; executions[r.dispatch]=d;
   for(const author of r.author_keys??[])claims.push({key:`gate-${r.dispatch}-${author}`,root_session_id:r.session,work_unit_id:r.event,agent_id:r.agent,target_instance:r.agent,pending:true,scope:[],author_key:author})
   return reply({...d,launchable:true})
  },
  attach_child(r) {
   const bound=activeChild(r.child,r.agent)
   if (r.dispatch) {
    const d=executions[r.dispatch]
    if(!d || d.settled || (r.attempt && r.attempt!==d.attempt) || (d.child && d.child!==r.child) || (bound && bound!==d))return denied("native callback no longer names its prepared attempt")
    d.child=r.child;d.launched=true;delete d.pending_launch;return reply(d)
   }
   if(bound)return reply(bound)
   if(Object.values(executions).some(d=>d.child===r.child))return reply(null)
   const d=Object.values(executions).find(d=>!d.settled&&!d.child&&d.root===r.session&&d.unit===r.event&&d.agent===r.agent&&d.caller===r.caller&&(!r.created_at||r.created_at>=d.admitted_at-1000))
   if(!d){return reply(null)}d.child=r.child;d.launched=true;delete d.pending_launch;return reply(d)
  },
  deliver(r) {
   const d=activeChild(r.child,r.agent)
   if(!d || (r.dispatch && d.dispatch!==r.dispatch) || (r.attempt && d.attempt!==r.attempt))return denied("deliver_result belongs to a running delegation; nothing was credited")
   d.delivery=[...new Set([...(d.delivery??[]),...r.result_ids])];d.blocker=!!r.blocker
   if(!r.blocker)d.result=[...new Set([...(d.result??[]),...r.result_ids])]
   return reply({result_ids:d.delivery})
  },
  cancel(r) {
   const d=executions[r.dispatch]
   if(!d || d.root!==r.session || d.attempt!==r.attempt || d.unit!==r.event) return denied("wrong attempt")
   if(!d.settled)d.cancelling=true
   return reply({ok:true})
  },
  interrupt(r) {
   const d=executions[r.dispatch]
   if(!d || d.root!==r.session || d.attempt!==r.attempt || d.child!==r.child) return denied("wrong child")
   return reply({ok:true})
  },
  finish(r) {
   const d=executions[r.dispatch]
   if(d && d.attempt===r.attempt && d.child===r.child) d.settled=true
   return undefined
  },
  abandon(r) {
   const d=executions[r.dispatch]
   if(!d || d.cycle) return denied(`unit ${r.event} names no ordinary delegation; use a work unit name as delegated or reported`)
   if(d.settled) return reply({ok:true})
   if(!d.cancelling || d.attempt!==r.attempt) return denied("not cancelling")
   if((d.child ?? "") !== (r.child ?? "")) return {out:JSON.stringify({ok:false,error_code:"abandon_child_changed",error:`session ${d.child ?? ""} attached to unit ${d.unit} while abandoning; stop session ${d.child ?? ""} before abandoning unit ${d.unit}`}),code:0}
   d.settled=true
   return reply({ok:true})
  },
  switch(r) {holders[r.child]=r.session;return reply(null)},
  session_deleted: dropHolder,
  handoff: dropHolder,
  abort_switch: dropHolder,
 }
 // takt-ai dispatch spells every unit name a request carries one way before
 // any handler reads it (normalizeUnitNames): the plugin forwards them as is.
 const unitName = name => typeof name === "string" ? name.trim().toLowerCase() : name
 const unitNames = list => Array.isArray(list) ? list.map(unitName) : list
 function normalized(r) {
  if (!r || typeof r !== "object") return r
  return { ...r, event: unitName(r.event), units: unitNames(r.units), withdrawals: unitNames(r.withdrawals), scope: unitNames(r.scope),
   ...(Array.isArray(r.plan) ? { plan: r.plan.map(u => ({ ...u, unit: unitName(u.unit), prerequisites: unitNames(u.prerequisites) })) } : {}),
   ...(r.qa_round ? { qa_round: { ...r.qa_round, units: unitNames(r.qa_round.units) } } : {}) }
 }
 function answer(kind, command, r, claims = []) {
  if (kind !== "dispatch") return undefined
  return handlers[command]?.(normalized(r), claims)
 }
 return {inputs,executions,activities,holders,answer,activeChild,reply,denied}
}
