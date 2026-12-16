import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('terminal page reads ?path and asks the host ticket for that cwd', () => {
  const view = read('src/views/terminal/index.vue')
  assert.match(view, /useRoute\(\)/)
  assert.match(view, /route\.query\.path/)
  // Node and local host tickets both carry the directory; SSH keeps its login dir.
  assert.match(view, /JSON\.stringify\(\{ cwd \}\)/)
  assert.match(view, /api\.terminalSession\(cwd\)/)
  // The opened frame's resolved directory must be visible to the operator.
  assert.match(view, /opened\.cwd/)
  assert.match(view, /起始目录/)
})

test('terminal ticket API sends cwd only when the page supplied one', () => {
  const api = read('src/api.ts')
  assert.match(api, /terminalSession: async \(cwd\?: string\)/)
  assert.match(api, /JSON\.stringify\(\{ cwd: path \}\)/)
  assert.match(api, /\{ method: 'POST', \.\.\.\(path \?/)
})

test('session adapter carries cwd into the opened meta line', () => {
  const session = read('src/views/terminal/session.ts')
  assert.match(session, /cwd\?: string/)
  assert.match(session, /cwd: frame\.cwd \?\? ''/)
  assert.match(session, /o\.cwd && !o\.target/)
})
