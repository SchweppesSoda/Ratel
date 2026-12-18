'use strict'
// Selective projection of Blink's plain structured-clone subset. Do not pass
// untrusted data to v8.deserialize or turn message bodies into JS strings.
const {cursor} = require('./idb_keys.cjs')
const {snappy} = require('./physical.cjs').indexedDB()
const refs = new Set(['nativeId', 'nativeThreadId', 'threadId', 'sessionId', 'sdkSessionId',
  'fromSdkSessionId', 'providerSessionId', 'nativeHandle', 'thread_id', 'session_id', 'sdk_session_id',
  'native_thread_id', 'native_session_id', 'nativeSessionId', 'codex_thread_id', 'codexThreadId',
  'provider_session_id', 'nativeThreadRef', 'providerThreadRef',
  'parentThreadId', 'sourceThreadId', 'targetThreadId'])
const privateFields = new Set(['message', 'messages', 'text', 'content', 'prompt', 'transcript',
  'body', 'description', 'title', 'draft', 'attachments'])
const maps = new Set(['threadsById', 'sessionsById', 'threadLocations', 'threadBindings',
  'draftsByThreadKey', 'draftThreadsByThreadKey', 'terminalUiStateByThreadKey', 'byThreadKey',
  'threadPanelVisibilityByThreadKey', 'branchBaseRefByThreadKey', 'threadLastVisitedAtById',
  'threadChangedFilesExpandedById'])
const embedded = new Set(['payload', 'payloadJson', 'resumeCursor', 'runtimePayload'])
const nullableLinks = new Set(['parentThreadId', 'sourceThreadId', 'targetThreadId', 'providerThreadRef'])
function child (parent, key, active, tool, visit) {
  if (!active || privateFields.has(key)) return [key, false, false]
  if (maps.has(parent)) visit(key)
  tool ||= key === 'toolCalls' || key === 'toolCall'
  const field = parent === 'nativeHandle' && key === 'id' ? 'nativeId' : key
  return [field, tool || (key !== 'input' && key !== 'output'), tool]
}
function validate (field, keys) {
  if (field === 'nativeHandle') check(keys.has('id') !== keys.has('nativeId'))
  if (field === 'nativeThreadRef' || field === 'providerThreadRef') check(keys.has('nativeId') && !keys.has('id'))
}
function bad () { throw Error('unsupported_idb_value') }
function check (ok) { if (!ok) bad() }

// Inspect structure in-place. Only keys and allowlisted identifiers are
// materialized. Strings under conversation fields are skipped even when
// they contain JSON or a field name resembling a native reference.
function jsonMetadata (bytes, encoding, visit, step, layer = 0, inTool = false) {
  check(layer <= 4)
  const width = encoding === 'utf16le' ? 2 : 1
  let at = 0
  const peek = () => at >= bytes.length ? -1 : width === 1 ? bytes[at] : bytes.readUInt16LE(at)
  const next = () => { const c = peek(); at += width; return c }
  function space () { while ([9, 10, 13, 32].includes(peek())) at += width }
  function string (limit) {
    const start = at
    check(next() === 34)
    for (;;) {
      const c = next()
      if (c === 34) break
      check(c >= 32)
      if (c === 92) {
        const esc = next()
        if (esc === 117) {
          for (let i = 0; i < 4; i++) check(/[a-f0-9]/i.test(String.fromCharCode(next())))
        } else check([34, 47, 92, 98, 102, 110, 114, 116].includes(esc))
      }
    }
    if (!limit) return
    check(at - start <= limit * width)
    return JSON.parse(bytes.toString(encoding, start, at))
  }
  function value (depth, field, active, tool) {
    step(depth)
    space()
    const c = peek()
    // Allow an explicit null on optional links, but keep checking siblings.
    const ref = active && refs.has(field) && !(c === 110 && nullableLinks.has(field))
    const threadRef = field === 'nativeThreadRef' || field === 'providerThreadRef'
    if (ref) check(c === 34 || (c === 123 && (field === 'nativeHandle' || threadRef)))
    if (c === 34) {
      check(!ref || !threadRef)
      const start = at
      const s = string(ref ? 65536 : 0)
      if (ref) visit(s)
      else if (active && (depth === 0 || embedded.has(field))) {
        // Unescape into code units without converting a nested document
        // (possibly containing private strings) into a JavaScript string.
        const end = at
        check(end - start <= 1 << 20)
        const raw = Buffer.alloc((end - start) * 2)
        at = start + width
        let n = 0
        while (at < end - width) {
          let ch = next()
          check(encoding !== 'utf8' || ch < 128)
          if (ch === 92) {
            const esc = next()
            if (esc === 117) {
              ch = parseInt(bytes.toString(encoding, at, at + 4 * width), 16)
              at += 4 * width
            } else ch = ({98: 8, 102: 12, 110: 10, 114: 13, 116: 9})[esc] ?? esc
          }
          raw.writeUInt16LE(ch, n); n += 2
        }
        at = end
        check(jsonMetadata(raw.subarray(0, n), 'utf16le', visit, step, layer + 1, tool))
      }
      return
    }
    if (c === 123 || c === 91) {
      const obj = c === 123, end = obj ? 125 : 93, keys = new Set()
      next(); space()
      if (peek() === end) { if (ref) validate(field, keys); next(); return }
      for (;;) {
        let key = ''
        if (obj) {
          key = string(1024)
          check(!keys.has(key))
          keys.add(key)
          space(); check(next() === 58)
        }
        value(depth + 1, ...child(field, key, active, tool, visit))
        space()
        const delimiter = next()
        if (delimiter === end) { if (ref) validate(field, keys); return }
        check(delimiter === 44)
        space()
      }
    }
    const start = at
    while (peek() > 32 && ![44, 93, 125].includes(peek())) at += width
    check(at > start && at - start <= 128 * width)
    check(/^(?:true|false|null|-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?)$/.test(bytes.toString(encoding, start, at)))
  }
  space()
  if (peek() !== 123 && peek() !== 91 && peek() !== 34) return false
  value(0, '', true, inTool)
  space(); check(at === bytes.length)
  return true
}

function metadata (raw, visit, budget, context = {}) {
  const header = cursor(raw)
  check(header.vi() > 0n)
  let data = raw.subarray(raw.length - header.remaining())
  // Authentication records permit a fixed envelope/trailer check only.
  // Do not decompress or enter V8 even on a malformed or newer generation.
  if (context.cloudKey && data[1] !== 21) bad()
  if (data[0] === 255 && data[1] === 17 && data[2] === 2) {
    const packed = data.subarray(3)
    check(cursor(packed).vi() <= BigInt(budget.bytes))
    data = snappy(packed)
    budget.compressed++
  }
  budget.bytes -= data.length
  check(budget.bytes >= 0)
  // Blink 21, no trailer/host objects, V8 16.
  check(data.length >= 18 && data[0] === 255 && data[1] === 21 && data[2] === 254 &&
    data[15] === 255 && data[16] === 16)
  if (!data.subarray(3, 15).every(b => !b)) {
    budget.trailers++
    // Require the exact trailer extent, one required interface, and a
    // top-level host object tag. Never deserialize or inspect key material.
    const end = data.length - 6
    if (context.cloudKey && end > 19 && data.readBigUInt64BE(3) === BigInt(end) &&
        data.readUInt32BE(11) === 6 &&
        data.subarray(end).equals(Buffer.of(160, 0, 0, 0, 1, 75))) {
      context.cryptoTrailer = true
      context.cryptoEnvelope = data[17] === 92 && data[18] === 75
      context.wrapped = data[17] === 111
    }
    bad()
  }
  if (context.cloudKey) bad()
  const c = cursor(data.subarray(17))
  let opaqueString = false
  function step (depth) { check(depth <= 64 && --budget.items >= 0) }
  function tag () {
    const b = c.take(1)[0]
    return b === 0 ? c.take(1)[0] : b
  }
  function string (type) {
    check(type === 34 || type === 99 || type === 83)
    const bytes = c.take(Number(c.vi()))
    check(type !== 99 || bytes.length % 2 === 0)
    return [bytes, type === 34 ? 'latin1' : type === 99 ? 'utf16le' : 'utf8']
  }
  function value (depth, field, active, tool) {
    step(depth)
    const type = tag()
    if (type === 48 && nullableLinks.has(field)) {
      if (active) context.nullLink = true
      return
    }
    const ref = active && refs.has(field)
    const threadRef = field === 'nativeThreadRef' || field === 'providerThreadRef'
    if (ref) check(([34, 83, 99].includes(type) && !threadRef) ||
      (type === 111 && (field === 'nativeHandle' || threadRef)))
    if (type === 111) { // plain object
      const keys = new Set()
      for (;;) {
        const k = tag()
        if (k === 123) break
        const [bytes, encoding] = string(k)
        check(bytes.length <= 2048)
        const key = bytes.toString(encoding)
        check(!keys.has(key))
        keys.add(key)
        value(depth + 1, ...child(field, key, active, tool, visit))
      }
      if (ref) validate(field, keys)
      check(c.vi() === BigInt(keys.size))
    } else if (type === 65) { // dense array with no named properties
      const n = Number(c.vi())
      check(n <= budget.items)
      for (let i = 0; i < n; i++) value(depth + 1, '', active, tool)
      check(tag() === 36 && c.vi() === 0n && c.vi() === BigInt(n))
    } else if ([34, 83, 99].includes(type)) {
      const [bytes, encoding] = string(type)
      if (!active) return
      if (depth === 0 && context.bundleHash) {
        const digest = require('node:crypto').createHash('sha256')
        digest.update(bytes.toString(encoding), 'utf8')
        context.bundleVerified = digest.digest('hex') === context.bundleHash
        opaqueString = true
        return
      }
      if (refs.has(field)) {
        check(bytes.length <= 65536)
        visit(bytes.toString(encoding))
      } else if (depth === 0 || embedded.has(field)) {
        if (!jsonMetadata(bytes, encoding, visit, step, 0, tool)) opaqueString = true
      }
    } else if (type === 73 || type === 85) check(c.vi() <= 0xffffffffn)
    else if (type === 78) check(Number.isFinite(c.take(8).readDoubleLE()))
    else check([48, 84, 70, 95].includes(type))
  }
  value(0, '', true)
  check(c.end())
  return !opaqueString
}
module.exports = {metadata, jsonMetadata}
