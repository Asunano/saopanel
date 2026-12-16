// Source-level guard for the site detail 日志 tab: it lists only the sources the
// agent attributes to the site (site_id/stream), and it streams through the v1
// tail url instead of the retired hand-written /api/logs/tail path.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('site log tab keeps only the sources the agent tags with the site id', () => {
  const tab = read('src/views/site/components/LogsTab.vue')
  assert.match(tab, /sources\.value = all\.filter\(\(source\) => source\.site_id === props\.site\.id\)/)
  assert.match(tab, /source\.stream === 'error'/)
  assert.match(tab, /source\.stream === 'access'/)
})

test('site log tab streams through the v1 tail url', () => {
  const api = read('src/api/logs.ts')
  assert.match(api, /export function tailUrl\(source: string, offset = 0\): string/)
  assert.match(api, /\/api\/v1\/logs\/tail\/stream\?source=\$\{encodeURIComponent\(source\)\}&offset=\$\{offset\}/)

  const tab = read('src/views/site/components/LogsTab.vue')
  assert.match(tab, /import \{[^}]*tailUrl[^}]*\} from '\.\.\/\.\.\/\.\.\/api\/logs'/)
  assert.match(tab, /new EventSource\(tailUrl\(selected\.value, 0\)\)/)
  assert.doesNotMatch(tab, /\/api\/logs\/tail/)
})
