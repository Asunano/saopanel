// The boot path must not depend on the first navigation resolving. These
// structural checks lock the contract: the skeleton is an overlay outside the
// Vue mount point, main mounts immediately, and the router bounds every
// bootstrap await with one deadline.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('boot skeleton is an overlay outside the Vue mount point', () => {
  const html = read('index.html')
  const bootAt = html.indexOf('id="boot"')
  const appAt = html.indexOf('id="app"')
  assert.ok(bootAt >= 0, 'index.html must render the static boot skeleton')
  assert.ok(appAt > bootAt, '#app must come after #boot, never contain it')
  assert.match(html, /\.boot \{[\s\S]*?position: fixed;/)
  assert.match(html, /\.boot\.is-leaving/)
  assert.match(html, /<noscript>/)
})

test('main mounts immediately and keeps a hard, actionable error state', () => {
  const main = read('src/main.ts')
  assert.match(main, /const app = createApp\(App\)\.use\(router\)/)
  assert.match(main, /app\.mount\('#app'\)/)
  assert.doesNotMatch(main, /isReady\(\)[\s\S]{0,160}?\.then\(\(\) => app\.mount/)
  assert.match(main, /BOOT_ERROR_AFTER_MS/)
  assert.match(main, /router\.isReady\(\)\.then\(dismissBoot, showBootError\)/)
  assert.match(main, /#boot-retry/)
  assert.match(main, /href="\/login"/)
})

test('bootstrap awaits share one deadline and do not retry a hung call', () => {
  const router = read('src/router.ts')
  assert.match(router, /function remainingBudget\(\)/)
  assert.match(router, /sessionTried/)
  assert.match(router, /modulesTried/)
  assert.match(router, /promise\.then\(finish, \(\) => finish\(undefined\)\)/)
  assert.match(router, /promise\.catch\(\(\) => undefined\)/)
  // A redirect must reuse the remaining budget rather than starting over.
  assert.match(router, /if \(bootstrapped\) return BOOTSTRAP_TIMEOUT_MS/)
})

test('session and module loaders reject stale late responses', () => {
  const state = read('src/state.ts')
  assert.match(state, /sessionGeneration/)
  assert.match(state, /if \(generation !== sessionGeneration\) return/)
  assert.match(state, /if \(generation !== modulesGeneration\) return/)
  assert.match(state, /sessionGeneration \+= 1/)
})
