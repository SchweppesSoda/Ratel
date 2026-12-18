'use strict'
const fs = require('node:fs')
const {readLogical, auditLogical, unsignedInt, utf16} = require('./idb_audit.cjs')
const {decode} = require('./idb_keys.cjs')
const {metadata, jsonMetadata} = require('./idb_metadata.cjs')

// Resolve names from logical metadata on the very same generation. Never
// infer a database/store from its numeric ID or a profile directory alone.
function catalog (rows) {
  const dbs = new Map(), stores = new Map(), versions = new Map(), indexes = new Map()
  function put (map, key, value) {
    if (map.has(key)) throw Error('ambiguous_metadata')
    map.set(key, value)
  }
  for (const row of rows) {
    const {prefix: [db, store], suffix: [tag, id, field, attr]} = decode(row.key)
    if (store) continue
    if (!db && tag === 201) put(dbs, unsignedInt(row.value), [utf16(id), utf16(field)])
    if (db && tag === 4) put(versions, db, Number(unsignedInt(row.value)))
    if (db && tag === 50 && field === 0) put(stores, db + ':' + id, utf16(row.value))
    if (db && tag === 100 && attr === 0) {
      const k = db + ':' + id
      indexes.set(k, [...(indexes.get(k) || []), utf16(row.value)])
    }
  }
  return (db, store) => {
    const [origin, name] = dbs.get(db) || []
    const key = db + ':' + store
    return {origin, name, version: versions.get(db), store: stores.get(key), indexes: indexes.get(key) || []}
  }
}
function project (rows, selected) {
  const lookup = catalog(rows), counts = {}
  const count = key => { counts[key] = (counts[key] || 0) + 1 }
  const text = key => key?.type === 1 ? utf16(key.data) : ''
  const hits = new Set()
  const budget = {items: 500000, bytes: 64 << 20, compressed: 0, trailers: 0}
  let records = 0, blobs = 0, binary = 0, projected = 0, fields = 0, opaqueStrings = 0
  function match (text) {
    for (const [id] of text.matchAll(/[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}/gi)) {
      if (selected.has(id.toLowerCase())) hits.add(id.toLowerCase())
    }
  }
  function visit (key) {
    if (!key) return
    if (key.type === 4) return key.data.forEach(visit)
    if (key.type === 6) binary++
    if (key.type === 1) match(Buffer.from(key.data).swap16().toString('utf16le'))
  }
  for (const row of rows) {
    const {prefix: [db, store, index], suffix} = decode(row.key)
    if (!db || !store) continue
    const {origin, name, version, store: area, indexes} = lookup(db, store)
    const auth = name === 't3code:cloud-auth'
    const t3 = origin === 't3code_app_0@1'
    if (index === 1n) records++
    // Connection catalogs also contain credentials, including in corrupt
    // document backups. Never project their keys, decompress or visit values.
    if (!auth && (t3 || name?.startsWith('t3code:'))) {
      const runtime = t3 && name === 't3code:connection-runtime'
      if (index === 1n && runtime) {
        count('connection_runtime')
        if (area === 'catalog') count('connection_catalog')
      }
      if (index === 1n && t3 && name === 't3code:browser-history:v1') count('browser_history')
      if (!runtime || version !== 5 || indexes.length || (area !== 'thread' && area !== 'shell')) continue
    }
    // Partial catalogs can still expose a candidate through logical keys,
    // but missing store metadata cannot qualify a value for traversal.
    if (index === 1n && origin && name && area) {
      try {
        const key = suffix[0], context = {}
        if (auth) {
          if (!t3 || area !== 'keys') continue
          context.cloudKey = true
          if (version === 1 && !indexes.length && text(key) === 'relay-dpop-proof-key') count('dpop_key_locator')
        }
        if (origin === 'paseo_app_0@1') {
          if (name === 'paseo-plugin-client-bundles' && version === 1 && area === 'bundles') {
            const m = /^([^/]+)\/([^/]+)\.([a-f0-9]{64})\.js$/.exec(text(key))
            if (m && m.slice(1, 3).every(s => encodeURIComponent(decodeURIComponent(s)) === s)) context.bundleHash = m[3]
          } else if (name === 'paseo-project-icon-cache' && version === 1 && area === 'key-value') count('icon_cache')
          else if (name === 'paseo-replica-row-store') {
            if (area === 'meta' && text(key) === 'schema_version') count('replica_meta')
            else if (area === 'rows' && key.type === 4 && key.data.length === 3 &&
              key.data.every(part => text(part)) && ((version === 1 && !indexes.length) ||
              (version === 2 && indexes.length === 1 && indexes[0] === 'payloadBytes'))) {
              const kind = text(key.data[1])
              if (['checkpoint', 'project', 'workspace', 'agent', 'timeline'].includes(kind)) count('replica_v' + version + '_' + kind)
            }
          }
        }
        try {
          if (metadata(row.value, text => { fields++; match(text) }, budget, context)) projected++
          else opaqueStrings++
        } finally {
          if (context.bundleVerified) count('bundle_digest_verified')
          if (context.nullLink) count('nullable_links')
          if (context.cloudKey) count('cloud_key_store')
          if (context.cryptoTrailer) count('crypto_key_trailer')
          if (context.wrapped) count('cloud_key_object')
          if (context.cryptoEnvelope) count('crypto_key_envelope')
        }
      } catch {
        // Keep a positive observation from a partially checked value. Count
        // all unknown encodings and budget failures as unresolved records.
      }
    }
    if (index === 3n) blobs++
    if (auth) continue
    visit(suffix[0])
    if (index >= 30n) visit(suffix[1])
  }
  return {counts, records, blobs, binary, projected, fields, opaqueStrings, trailers: budget.trailers,
    compressed: budget.compressed, matches: [...hits].sort()}
}
// Local Storage keys contain a DOMString tag. Do not guess the encoding
// or use a different product's decoder for an unknown origin.
function webKey (key, session) {
  if (key.length > 4096) return 'other_keys'
  const raw = key.toString('latin1')
  const local = /^_(paseo|t3code):\/\/app\x00([\x00\x01])/.exec(raw)
  let product, name
  if (session) {
    name = /^map-[0-9]+-(.+)$/.exec(raw)?.[1]
    if (!name) return 'other_keys'
  } else {
    if (!local) return 'other_keys'
    product = local[1]
    const bytes = key.subarray(local[0].length)
    if (local[2] === '\x00' && bytes.length % 2) return 'other_keys'
    name = bytes.toString(local[2] === '\x00' ? 'utf16le' : 'latin1')
  }
  if (product !== 't3code') {
    if (['paseo-drafts', 'workspace-layout-state'].includes(name)) return 'paseo_ui'
    if (['@paseo:replica-cache', 'paseo-replica-cache', 'agent-timelines'].includes(name)) return 'legacy_restore'
    if (name === '@paseo:daemon-registry') return 'opaque_registry'
  }
  if (product !== 'paseo') {
    if (/^(t3code|codething):renderer-state:/.test(name) ||
        /^t3code:(?:closed-views|prompt-stash|right-panel-state):v1$/.test(name)) return 'legacy_restore'
    if (/^t3code:(?:composer-drafts|terminal-state|right-panel-state|diff-panel-state|ui-state|closed-views|prompt-stash):v[1-9]\d*$/.test(name)) return 't3_ui'
  }
  return 'other_keys'
}
// Never decode registry, legacy or unclassified values. A UI projection
// observes native handle fields, not ownership of a frontend agent ID.
function web (rows, selected, session) {
  const counts = {entries: rows.length, structured: 0, unresolved: 0, metadata: 0,
    paseo_ui: 0, t3_ui: 0, legacy_restore: 0, opaque_registry: 0, other_keys: 0, invalid_ui: 0}
  const hits = new Set()
  let budget = 500000
  for (const {key, value} of rows) {
    const k = key.toString('latin1')
    if (k === 'VERSION' || /^META(ACCESS)?:/.test(k) ||
        (session && /^(namespace-|next-map-id$|version$)/.test(k))) {
      counts.metadata++
      continue
    }
    const kind = webKey(key, session)
    if (kind !== 'paseo_ui' && kind !== 't3_ui') {
      counts[kind]++
      counts.unresolved++
      continue
    }
    try {
      if (!session && ![0, 1].includes(value[0])) throw Error()
      const bytes = session ? value : value.subarray(1)
      const encoding = session || !value[0] ? 'utf16le' : 'latin1'
      if (encoding === 'utf16le' && bytes.length % 2) throw Error()
      if (!jsonMetadata(bytes, encoding, text => {
        for (const [id] of text.matchAll(/[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}/gi)) {
          if (selected.has(id.toLowerCase())) hits.add(id.toLowerCase())
        }
      }, depth => { if (--budget < 0 || depth > 64) throw Error() })) throw Error()
      counts.structured++
      counts[kind]++
    } catch { counts.invalid_ui++; counts.unresolved++ }
  }
  return {counts, matches: [...hits].sort()}
}
module.exports = {project, web}
if (require.main === module) {
  try {
    const ids = new Set(JSON.parse(fs.readFileSync(0, 'utf8')))
    if (process.argv[3]) {
      const {logical} = readLogical(process.argv[2], require('./physical.cjs'), Buffer.compare)
      process.stdout.write(JSON.stringify(web(logical, ids, process.argv[3] === 'session')))
    } else {
      const snapshot = readLogical(process.argv[2])
      const result = project(snapshot.logical, ids)
      result.recoveryVerified = false
      try {
        const evidence = auditLogical(snapshot)
        result.recoveryVerified = evidence.pendingRecovery === false && evidence.dataRecords === result.records
      } catch { /* Unverified schema, journals or external blob references. */ }
      process.stdout.write(JSON.stringify(result))
    }
  } catch { process.exitCode = 1 }
}
