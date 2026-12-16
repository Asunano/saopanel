// P8-4b2b node entry mode: relay is an independent Host/subdomain entry, direct
// opens the secondary panel's URL. Structural checks only; validation and the
// 403/409 gates are covered by the Go handler tests.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the typed client exposes entry_mode, relay_host, public_url and the PUT endpoint', () => {
  const api = read('src/api.ts')
  assert.match(api, /entry_mode\?: 'relay' \| 'direct'/)
  assert.match(api, /relay_host\?: string/)
  assert.match(api, /public_url\?: string/)
  assert.match(api, /setNodeEntryMode/)
  assert.match(api, /\/entry-mode`/)
  assert.match(api, /method: 'PUT'/)
})
