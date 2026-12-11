// Synthetic fixture from tests/test_office_leveldb.py at c49ac73194ff257a3a22b299c7a2eca87e51e0af.
'use strict'
const path = require('node:path')
const runtime = require('node:module').createRequire(path.join(process.env.LARJ_LEVELDB_RUNTIME, 'package.json'))
const { ClassicLevel } = runtime('classic-level')
const h = require('../assets/office_drafts.cjs')
const prefix = Buffer.from('_file://\0')
const key = name => Buffer.concat([prefix, h.encodeString(name)])
const raw = h.encodeString(JSON.stringify({
  'chat-1:child-1': { text: 'PRIVATE_OFFICE_DRAFT_SENTINEL 中文😀' },
  'chat-2:child-2': { text: 'KEEP 私密😀', n: 123 }
}))
const db = new ClassicLevel(process.argv[2], { keyEncoding: 'buffer', valueEncoding: 'buffer', compression: true })
async function seed () {
  await db.open()
  await db.batch([
    { type: 'put', key: Buffer.from('VERSION'), value: Buffer.from('1') },
    { type: 'put', key: key('agent-drafts-global'), value: raw },
    { type: 'put', key: key('agent-input-history'), value: h.encodeString('["PRESERVE_HISTORY"]') },
    { type: 'put', key: key('opaque-auth'), value: Buffer.from('PRESERVE_CREDENTIAL') },
    { type: 'put', key: Buffer.from('META:file://'), value: Buffer.concat([Buffer.from([8]), h.varint(13000000000000000n), Buffer.from([16]), h.varint(BigInt(raw.length + 1000))]) }
  ], { sync: true })
  await db.compactRange(Buffer.from(''), Buffer.from([255]), { keyEncoding: 'buffer' })
  await db.close()
}
seed().catch(error => { console.error(error.code || 'fixture_error'); process.exitCode = 1 })
