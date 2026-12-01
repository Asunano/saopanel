import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('every browser write path carries the double-submit header', () => {
  const api = read('src/api.ts')
  assert.match(api, /CSRF_COOKIE = 'saopanel_csrf'/)
  assert.match(api, /CSRF_HEADER = 'X-CSRF-Token'/)
  assert.match(api, /installCsrfFetch\(\)/)
  assert.match(api, /installCsrfXhr\(\)/)
  assert.match(api, /addCsrf\(headers, init\.method \?\? 'GET', path\)/)
  assert.match(api, /this\.setRequestHeader\(CSRF_HEADER, token\)/)
})

test('login and setup fetch the session cookie before their first POST', () => {
  for (const path of ['src/views/LoginView.vue', 'src/views/SetupView.vue']) {
    const view = read(path)
    assert.match(view, /ensureCsrfToken/)
    assert.match(view, /await ensureCsrfToken\(\)/)
  }
})
