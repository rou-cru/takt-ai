import assert from 'node:assert/strict'
import { spawn, execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { realpathSync } from 'node:fs'
import { Readable } from 'node:stream'
import { mkdir, readFile } from 'node:fs/promises'
import { resolve } from 'node:path'
import { request } from 'node:http'
import plugin from './takt-vfs.ts'
const workspace=resolve('workspace'),stateRoot=resolve('takt-state'),bin=process.argv[2]
process.env.TAKT_STATE_DIR=stateRoot
await mkdir(workspace,{recursive:true}); await mkdir(process.env.HOME,{recursive:true})
const wsHash=createHash('sha256').update(realpathSync(workspace)).digest('hex').slice(0,16)
const state=resolve(stateRoot,'workspaces',wsHash,'vfs')
globalThis.Bun={spawn(argv,opts){
 if(argv[1]==='codegraph')return {stdout:'',stderr:'',exited:Promise.resolve(0)}
 const p=spawn(argv[0],argv.slice(1),{cwd:opts.cwd,env:process.env,detached:opts.detached,stdio:[opts.stdin==='ignore'?'ignore':'pipe','pipe','pipe']})
 return {stdin:p.stdin,stdout:Readable.toWeb(p.stdout),stderr:Readable.toWeb(p.stderr),exited:new Promise((r,j)=>{p.on('error',j);p.on('close',r)})}
}}
// The memory service is real: the test starts it on its own TAKT_MEMORY_DIR. A crew entry is recorded
// the way the crew integration does, a bind on /admin and a record on /crew, both over the service socket.
const MEMORY_SOCKET=resolve(process.env.TAKT_MEMORY_DIR,'memory.sock')
function memoryCall(path,name,args,meta){
 const body=JSON.stringify({jsonrpc:'2.0',id:1,method:'tools/call',params:{name,arguments:args,...(meta&&{_meta:meta})}})
 return new Promise((ok,fail)=>{
  const req=request({socketPath:MEMORY_SOCKET,path,method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json, text/event-stream'}},res=>{
   let out='';res.on('data',c=>out+=c);res.on('end',()=>{const reply=JSON.parse(out);assert.ok(!reply.error&&!reply.result.isError,out);ok(reply.result)})})
  req.on('error',fail);req.end(body)
 })
}
async function recordResult(title){
 const workspaceKey=JSON.parse(execFileSync(bin,['memory','start'],{env:process.env,cwd:workspace,encoding:'utf8'})).workspace
 await memoryCall('/admin','bind',{host_session:'judge',agent:'verify',claimed_root:'root-b',workspace:workspaceKey})
 const res=await memoryCall('/crew','record',{nature:'observation',scope:'workspace',title,content:'All four staged authors checked',evidence:'Read all staged files'},{'ai.opencode/sessionID':'judge'})
 return Number(res.content[0].text.replace('Recorded #',''))
}
const history=r=>JSON.parse(execFileSync(bin,['dispatch','--workspace',workspace,'--state',state,'--request',JSON.stringify(r)],{env:process.env,encoding:'utf8'}))
const sessions=new Map(),hostMessages=new Map(),idleSessions=new Set(),idleWaiters=new Map()
const markIdle=child=>{
 idleSessions.add(child)
 for(const resolve of idleWaiters.get(child)??[]){resolve()}
 idleWaiters.delete(child)
}
const waitForIdle=async({sessionID})=>{
 if(idleSessions.has(sessionID)){return}
 await new Promise(resolve=>{const waits=idleWaiters.get(sessionID)??[];waits.push(resolve);idleWaiters.set(sessionID,waits)})
}
const permissions=['vfs_bind','vfs_read','vfs_write','vfs_delete','vfs_verify'].map(action=>({action,resource:'*',effect:'allow'}))
async function start(){
 const tools={},hooks={},contexts=[],events=[]
 let wake
 async function* stream(){
  for(;;){
   if(!events.length){await new Promise(resolve=>wake=resolve)}
   while(events.length){yield events.shift()}
  }
 }
 await plugin.setup({location:{directory:workspace},storage:{get(){throw new Error('plugin authority read')},set(){throw new Error('plugin authority write')}},
 session:{get:async({sessionID})=>sessions.get(sessionID)??{id:sessionID},context:async({sessionID})=>hostMessages.get(sessionID)??[],hook:async(name,cb)=>{if(name==='context'){contexts.push(cb)}return {dispose(){}}},wait:waitForIdle,interrupt:async()=>{},prompt:async()=>{},synthetic:async()=>{}},
 agent:{get:async()=>({data:{permissions}})},tool:{hook:async(name,cb)=>{hooks[name]??=[];hooks[name].push(cb);return {dispose(){}}},transform:async(cb)=>{cb({list:()=>[],get:()=>undefined,update(){},add(d){tools[d.name]=d},namespace(){},remove(){}});return {dispose(){}}}},
 permission:{hook:async()=>({dispose(){}})},shell:{hook:async()=>({dispose(){}})},event:{subscribe:()=>({[Symbol.asyncIterator]:stream})}})
 return {tools,idle(child){markIdle(child);events.push({id:`idle-${child}`,type:"session.idle",data:{sessionID:child}});wake?.()},async fire(name,e){for(const cb of hooks[name]??[])await cb(e)},async context(sessionID,agent){const e={sessionID,agent,system:[]};for(const cb of contexts){await cb(e)}return e}}
}
const launchHosts=new Map()
const a=await start(),rootA={sessionID:'root-a',agent:'takt'},rootB={sessionID:'root-b',agent:'takt'}
const units=Array.from({length:4},(_,i)=>`author-${i}`)
await a.tools.dispatch_commit.execute({version:'a',plan:units.map(unit=>({unit,contract:`stage ${unit}`}))},rootA)
async function launch(p,root,unit,agent,id,extra={}){
 const e={tool:'subagent',sessionID:root.sessionID,agent:'takt',id,input:{description:unit,agent,...extra}}
 if(extra.sessionID)idleSessions.delete(extra.sessionID)
 await p.fire('execute.before',e)
 launchHosts.set(`${e.sessionID}:${e.id}`,p)
 return e
}
async function done(p,e){
 const dispatch=`${e.sessionID}:${e.id}`,d=history({action:'execution',dispatch})
 const content=hostMessages.get(e.sessionID)?.[0]?.content??[]
 hostMessages.set(e.sessionID,[{type:'assistant',content:[...content.filter(part=>part.id!==e.id),{type:'tool',name:'subagent',id:e.id,state:{status:'completed'}}]}])
 const callback={...e,status:'completed',result:{content:'running',metadata:{sessionID:d.child,status:'running'}}}
 await p.fire('execute.after',callback)
 // Earlier fixture hosts remain alive: their native callback and child idle
 // still reach the host that launched the call, even if another also sees it.
 const host=launchHosts.get(dispatch)??p
 if(host!==p)await host.fire('execute.after',callback)
 if(d.settled)return
 assert.ok(!history({action:'execution',dispatch}).settled,'launch return ended active child')
 host.idle(d.child)
 for(let i=0;i<100 && !history({action:'execution',dispatch}).settled;i++)await new Promise(resolve=>setTimeout(resolve,5))
 assert.ok(history({action:'execution',dispatch}).settled,'idle did not terminate exact attempt')
}
const authors=[]
for(const [i,unit] of units.entries()){
 await a.tools.dispatch_inputs.execute({work_unit_id:unit,result_ids:[]},rootA)
 const claim=JSON.parse((await a.tools.claim_assign.execute({work_unit_id:unit,agent:'dev',scope:[`${i}.txt`]},rootA)).content)
 const e=await launch(a,rootA,unit,'dev',`write-${i}`)
 const child=`dev-${i}`;sessions.set(child,{id:child,parentID:'root-a',title:unit,time:{created:Date.now()}})
 await a.context(child,'dev')
 await a.tools.vfs_bind.execute({}, {sessionID:child,agent:'dev'})
 await a.tools.vfs_write.execute({path:`${i}.txt`,content:`valid work ${i}`},{sessionID:child,agent:'dev'})
 await done(a,e)
 authors.push(claim.key)
}
// A new plugin instance has no stored authority. Rehome all four author keys,
// keeping their staged data, then deliver all gates in CodeMode (no tools map).
const b=await start()
await b.tools.dispatch_commit.execute({version:'b',plan:[...units.map(unit=>({unit,contract:'continue'})),{unit:'review',contract:'judge four authors'}]},rootB)
for(const [i,unit]of units.entries()){
 await b.tools.dispatch_inputs.execute({work_unit_id:unit,result_ids:[]},rootB)
 const r=JSON.parse((await b.tools.claim_assign.execute({work_unit_id:unit,agent:'dev',scope:[`${i}.txt`],author_key:authors[i]},rootB)).content)
 assert.equal(r.key,authors[i])
}
await b.tools.dispatch_inputs.execute({work_unit_id:'review',result_ids:[]},rootB)
const review=await launch(b,rootB,'review','verify','review-1',{author_keys:authors})
sessions.set('judge',{id:'judge',parentID:'root-b',title:'review',time:{created:Date.now()}})
const context=await b.context('judge','verify')
for(const key of authors)assert.ok(context.system.some(t=>t.text.includes(`author_key ${key}:`)),`missing gate ${key}`)
const c=await start() // current links/gates survive another process/plugin
for(const[i,key]of authors.entries()){
 const caller={sessionID:'judge',agent:'verify'}
 const content=await c.tools.vfs_read.execute({path:`${i}.txt`,author_key:key},caller)
 assert.ok(content.content.includes(`valid work ${i}`))
 await c.tools.vfs_verify.execute({author_key:key,pass:true,finding:'checked'},caller)
 await c.tools.vfs_consolidate.execute({author_key:key},rootB)
 assert.equal(await readFile(resolve(workspace,`${i}.txt`),'utf8'),`valid work ${i}`)
}
const resultID=await recordResult('Independent verdict')
await c.tools.deliver_result.execute({result_ids:[resultID],blocker:true},{sessionID:'judge',agent:'verify'})
await done(c,review)
// A delayed callback cannot finish the new attempt, and a duplicate hook cannot
// cancel an admission that might already have crossed the native launch boundary.
const retry=await launch(c,rootB,'review','verify','review-2',{sessionID:'judge',author_keys:authors})
await assert.rejects(()=>launch(c,rootB,'review','verify','review-2',{sessionID:'judge',author_keys:authors}),/already prepared/)
await done(a,review)
const d=history({action:'execution',dispatch:'root-b:review-2'})
assert.equal(d.attempt,'2');assert.ok(!d.settled)
// The retry is a new admission: it delivers an entry recorded after it, not the first attempt's.
const retryResultID=await recordResult('Independent verdict, retry')
await c.tools.deliver_result.execute({result_ids:[retryResultID]},{sessionID:'judge',agent:'verify'})
await done(c,retry)
// A plugin restart alone cannot settle a prepared call with no observed child.
// A terminal record of that exact native call does, allowing the existing retry.
const rootC={sessionID:'root-c',agent:'takt'}
await c.tools.dispatch_commit.execute({version:'c',plan:[{unit:'transport',contract:'recover interrupted native launch'}]},rootC)
await c.tools.dispatch_inputs.execute({work_unit_id:'transport',result_ids:[]},rootC)
await launch(c,rootC,'transport','pm','orphan')
const restarted=await start()
const hostCall=status=>[{type:'assistant',content:[{type:'tool',id:'orphan',name:'subagent',state:{status}}]}]
await assert.rejects(()=>launch(restarted,rootC,'transport','pm','retry-absent'))
assert.ok(!history({action:'execution',dispatch:'root-c:orphan'}).settled)
hostMessages.set('root-c',hostCall('running'))
await assert.rejects(()=>launch(restarted,rootC,'transport','pm','retry-running'))
assert.ok(!history({action:'execution',dispatch:'root-c:orphan'}).settled)
// A different tool call's error is not evidence about the orphan either.
hostMessages.set('root-c',[{type:'assistant',content:[{type:'tool',id:'other',name:'subagent',state:{status:'error'}}]}])
await assert.rejects(()=>launch(restarted,rootC,'transport','pm','retry-other'))
assert.ok(!history({action:'execution',dispatch:'root-c:orphan'}).settled)
hostMessages.set('root-c',hostCall('error'))
const recovered=await launch(restarted,rootC,'transport','pm','recovered')
assert.ok(history({action:'execution',dispatch:'root-c:orphan'}).settled)
assert.equal(history({action:'execution',dispatch:'root-c:recovered'}).attempt,'2')
await restarted.fire('execute.after',{...recovered,status:'error',result:{content:'native failure'}})
console.log('four authors retained across roots; all gates adopted; real core verdict/consolidation; restart/retry/late callback passed')
