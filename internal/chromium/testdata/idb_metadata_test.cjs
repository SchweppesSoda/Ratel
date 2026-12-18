'use strict'
// Synthetic structured-clone fixtures. No browser, profile or live storage.
const {strict: assert} = require('node:assert')
const {serialize} = require('node:v8')
const {project} = require('./idb_references.cjs')
const {auditLogical} = require('./idb_audit.cjs')
const wanted = '5bfa1d21-bb17-4b1d-9a17-a6cfe22e5c95'
const other = 'cc34fbbc-601b-4137-a7cd-ea3f7fe14e63'
const privateText = 'private prompt ' + other
function frame (value, compressed = false) {
  // The plain object/string subset has identical tags in these wire versions.
  const body = serialize(value)
  body[1] = 16
  const raw = Buffer.concat([Buffer.from([255, 21, 254]), Buffer.alloc(12), body])
  if (!compressed) return Buffer.concat([Buffer.of(1), raw])
  // A Snappy block containing a single literal.
  assert.ok(raw.length > 60 && raw.length < 128)
  return Buffer.concat([Buffer.of(1, 255, 17, 2, raw.length, 240, raw.length - 1), raw])
}
const be = s => Buffer.from(s, 'utf16le').swap16()
const str = s => Buffer.concat([Buffer.of(s.length), be(s)])
function database (origin, name, area, version = 1) {
  return [
    {key: Buffer.concat([Buffer.of(0, 0, 0, 0, 201), str(origin), str(name)]), value: Buffer.of(1)},
    {key: Buffer.of(0, 1, 0, 0, 4), value: Buffer.of(version)},
    {key: Buffer.of(0, 1, 0, 0, 50, 1, 0), value: be(area)}
  ]
}
function data (key, value) { return {key: Buffer.concat([Buffer.of(0, 1, 1, 1), key]), value} }
const t3Origin = 't3code_app_0@1'
function inspect (...values) {
  const rows = values.map((value, i) => ({key: Buffer.of(0, 1, 1, 1, 1, 1, 0, 65 + i), value}))
  const store = database(t3Origin, 't3code:connection-runtime', 'thread', 5)
  const report = project([...store, ...rows], new Set([wanted, other]))
  assert.ok(!JSON.stringify(report).includes(privateText))
  return report
}
const json = JSON.stringify({messages: [{nativeId: other}], threadId: wanted, title: privateText, note: '中文'})
const good = inspect(
  frame({nativeThreadRef: {nativeId: wanted.toUpperCase()}, prompt: privateText}),
  frame({payload: json, description: other}),
  frame([null, {sdkSessionId: wanted}], true),
  frame('{"session\\u0049d":"' + wanted + '","input":{"nativeThreadId":"' + other + '"}}'),
  frame({content: {threadId: other}, output: [{sessionId: other}], payload: JSON.stringify({text: privateText})})
)
assert.deepEqual(good.matches, [wanted])
assert.equal(good.compressed, 1)
assert.equal(good.fields, 4)
assert.equal(good.projected, 5)
const unknown = inspect(
  frame(privateText), frame('{"a":1,"a":2}'), frame('{"threadId":'),
  frame({nested: [1]}).subarray(0, -1), Buffer.of(1, 255, 17, 1),
  Buffer.of(1, 255, 17, 2, 255, 255, 255, 255, 127),
  frame('['.repeat(70) + ']'.repeat(70)), frame(new Map([['threadId', wanted]]))
)
assert.equal(unknown.projected, 0)
assert.equal(unknown.opaqueStrings, 1)
assert.deepEqual(unknown.matches, [])
const trailer = frame({sessionId: wanted})
trailer[15] = 1
const withTrailer = inspect(trailer)
assert.equal(withTrailer.trailers, 1)
assert.equal(withTrailer.projected, 0)
assert.deepEqual(withTrailer.matches, [])
const partial = inspect(frame({nativeHandle: wanted}).subarray(0, -1))
assert.equal(partial.projected, 0)
assert.deepEqual(partial.matches, [wanted])

// Recovery metadata must come from the same logical snapshot as the keys.
function meta (tag, value, ...suffix) {
  return {key: Buffer.of(0, 0, 0, 0, tag, ...suffix), value: Buffer.from(value)}
}
const logical = [meta(0, [5]), meta(2, [21, 0, 0, 0, 16]), meta(50, [8, 1], 0)]
assert.equal(auditLogical({logical}).pendingRecovery, false)
assert.throws(() => auditLogical({logical: [...logical, meta(50, [8, 1], 1)]}), /pending_scope/)
assert.throws(() => auditLogical({logical: [...logical, meta(3, [1])]}), /blob_closure/)

for (const value of [
  {nativeHandle: {id: wanted, nativeId: other}}, {nativeThreadRef: {id: other, nativeId: wanted}},
  {nativeThreadId: [wanted]}, {nativeThreadId: 1}, {nativeHandle: {unexpected: wanted}},
  JSON.stringify({sessionId: [wanted]}), {nativeThreadRef: {other: wanted}},
  {payload: '{"threadId":"old","threadId":"' + wanted + '"}'}
]) assert.equal(inspect(frame(value)).projected, 0)
for (const value of [
  {nativeHandle: {id: wanted}}, {codex_thread_id: wanted},
  {toolCalls: [{input: {nativeThreadRef: {nativeId: wanted}}, output: {content: other}}]},
  {payload: JSON.stringify({payload: JSON.stringify({nativeHandle: {id: wanted}})})},
  {payload: JSON.stringify(JSON.stringify({threadId: wanted}))},
  {threadsById: {[wanted]: {title: other}}}
]) assert.deepEqual(inspect(frame(value)).matches, [wanted])
assert.deepEqual(inspect(frame({[other]: wanted, messages: [{codex_thread_id: other}]})).matches, [])
const nullable = inspect(frame({parentThreadId: null, sourceThreadId: wanted}))
assert.equal(nullable.projected, 1)
assert.deepEqual(nullable.matches, [wanted])
assert.equal(inspect(frame({parentThreadId: 0})).projected, 0)
assert.equal(inspect(frame({providerThreadRef: {nativeId: wanted, id: other}})).projected, 0)

const {web} = require('./idb_references.cjs')
const uiKey = Buffer.from('_t3code://app\x00\x01t3code:ui-state:v1', 'latin1')
const uiData = Buffer.from('\x01' + JSON.stringify({threadLastVisitedAtById: {[wanted]: 1},
  content: {threadId: other}}), 'latin1')
const ui = web([{key: uiKey, value: uiData}, {key: Buffer.from('unclassified'), value: uiData},
  {key: uiKey, value: Buffer.from('\x01{"threadId":"a","threadId":"b"}')}], new Set([wanted, other]), false)
assert.deepEqual(ui.matches, [wanted])
assert.equal(ui.counts.unresolved, 2)
const localRow = (origin, key, obj, wide = false) => ({
  key: Buffer.concat([Buffer.from('_' + origin + '://app\x00'), Buffer.of(wide ? 0 : 1),
    Buffer.from(key, wide ? 'utf16le' : 'latin1')]),
  value: Buffer.from('\x01' + JSON.stringify(obj), 'latin1')
})
const local = web([
  localRow('paseo', 'workspace-layout-state', {state: {layoutByWorkspace: {w: {
    target: {agentId: other}, providerThreadRef: {nativeId: wanted}}}}}, true),
  localRow('paseo', 'paseo-drafts', {state: {drafts: {a: {input: {threadId: other}}}}}),
  localRow('paseo', '@paseo:daemon-registry', {threadId: other}),
  localRow('t3code', 't3code:ui-state:v1', {prompt: {threadId: other}}),
  localRow('t3code', 't3code:renderer-state:v2', {threadId: other}),
  localRow('paseo', 't3code:ui-state:v1', {threadId: other}),
  localRow('paseo', 'paseo-replica-cache', {threadId: other}),
  localRow('paseo', 'opaque', {threadId: other})
], new Set([wanted, other]), false)
assert.deepEqual(local.matches, [wanted])
assert.equal(local.counts.paseo_ui, 2)
assert.equal(local.counts.t3_ui, 1)
assert.equal(local.counts.legacy_restore, 2)
assert.equal(local.counts.unresolved, 5)
assert.equal(local.counts.opaque_registry, 1)
assert.equal(local.counts.other_keys, 2)
assert.deepEqual(web([localRow('t3code', 't3code:closed-views:v2', {sourceThreadId: wanted})],
  new Set([wanted]), false).matches, [wanted])

const digest = require('node:crypto').createHash('sha256').update('never run').digest('hex')
const bundle = data(Buffer.concat([Buffer.of(1), str('host/plugin.' + digest + '.js')]), frame('never run'))
const bundles = database('paseo_app_0@1', 'paseo-plugin-client-bundles', 'bundles')
assert.equal(project([...bundles, bundle], new Set()).counts.bundle_digest_verified, 1)
assert.equal(project([...bundles, {...bundle, value: frame('changed')}], new Set()).counts.bundle_digest_verified, undefined)
const replica = database('paseo_app_0@1', 'paseo-replica-row-store', 'rows', 2)
const agent = data(Buffer.concat([Buffer.of(4, 3, 1), str('server'), Buffer.of(1), str('agent'),
  Buffer.of(1), str('id')]), frame({nativeThreadId: wanted}))
assert.deepEqual(project([...replica, agent], new Set([wanted])).counts, {})
replica.push({key: Buffer.of(0, 1, 0, 0, 100, 1, 30, 0), value: be('payloadBytes')})
assert.equal(project([...replica, agent], new Set()).counts.replica_v2_agent, 1)
// The connection catalog also persists authorization data and corrupt backups.
const connection = (area, version = 5) => database(t3Origin, 't3code:connection-runtime', area, version)
const idKey = Buffer.concat([Buffer.of(1), str(other)])
const snapshot = data(idKey, frame({threadId: wanted}, true))
for (const store of [connection('catalog'), connection('catalog', 4), connection('query'),
  connection('server-config'), connection('unknown'), connection('thread', 6),
  connection('shell').slice(0, 2), database(t3Origin, 't3code:browser-history:v1', 'history')]) {
  const report = project([...store, snapshot], new Set([wanted, other]))
  assert.equal(report.records, 1)
  assert.equal(report.projected, 0)
  assert.equal(report.compressed, 0)
  assert.equal(report.fields, 0)
  assert.deepEqual(report.matches, [])
}
let reads = 0
const opaque = {key: data(Buffer.concat([Buffer.of(1), str('document:corrupt:1')])).key,
  get value () { reads++; return frame({nativeThreadId: wanted}) }}
const protectedReport = project([...connection('catalog'), opaque], new Set([wanted]))
const unnamedReport = project([opaque], new Set([wanted]))
assert.equal(unnamedReport.records, 1)
assert.equal(unnamedReport.projected, 0)
assert.equal(reads, 0)
assert.equal(protectedReport.counts.connection_runtime, 1)
assert.equal(protectedReport.counts.connection_catalog, 1)
for (const area of ['shell', 'thread']) {
  const report = project([...connection(area), snapshot], new Set([wanted]))
  assert.equal(report.projected, 1)
  assert.equal(report.compressed, 1)
  assert.deepEqual(report.matches, [wanted])
}
// On one generation, the catalog cannot contribute key or value hits while
// a neighboring thread snapshot remains independently inspectable.
const mixed = [...connection('catalog'), opaque,
  {key: Buffer.of(0, 1, 0, 0, 50, 2, 0), value: be('thread')},
  data(idKey, frame({nativeThreadId: other}))]
mixed.at(-1).key[2] = 2
const split = project(mixed, new Set([wanted, other]))
assert.deepEqual(split.matches, [other])
assert.equal(split.records, 2)
assert.equal(split.projected, 1)
assert.equal(split.fields, 1)
assert.equal(reads, 0)
const cloud = database(t3Origin, 't3code:cloud-auth', 'keys')
const wrapper = frame({threadId: wanted})
wrapper.writeBigUInt64BE(BigInt(wrapper.length - 1), 4)
wrapper.writeUInt32BE(6, 12)
const wrapped = data(Buffer.of(1, 1, 0, 65), Buffer.concat([wrapper, Buffer.of(160, 0, 0, 0, 1, 75)]))
const auth = project([...cloud, wrapped], new Set([wanted]))
assert.equal(auth.counts.crypto_key_trailer, 1)
assert.equal(auth.counts.crypto_key_envelope, undefined)
assert.equal(auth.projected, 0)
wrapped.value[12] = 1
assert.equal(project([...cloud, wrapped], new Set()).counts.crypto_key_trailer, undefined)
// A missing trailer or a schema upgrade must not turn an authentication
// value into a readable user object, even if it would deserialize cleanly.
for (const version of [1, 2]) {
  const store = database(t3Origin, 't3code:cloud-auth', 'keys', version)
  const entry = data(Buffer.concat([Buffer.of(1), str('relay-dpop-proof-key')]), frame({threadId: wanted}))
  const r = project([...store, entry], new Set([wanted]))
  assert.equal(r.projected, 0)
  assert.equal(r.fields, 0)
  assert.deepEqual(r.matches, [])
  assert.equal(r.counts.dpop_key_locator, version === 1 ? 1 : undefined)
  const changed = project([...store, {...entry, key: wrapped.key}], new Set([wanted]))
  assert.equal(changed.counts.dpop_key_locator, undefined)
  assert.deepEqual(changed.matches, [])
}
