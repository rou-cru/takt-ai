import assert from "node:assert/strict"
import plugin from "./takt-vfs.ts"
import {historyFixture} from "./history-fixture.mjs"
const owner=historyFixture({executions:Object.fromEntries(["dev","dev-none"].map((agent,i)=>[agent,{dispatch:agent,root:"root",unit:"unit-1",attempt:"1",agent,caller:"root",child:i?"child-none":"child",inputs:[],admitted_at:0}]))})

let claimResponse = []
const storage = new Map()
const hooks = {}
const tools = {}
const claimsCalls = []
globalThis.Bun = {
  spawn(argv) {
    assert.equal(argv[0], "/test/takt-ai")
    if (argv.includes("--state")) {
      const stateArg = argv[argv.indexOf("--state") + 1]
      assert.equal(stateArg.startsWith("/workspace/"), false)
      assert.match(stateArg, /\/workspaces\/[0-9a-f]{16}\/vfs$/)
    }
    const call = { argv }
    return {
      stdin: { write(json) { call.request = JSON.parse(json) }, end() {} },
      get stdout() {
        if(argv[1]==="dispatch") {const r=JSON.parse(argv[argv.indexOf("--request")+1]);const a=owner.answer("dispatch",r.action,r);if(a)return a.out}
        if(argv[2]==="adopt-gates")return JSON.stringify({ok:true,gates:claimResponse.filter(c=>c.author_key).map(c=>({key:c.key,author_key:c.author_key,scope:["src/one.go"]}))})
        if (argv[2] === "claims") {
          claimsCalls.push(call.request)
          return JSON.stringify({ ok: true, claims: claimResponse })
        }
        return JSON.stringify({ ok: true })
      },
      stderr: "",
      exited: Promise.resolve(0),
    }
  },
}

await plugin.setup({
  location: { directory: "/workspace" },
  storage: { async get(key) { return storage.get(key) }, async set(key, value) { storage.set(key, value) } },
  session: {
    context: async () => [],
    async get({ sessionID }) { return sessionID === "root" ? {} : { parentID: "root", title: "unit-1" } },
    hook: async (name, callback) => { hooks[name] ??= []; hooks[name].push(callback); return { dispose() {} } },
    create: async () => ({ id: "created" }), wait: async()=>new Promise(()=>{}), prompt: async () => {}, interrupt: async () => {},
  },
  agent: { async get({ agentID }) { return { data: { id: agentID, permissions: agentID === "dev-none" ? [] : [
    { action: "vfs_read", resource: "*", effect: "allow" },
    { action: "vfs_write", resource: "*", effect: "allow" },
  ] } } } },
  permission: { hook: async () => () => {} }, shell: { hook: async () => () => {} },
  tool: {
    hook: async () => ({ dispose() {} }),
    transform: async callback => {
      callback({
        add(definition) { tools[definition.name] = definition }, namespace() {}, list() { return [] },
        get() { return undefined }, update() {}, remove() {},
      })
      return { dispose() {} }
    },
  },
  event: { subscribe: () => ({ [Symbol.asyncIterator]: () => ({ next: () => new Promise(() => {}) }) }) },
})

// vfs_inspect reads records that hold no claim, so its permission rule alone
// gates it and the claim-bound context never filters it.
assert.ok(tools.vfs_inspect, "fixture expects the registered VFS inspect tool")
const vfsNames = Object.keys(tools).filter(name => name.startsWith("vfs_") && name !== "vfs_inspect")
assert.ok(vfsNames.includes("vfs_read"), "fixture expects the registered VFS read tool")
const root = "root"
const matching = {
  key: "claim-1", root_session_id: root, work_unit_id: "unit-1", agent_id: "dev",
  target_instance: "dev", pending: true, active: false, scope: ["src/one.go"],
}

async function context(agent, claims) {
  claimResponse = claims
  const event = { agent, sessionID: agent === "dev-none" ? "child-none" : "child", tools: Object.fromEntries(vfsNames.map(name => [name, {}])), system: [] }
  for (const callback of hooks.context) await callback(event)
  return event
}

const byName = (a, b) => a.localeCompare(b)
const exact = await context("dev", [matching])
assert.deepEqual(Object.keys(exact.tools).sort(byName), ["vfs_read", "vfs_write"].sort(byName))
assert.equal(exact.system.length, 2)
assert.match(exact.system[0].text,/consumes no recorded invariant/)
assert.match(exact.system[1].text, /Work unit unit-1/)
assert.match(exact.system[1].text, /src\/one\.go/)
assert.doesNotMatch(exact.system[1].text, /verdict/)

// A verifier's gate claim carries the author key it judges and no scope.
const gate = await context("dev", [{ ...matching, scope: [], author_key: "author-1" }])
assert.equal(gate.system.length, 2)
assert.match(gate.system[1].text, /author_key author-1/)
assert.match(gate.system[1].text, /already bound/)

const noClaim = await context("dev", [])
assert.deepEqual(Object.keys(noClaim.tools), [])
assert.equal(noClaim.system.length, 1)
assert.match(noClaim.system[0].text, /consumes no recorded invariant/)

for (const mismatch of [
  { ...matching, target_instance: "other" },
  { ...matching, work_unit_id: "unit-other" },
]) {
  const rejected = await context("dev", [mismatch])
  assert.deepEqual(Object.keys(rejected.tools), [])
  assert.equal(rejected.system.length, 1)
assert.match(rejected.system[0].text, /consumes no recorded invariant/)
}

const noPermission = await context("dev-none", [{ ...matching, agent_id: "dev-none", target_instance: "dev-none" }])
assert.deepEqual(Object.keys(noPermission.tools), [])
assert.equal(noPermission.system.length, 1)
assert.match(noPermission.system[0].text, /consumes no recorded invariant/)
assert.ok(claimsCalls.length >= 4, "child contexts with permissions consult root claims")

claimResponse = [{ ...matching, root_session_id: "previous", key: "old-key", staged: true, scope: ["index.html"] }]
const rootEvent = { agent: "takt", sessionID: root, tools: {}, system: [] }
for (const callback of hooks.context) await callback(rootEvent)
assert.match(rootEvent.system[0].text, /old-key/)
assert.match(rootEvent.system[0].text, /index.html/)
assert.match(rootEvent.system[0].text, /"staged":true/)
assert.match(rootEvent.system[0].text, /without author_key refuses any overlap and discards nothing/)
assert.match(rootEvent.system[0].text, /to continue staged work, pass its author_key with the exact retained scope/)
