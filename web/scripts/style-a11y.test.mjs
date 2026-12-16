// Global accessibility contract: keyboard focus, reduced motion, scrollbars,
// selection, helper classes and the dark-mode contrast floor. These checks
// stay on global styles/tokens so they cannot drift into page selectors.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

const css = read('src/styles.css')
const tokens = read('src/tokens.ts')
const theme = read('src/theme.ts')

let loads = 0

const dark = [
  ...css.matchAll(/body\[arco-theme='dark'\]\s*\{([\s\S]*?)\n\}/g),
].map((match) => match[1]).find((block) => block.includes('--color-text-3'))
assert.ok(dark, 'styles.css must ship a dark token override block')

function alpha(name) {
  const match = dark.match(
    new RegExp(`--${name}:\\s*rgba\\(255,\\s*255,\\s*255,\\s*([\\d.]+)\\)`),
  )
  assert.ok(match, `dark token --${name} must be an rgba() white value`)
  return Number(match[1])
}

function linear(channel) {
  const value = channel / 255
  return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
}

function luminance([r, g, b]) {
  return 0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b)
}

function contrast(a, b) {
  const [lighter, darker] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (lighter + 0.05) / (darker + 0.05)
}

function composite(fg, opacity, bg) {
  return fg.map((channel, index) => channel * opacity + bg[index] * (1 - opacity))
}

test('keyboard focus uses one 2px primary outline and pointer clicks stay quiet', () => {
  for (const selector of [
    /a\[href\]/,
    /button:not\(:disabled\)/,
    /input:not\(:disabled\)/,
    /select:not\(:disabled\)/,
    /textarea:not\(:disabled\)/,
    /\[tabindex\]/,
  ]) {
    assert.match(css, selector)
  }
  assert.match(css, /:focus-visible/)
  assert.match(css, /outline:\s*2px solid rgba\(var\(--primary-6\), 0\.9\)/)
  assert.match(css, /outline-offset:\s*2px/)
  assert.match(css, /button\.ui-button\.ui-button:focus-visible/)
  assert.match(css, /:focus:not\(\s*:focus-visible\s*\)[\s\S]*?outline:\s*none/)
})

test('reduced motion turns transitions and animations down without removing state changes', () => {
  const block = css.match(/@media \(prefers-reduced-motion: reduce\)\s*\{([\s\S]*?)\n\}/)
  assert.ok(block, 'styles.css must honour prefers-reduced-motion')
  assert.match(block[1], /animation-duration:\s*0\.01ms/)
  assert.match(block[1], /animation-iteration-count:\s*1/)
  assert.match(block[1], /transition-duration:\s*0\.01ms/)
  assert.match(block[1], /scroll-behavior:\s*auto/)
  assert.match(block[1], /:root:root body \*/)
  assert.match(block[1], /\.sider\s*\{\s*transition:\s*none/)
  assert.match(block[1], /\.route-fade-enter-from,[\s\S]*?filter:\s*none/)
})

test('the page-swap defocus is short, local and switchable off', () => {
  // 160ms is inside the 120-220ms budget; the blur is on the transitioning view
  // only, never on the shell, and the modal defocus goes through Arco's own
  // maskStyle hook instead of a stylesheet rule naming an Arco class.
  assert.match(css, /\.route-fade-enter-active,[\s\S]*?transition:[\s\S]*?filter 0\.16s ease/)
  assert.match(css, /\.route-fade-enter-active,[\s\S]*?filter:\s*blur\(0\)/)
  assert.match(css, /\.route-fade-enter-from\s*\{[\s\S]*?filter:\s*blur\(3px\)/)
  assert.match(css, /\.route-fade-leave-to\s*\{[\s\S]*?filter:\s*blur\(3px\)/)
  assert.doesNotMatch(css, /filter:\s*blur\(([4-9]|\d{2,})px\)/)

  const modal = read('src/components/ui/UiModal.vue')
  assert.match(modal, /:mask-style="maskStyle"/)
  assert.match(modal, /backdropFilter: 'blur\(4px\)'/)
  assert.match(modal, /prefers-reduced-motion: reduce/)
})

test('UiModal owns focus in behaviour only: no Arco selector, no focus rule', () => {
  const modal = read('src/components/ui/UiModal.vue')
  const focus = read('src/composables/useModalFocus.ts')
  const styles = [...modal.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map((match) => match[1]).join('\n')

  // The behaviour is script-side, in the composable: a tabindex on the dialog
  // box when nothing inside can take the focus, and a document-level Tab
  // handler that exists only while the dialog is open.
  assert.match(focus, /root\.tabIndex = -1/)
  assert.match(focus, /document\.addEventListener\('keydown', onKeydown, true\)/)
  assert.match(focus, /document\.removeEventListener\('keydown', onKeydown, true\)/)
  // The wrapper keeps none of it — it wires the composable to the modal.
  assert.doesNotMatch(modal, /tabIndex|addEventListener|querySelector/)

  // The wrapper still styles nothing for it: the global focus ring stays the
  // only one, and no rule names an Arco class.
  assert.doesNotMatch(styles, /(^|[^-\w])\.arco-[\w-]+/m)
  assert.doesNotMatch(styles, /:focus|outline|tabindex/)
})

test('UiModal names the dialog with the title Arco renders', () => {
  // role="dialog" on Arco's container without a name is an unlabelled dialog:
  // the title element has no id, so nothing points at it. useModalFocus gives
  // the title an id and the container an aria-labelledby.
  const modal = read('src/components/ui/UiModal.vue')
  const focus = read('src/composables/useModalFocus.ts')
  const template = modal.slice(modal.indexOf('<template>'))

  assert.match(modal, /role: 'dialog'/)
  assert.match(modal, /'aria-modal': 'true'/)
  // The id is Vue's own per-instance one: stable, and unique per dialog.
  assert.match(focus, /const titleId = useId\(\)/)
  assert.match(focus, /box\.querySelector<HTMLElement>\('\.arco-modal-title'\)/)
  assert.match(focus, /title\.id = titleId/)
  assert.match(focus, /root\.setAttribute\('aria-labelledby', titleId\)/)

  // A caller that names the dialog itself keeps its name.
  assert.match(
    focus,
    /root\.hasAttribute\('aria-label'\) \|\| root\.hasAttribute\('aria-labelledby'\)\)/,
  )
  // No title element at all (hide-title, a custom header), or one with no text:
  // nothing is pointed at rather than pointing at nothing.
  assert.match(focus, /title\.closest\('\.arco-modal'\) !== box \|\| !title\.textContent\?\.trim\(\)/)
  // The wrapper never hardcodes the reference: it would dangle without a title.
  assert.doesNotMatch(template, /aria-labelledby/)

  // Closing takes it away again, so the next open decides from scratch.
  assert.match(focus, /root\.getAttribute\('aria-labelledby'\) === titleId\) root\.removeAttribute\('aria-labelledby'\)/)
  assert.match(focus, /title\?\.id === titleId\) title\.removeAttribute\('id'\)/)
  assert.match(focus, /deactivate\(\)[\s\S]*?unlabelDialog\(\)/)
})

test('the canvas is an Arco token and no wrapper re-skins Arco', () => {
  // Arco paints no page background; fill-2 is its canvas colour, which is what
  // makes a bg-2 card read without a border or a shadow.
  assert.match(css, /background:\s*var\(--color-fill-2\)/)
  assert.doesNotMatch(css, /\.ui-card\.ui-card/)
  assert.doesNotMatch(css, /\.ui-table\.ui-table/)
  assert.doesNotMatch(css, /box-shadow:\s*var\(--shadow-card\)/)
})

test('selection and scrollbars are token-driven in both themes', () => {
  assert.match(css, /--selection-bg:\s*rgba\(var\(--primary-6\),\s*0\.\d+\)/)
  assert.match(dark, /--selection-bg:\s*rgba\(var\(--primary-6\),\s*0\.\d+\)/)
  assert.match(css, /::selection\s*\{[\s\S]*?background:\s*var\(--selection-bg\)/)

  assert.match(css, /scrollbar-width:\s*thin/)
  assert.match(css, /scrollbar-color:\s*var\(--color-fill-4\)\s+transparent/)
  assert.match(css, /\*::-webkit-scrollbar\s*\{[\s\S]*?width:\s*var\(--scrollbar-size\)/)
  assert.match(css, /\*::-webkit-scrollbar\s*\{[\s\S]*?height:\s*var\(--scrollbar-size\)/)
  assert.match(
    css,
    /\*::-webkit-scrollbar-thumb\s*\{[\s\S]*?background-color:\s*var\(--color-fill-4\)/,
  )
  assert.match(tokens, /SCROLLBAR = \{ size: 8, radius: 4 \}/)
  assert.match(tokens, /--scrollbar-size/)
  assert.match(tokens, /--scrollbar-radius/)
})

test('visual helpers and numeric columns are globally available', () => {
  assert.match(css, /\.visually-hidden\s*\{[\s\S]*?clip-path:\s*inset\(50%\)/)
  assert.match(css, /\.skip-link\s*\{/)
  assert.match(css, /\.skip-link:focus-visible/)
  assert.match(css, /\.tabular-nums\s*\{[\s\S]*?font-variant-numeric:\s*tabular-nums/)
  assert.match(css, /font-feature-settings:\s*'tnum' 1/)
})

test('dark small text clears AA on bg-2 and on the table hover fill', () => {
  assert.match(css, /html body\[arco-theme='dark'\]/)
  const darkBg = [35, 35, 36] // Arco dark --color-bg-2 (#232324)
  const text3 = alpha('color-text-3')
  const text4 = alpha('color-text-4')
  const hoverFill = alpha('color-fill-1')
  const hoverBg = composite([255, 255, 255], hoverFill, darkBg)

  assert.ok(text3 >= 0.55, `dark --color-text-3 alpha ${text3} is too low`)
  assert.ok(text4 >= 0.45, `dark --color-text-4 alpha ${text4} is too low`)
  assert.ok(
    contrast(composite([255, 255, 255], text3, darkBg), darkBg) >= 4.5,
    'dark --color-text-3 must reach 4.5:1 on bg-2',
  )
  assert.ok(
    contrast(composite([255, 255, 255], text3, hoverBg), hoverBg) >= 4.5,
    'dark --color-text-3 must stay readable when a table row is hovered',
  )
  assert.ok(
    contrast(composite([255, 255, 255], text4, darkBg), darkBg) >= 4.5,
    'dark --color-text-4 (placeholder/disabled) must reach 4.5:1 on bg-2',
  )

  const border = alpha('color-border')
  const border2 = alpha('color-border-2')
  assert.ok(border >= 0.24, 'dark shell border is too faint')
  assert.ok(border2 >= 0.24, 'dark card border is too faint')
  assert.ok(
    contrast(composite([255, 255, 255], border2, darkBg), darkBg) >= 2.2,
    'dark card border must stay visible against bg-2',
  )
})

test('the global a11y layer avoids important overrides and Arco selectors', () => {
  for (const source of [css, tokens, theme]) {
    assert.doesNotMatch(source, /!important/)
    assert.doesNotMatch(source, /(^|[^-\w])\.arco-[\w-]+/m)
  }
  assert.match(theme, /setAttribute\('arco-theme', 'dark'\)/)
  assert.match(theme, /localStorage\.setItem/)
})

// theme.ts touches document and localStorage and nothing else, so the real
// module runs here against two stubs. The contract under test is that <html>
// and <body> always say the same thing: Arco reads the body attribute, and the
// boot skeleton (public/boot-theme.js) reads the root one because it runs
// before <body> exists.
async function loadTheme(t) {
  const element = () => {
    const attrs = new Map()
    return {
      style: {},
      setAttribute: (name, value) => attrs.set(name, value),
      removeAttribute: (name) => attrs.delete(name),
      getAttribute: (name) => attrs.get(name) ?? null,
    }
  }
  const documentElement = element()
  const body = element()
  const metas = { 'color-scheme': element(), 'theme-color': element() }
  const store = new Map()
  globalThis.document = {
    documentElement,
    body,
    querySelector: (selector) => metas[selector.match(/name="([^"]+)"/)[1]] ?? null,
  }
  globalThis.localStorage = {
    getItem: (key) => store.get(key) ?? null,
    setItem: (key, value) => store.set(key, value),
  }
  t.after(() => {
    delete globalThis.document
    delete globalThis.localStorage
  })
  const source = read('src/theme.ts')
  // A second test calling loadTheme needs its own module instance: an
  // identical data: URL would come back from the module cache.
  loads += 1
  const { outputText } = ts.transpileModule(`// load ${loads}\n${source}`, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return { ...(await import(url)), documentElement, body, metas, store, key: source.match(/const KEY = '([^']+)'/)[1] }
}

test('theme.ts keeps <html> in step with <body>, so a reload starts on the right skeleton', async (t) => {
  const theme = await loadTheme(t)

  // Nothing stored: the light skeleton the HTML ships stays as it is.
  theme.initTheme()
  assert.equal(theme.body.getAttribute('arco-theme'), null)
  assert.equal(theme.documentElement.getAttribute('arco-theme'), null)
  assert.equal(theme.documentElement.style.colorScheme, 'light')

  theme.store.set(theme.key, 'dark')
  theme.initTheme()
  assert.equal(theme.body.getAttribute('arco-theme'), 'dark') // Arco's selector
  assert.equal(theme.documentElement.getAttribute('arco-theme'), 'dark') // the skeleton's
  assert.equal(theme.documentElement.style.colorScheme, 'dark')
  assert.equal(theme.metas['color-scheme'].getAttribute('content'), 'dark')
  assert.equal(theme.metas['theme-color'].getAttribute('content'), '#17171a')

  // A toggle moves both and records the choice; otherwise the next load would
  // paint the other skeleton first.
  assert.equal(theme.toggleTheme(), false)
  assert.equal(theme.isDark(), false)
  assert.equal(theme.body.getAttribute('arco-theme'), null)
  assert.equal(theme.documentElement.getAttribute('arco-theme'), null)
  assert.equal(theme.documentElement.style.colorScheme, 'light')
  assert.equal(theme.metas['theme-color'].getAttribute('content'), '#ffffff')
  assert.equal(theme.store.get(theme.key), 'light')

  assert.equal(theme.toggleTheme(), true)
  assert.equal(theme.body.getAttribute('arco-theme'), 'dark')
  assert.equal(theme.documentElement.getAttribute('arco-theme'), 'dark')
  assert.equal(theme.store.get(theme.key), 'dark')
})
