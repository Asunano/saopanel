// Global accessibility contract: keyboard focus, reduced motion, scrollbars,
// selection, helper classes and the dark-mode contrast floor. These checks
// stay on global styles/tokens so they cannot drift into page selectors.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

const css = read('src/styles.css')
const tokens = read('src/tokens.ts')
const theme = read('src/theme.ts')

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
  assert.match(block[1], /\.ui-card-hover:hover\s*\{[\s\S]*?transform:\s*none/)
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
