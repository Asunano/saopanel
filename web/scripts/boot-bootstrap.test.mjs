// The boot path must not depend on the first navigation resolving. These
// structural checks lock the contract: the skeleton is an overlay outside the
// Vue mount point, main mounts immediately, and the router bounds every
// bootstrap await with one deadline.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import vm from 'node:vm'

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

// --- First frame -----------------------------------------------------------
// The skeleton ships light and src/theme.ts only runs once the bundle has
// loaded — after the first paint. public/boot-theme.js is what makes a dark
// session's first frame dark, and the panel's CSP (script-src 'self') is why
// it is a file rather than an inline script. The real file runs below in a
// bare context that has no <body> in it, so what is pinned is behaviour and
// not the text of the file.
function bootWith(stored, { storageThrows = false } = {}) {
  const element = () => {
    const attrs = new Map()
    return {
      style: {},
      setAttribute: (name, value) => attrs.set(name, value),
      attribute: (name) => attrs.get(name) ?? null,
      has: (name) => attrs.has(name),
    }
  }
  const documentElement = element()
  const metas = { 'color-scheme': element(), 'theme-color': element() }
  const asked = []
  vm.runInNewContext(read('public/boot-theme.js'), {
    window: {
      localStorage: {
        getItem: (key) => {
          if (storageThrows) throw new Error('storage is disabled')
          asked.push(key)
          return stored
        },
      },
    },
    document: {
      documentElement,
      querySelector: (selector) => metas[selector.match(/name="([^"]+)"/)[1]] ?? null,
    },
  })
  return { documentElement, metas, asked }
}

test('a dark session paints its first frame dark, from an external blocking script', () => {
  const html = read('index.html')
  const head = html.slice(0, html.indexOf('<body>'))

  // script-src 'self': every script is a file. The theme one is a classic
  // blocking script — no defer, no async, no type=module — in <head>, after
  // the two <meta> tags it updates and before the skeleton it colours.
  const scripts = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/g)]
  for (const [, , inline] of scripts) {
    assert.equal(inline.trim(), '', "no inline script may ship under script-src 'self'")
  }
  const boot = scripts.find(([, attrs]) => attrs.includes('/boot-theme.js'))
  assert.ok(boot, 'index.html must load /boot-theme.js')
  assert.match(boot[1], /^ src="\/boot-theme\.js"$/)
  assert.ok(head.includes('/boot-theme.js'))
  assert.ok(head.indexOf('name="theme-color"') < head.indexOf('/boot-theme.js'))

  // The skeleton answers to <html>, the only element that exists that early.
  assert.match(
    html,
    /html\[arco-theme='dark'\] \.boot \{[^}]*background: #17171a;[^}]*color: #e5e6eb;/,
  )
  assert.match(html, /html\[arco-theme='dark'\] \.boot-bar \{[^}]*background: #2a2a2b;/)
  assert.match(html, /html\[arco-theme='dark'\] \.boot-bar span \{[^}]*background: #3c7eff;/)

  // Dark: the root and both metas, under theme.ts's own key and colour.
  const theme = read('src/theme.ts')
  const dark = bootWith('dark')
  assert.deepEqual(dark.asked, [theme.match(/const KEY = '([^']+)'/)[1]])
  assert.equal(dark.documentElement.attribute('arco-theme'), 'dark')
  assert.equal(dark.documentElement.style.colorScheme, 'dark')
  assert.equal(dark.metas['color-scheme'].attribute('content'), 'dark')
  assert.equal(dark.metas['theme-color'].attribute('content'), '#17171a')
  assert.match(theme, /dark \? '#17171a' : '#ffffff'/)

  // Light, or no stored answer, leaves the shipped light skeleton alone.
  for (const stored of ['light', null]) {
    const light = bootWith(stored)
    assert.equal(light.documentElement.has('arco-theme'), false)
    assert.equal(light.documentElement.style.colorScheme, undefined)
    assert.equal(light.metas['color-scheme'].has('content'), false)
    assert.equal(light.metas['theme-color'].has('content'), false)
  }

  // Storage that throws (private mode, blocked cookies) is not a boot failure.
  const blocked = bootWith('dark', { storageThrows: true })
  assert.equal(blocked.documentElement.has('arco-theme'), false)
})
