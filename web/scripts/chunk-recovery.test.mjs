// A tab kept open across a panel deployment still holds the old chunk graph;
// its next lazy page import 404s and Vue's async component renders nothing.
// These checks pin the recovery contract: recognize the rejection, reload once
// per guard window, and show an actionable state instead of an empty page.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

const { isChunkLoadError, recoverChunkError } = await import('../src/chunkRecovery.ts')

test('recognizes the browser-specific dynamic import failures and nothing else', () => {
  assert.equal(isChunkLoadError(new TypeError('Failed to fetch dynamically imported module: https://x/a.js')), true)
  assert.equal(isChunkLoadError(new TypeError('error loading dynamically imported module: https://x/a.js')), true)
  assert.equal(isChunkLoadError(new TypeError('Importing a module script failed.')), true)
  assert.equal(isChunkLoadError(new Error('Unable to preload CSS for /assets/a.css')), true)
  assert.equal(isChunkLoadError(new Error('Loading chunk 12 failed.')), true)
  assert.equal(isChunkLoadError(new Error('request failed')), false)
  assert.equal(isChunkLoadError(null), false)
})

test('the guarded reload fires once and respects an earlier attempt', () => {
  const store = new Map()
  let reloads = 0
  globalThis.window = {
    sessionStorage: {
      getItem: (key) => (store.has(key) ? store.get(key) : null),
      setItem: (key, value) => store.set(key, value),
    },
    location: { reload: () => { reloads += 1 } },
  }

  // A reload that already happened inside the guard window stays put so a
  // persistently broken asset cannot start an infinite reload loop.
  store.set('saopanel.chunk-reload-at', String(Date.now()))
  assert.equal(recoverChunkError(), false)
  assert.equal(reloads, 0)

  store.delete('saopanel.chunk-reload-at')
  assert.equal(recoverChunkError(), true)
  assert.equal(reloads, 1)
  // The same failed import reports through both Vite's preload event and the
  // router/component error hook; that must not schedule a second reload.
  assert.equal(recoverChunkError(), true)
  assert.equal(reloads, 1)
  delete globalThis.window
})

test('ModuleView turns a failed lazy page into a recovery state, not blank space', () => {
  const view = read('src/views/ModuleView.vue')
  assert.match(view, /import \{ isChunkLoadError, recoverChunkError \} from '\.\.\/chunkRecovery'/)
  assert.match(view, /onErrorCaptured\(\(error\) => \{/)
  assert.match(view, /if \(!isChunkLoadError\(error\)\) return/)
  assert.match(view, /pageError\.value = /)
  assert.match(view, /recoverChunkError\(\)/)
  assert.match(view, /<PageShell v-if="pageError">/)
  assert.match(view, /页面资源未能加载/)
  assert.match(view, /@click="reloadPage"/)
  assert.match(view, /window\.location\.reload\(\)/)
  // The page branches keep their existing v-else-if chain after the error
  // state, and navigating to another module clears the old failure.
  assert.match(view, /<MonitorView v-else-if="current\?\.component === 'monitor'" \/>/)
  assert.match(view, /watch\(\s*\(\) => route\.path,/)
})

test('main wires Vite preload failures and route chunk failures to the same recovery', () => {
  const main = read('src/main.ts')
  assert.match(main, /installChunkRecovery\(\)/)
  assert.match(main, /router\.onError\(\(error\) => \{/)
  assert.match(main, /if \(!isChunkLoadError\(error\)\) return/)
  assert.match(main, /if \(recoverChunkError\(\)\) return/)
  assert.match(main, /toast\.error\(/)
  const recovery = read('src/chunkRecovery.ts')
  assert.match(recovery, /addEventListener\('vite:preloadError'/)
  assert.match(recovery, /RELOAD_WINDOW_MS = 15_000/)
  assert.match(recovery, /window\.location\.reload\(\)/)
})
