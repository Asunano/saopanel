#!/usr/bin/env node
// lint-web — the rules that keep the panel on one component library and one
// rhythm. No dependencies: it reads files, matches, and prints file:line.
//
// Nine rules, plus one guard the others imply but do not spell out: only
// components/ui may name Arco directly, because that folder is the entire point
// of the wrapper layer.
//
// Rule 9 is the stand-in for `strictTemplates`, which this project cannot turn
// on: the wrapper layer forwards Arco's props through `$attrs`, and Vue's SFC
// compiler cannot turn Arco's prop types into runtime props, so a wrapper that
// declares them breaks `vite build`. The rule reads the prop names out of Arco's
// own `.d.ts` instead, which catches the same class of bug — a mistyped or
// misplaced prop that is silently dropped at runtime.
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { buildResolver, checkTemplateProps } from './lib/arco-props.mjs'

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..')
const SRC = join(ROOT, 'src')
const UI_DIR = join(SRC, 'components', 'ui')
const allowedProps = buildResolver({
  arcoDir: join(ROOT, 'node_modules', '@arco-design', 'web-vue', 'es'),
  uiDir: UI_DIR,
})

// Tokens are the single source of truth, so the linter reads them from
// tokens.ts instead of keeping a second copy that could drift.
const tokens = readFileSync(join(SRC, 'tokens.ts'), 'utf8')
const SPACE = numbers(tokens, /export const SPACE = \[([^\]]+)\]/)
const FONT = numbers(tokens, /export const FONT = \{([^}]+)\}/)

function numbers(text, pattern) {
  const match = text.match(pattern)
  if (!match) throw new Error(`lint-web: cannot read a token list from tokens.ts (${pattern})`)
  return new Set([...match[1].matchAll(/(\d+)/g)].map((m) => Number(m[1])))
}

function walk(dir) {
  const out = []
  for (const entry of readdirSync(dir)) {
    const path = join(dir, entry)
    if (statSync(path).isDirectory()) out.push(...walk(path))
    else out.push(path)
  }
  return out
}

const violations = []
// Geometry is collected first and judged after every file is read: a value is a
// mistake only when it repeats, which one file cannot know.
const geometry = []

function report(file, line, rule, message) {
  violations.push({ file: relative(ROOT, file), line, rule, message })
}

function lineOf(text, index) {
  let line = 1
  for (let i = 0; i < index && i < text.length; i += 1) if (text[i] === '\n') line += 1
  return line
}

// blank keeps newlines so indices and line numbers survive the replacement.
const blank = (text) => text.replace(/[^\n]/g, ' ')

// styleBlocks returns the CSS text of a .vue file's <style> blocks (comments
// blanked) as one string per block, with the offset each block starts at.
function styleBlocks(text) {
  const blocks = []
  const open = /<style[^>]*>/g
  let match
  while ((match = open.exec(text)) !== null) {
    const start = match.index + match[0].length
    const end = text.indexOf('</style>', start)
    if (end < 0) break
    const raw = text.slice(start, end)
    blocks.push({ start, css: blankComments(raw) })
  }
  return blocks
}

function blankComments(css) {
  return css.replace(/\/\*[\s\S]*?\*\//g, blank)
}

function scriptBlock(text) {
  const match = text.match(/<script[^>]*>([\s\S]*?)<\/script>/)
  if (!match) return null
  return { text: match[1], line: lineOf(text, match.index) }
}

const files = walk(SRC)
const SPACING_PROP = /^(padding|margin)(-(top|right|bottom|left))?$|^gap$|^(row|column)-gap$/
const GEOMETRY_PROP = /^(width|height|min-width|min-height|max-width|max-height|flex|flex-basis)$/

for (const file of files) {
  const text = readFileSync(file, 'utf8')
  const isVue = file.endsWith('.vue')
  const isCSS = file.endsWith('.css')
  const inUI = file.startsWith(UI_DIR)
  const inViews = file.includes(`${join('src', 'views')}`)
  // The native-Arco comparison page is deliberately outside the wrapper layer:
  // it must show a-* tags, inline geometry and the library's own class names.
  // It stays isolated at /design/arco; every production view remains covered.
  const nativePreview = file.endsWith('ArcoPreview.vue')

  // 1 — no residue of the previous library anywhere.
  const naive = /naive-ui/.exec(text)
  if (naive) report(file, lineOf(text, naive.index), 'naive-ui', 'leftover Naive UI reference')

  // 2 — no theme override objects; the theme is Arco's default, unmodified.
  const override = /themeOverrides/.exec(text)
  if (override) report(file, lineOf(text, override.index), 'themeOverrides', 'theme overrides are forbidden')

  // 3 — no stylesheet may target an Arco class.
  const arcoSelector = /(^|[^-\w])\.arco-[\w-]+/g
  const styles = isVue ? styleBlocks(text) : isCSS ? [{ start: 0, css: blankComments(text) }] : []
  for (const block of styles) {
    if (nativePreview) break
    for (const match of block.css.matchAll(arcoSelector)) {
      report(
        file,
        lineOf(text, block.start + match.index),
        'arco-selector',
        `style targets ${match[0].trim()} — Arco's own CSS owns that class`,
      )
    }
  }

  // 4 — no inline style in a view unless the line admits it is layout-only.
  if (isVue && inViews && !nativePreview) {
    for (const match of text.matchAll(/\sstyle="/g)) {
      const line = lineOf(text, match.index)
      const source = text.split('\n')[line - 1] ?? ''
      if (!source.includes('layout-only')) {
        report(file, line, 'inline-style', 'inline style in a view (add a layout-only comment only for geometry)')
      }
    }
  }

  // 5 — !important is how a default theme stops being one.
  const important = /!important/.exec(text)
  if (important) report(file, lineOf(text, important.index), 'important', '!important is forbidden')

  // 6 — spacing and font sizes come from tokens.ts, nowhere else. Declarations
  // are matched after a block or statement boundary so a one-line rule is held
  // to the same budget as a formatted one.
  //
  // The same loop holds two closed sets to their tokens: a radius is 2/4/8/pill
  // (a literal 6px used to exist and made a fifth corner), and a font family is
  // the system sans, the system mono, or `inherit` — never a literal stack, so
  // no page can quietly reintroduce a webfont the panel does not ship.
  for (const block of styles) {
    if (nativePreview) break
    for (const decl of block.css.matchAll(/(?:^|[{;])\s*([a-z-]+)\s*:\s*([^;}]+)/g)) {
      const [, prop, value] = decl
      // decl.index sits on the ; or { before the property, so every report in
      // this loop would point one line early. Anchor on the property name instead.
      const declLine = lineOf(text, block.start + decl.index + decl[0].indexOf(prop))
      if (prop === 'border-radius') {
        for (const part of value.split(/\s+/).filter(Boolean)) {
          if (part === '0' || part === 'inherit') continue
          if (/^var\(--(border-radius-[a-z]+|scrollbar-radius)\)$/.test(part)) continue
          report(
            file,
            declLine,
            'off-token',
            `border-radius: ${part} is not a token (allowed: --border-radius-small/medium/large/round/circle, --scrollbar-radius, 0)`,
          )
        }
        continue
      }
      if (prop === 'font-family') {
        const ok = /^var\(--font-(sans|mono)\)$/.test(value.trim()) || value.trim() === 'inherit'
        if (!ok) {
          report(
            file,
            declLine,
            'off-token',
            'font-family must be var(--font-sans), var(--font-mono) or inherit — the panel ships no webfont',
          )
        }
        continue
      }
      if (prop === 'z-index') {
        if (value.trim() !== 'auto' && !/^var\(--z-[a-z-]+\)$/.test(value.trim())) {
          report(
            file,
            declLine,
            'off-token',
            `z-index: ${value.trim()} — pick a rung of the --z-* ladder in tokens.ts`,
          )
        }
        continue
      }
      if (prop === 'box-shadow') {
        const v = value.trim()
        // `inset` shadows are state markers (tab underline, modal nav), not
        // elevation, and `none` clears an inherited rung.
        const ok = v === 'none' || v.startsWith('inset') || /^var\(--shadow-[a-z-]+\)$/.test(v)
        if (!ok) {
          report(
            file,
            declLine,
            'off-token',
            'box-shadow must be none, an inset marker, or a var(--shadow-*) rung',
          )
        }
        continue
      }
      if (GEOMETRY_PROP.test(prop)) {
        // A flex basis carries the same decision as a width, so the repetition
        // count is shared: a value that repeats is a size, not a taste.
        for (const px of value.matchAll(/(\d+)px/g)) {
          const size = Number(px[1])
          if (size <= 2) continue
          geometry.push({ file, line: declLine, prop, value: size })
        }
        continue
      }
      if (!SPACING_PROP.test(prop) && prop !== 'font-size') continue
      const allowed = prop === 'font-size' ? FONT : SPACE
      for (const px of value.matchAll(/(\d+(?:\.\d+)?)px/g)) {
        const size = Number(px[1])
        if (size === 0 || allowed.has(size)) continue
        report(
          file,
          declLine,
          'off-token',
          `${prop}: ${size}px is not a token (allowed: ${[...allowed].join('/')})`,
        )
      }
    }
  }

  // 7 — a page that needs 400 lines is two pages; a script over 200 is a
  // component that has not been split.
  if (isVue) {
    const lines = text.split('\n').length
    if (lines > 400 && !nativePreview) report(file, 1, 'size', `${lines} lines — over the 400-line budget`)
    const script = scriptBlock(text)
    if (script) {
      const scriptLines = script.text.split('\n').length - 2
      if (scriptLines > 200) {
        report(file, script.line, 'size', `script is ${scriptLines} lines — over the 200-line budget`)
      }
    }
  }

  // 8 — Arco is named only in components/ui; everything else goes through it.
  // "Named" includes template tags: a-tab-pane stays in DetailPage because a
  // wrapper would hide the component name Tabs matches on, and that exception
  // must not leak into views/ as a hand-written Arco tag.
  if (!inUI && !nativePreview) {
    const direct = /from\s+['"]@arco-design\/web-vue[^'"]*['"]/.exec(text)
    if (direct) {
      report(file, lineOf(text, direct.index), 'arco-import', 'import Arco through components/ui instead')
    }
    const tag = /<a-[a-z][\w-]*[\s/>]/.exec(text)
    if (tag) {
      report(file, lineOf(text, tag.index), 'arco-tag', `Arco tag ${tag[0].trim()} outside components/ui`)
    }
  }

  // 9 — every attribute written on a Ui*/a-* tag has to be a prop that
  // component really declares. The names come from Arco's own .d.ts, so this
  // fails on `typ="primary"`, on `min="1"` where only `input-attrs` reaches the
  // control, and on `status` where the prop is `error`.
  if (isVue) {
    for (const hit of checkTemplateProps(text, allowedProps, lineOf)) {
      report(file, hit.line, 'unknown-prop', hit.message)
    }
  }
}

// A geometry literal is fine once or twice; the third time it is a decision
// that belongs in tokens.ts, because that is the point where two pages start
// drifting apart by four pixels.
const seen = new Map()
const SPACE_SET = new Set(SPACE)
for (const item of geometry) seen.set(item.value, (seen.get(item.value) ?? 0) + 1)
for (const item of geometry) {
  // 1px and 2px are hairlines and focus rings, not layout decisions.
  if (item.value <= 2) continue
  if ((seen.get(item.value) ?? 0) < 3) continue
  const hint = SPACE_SET.has(item.value) ? `var(--sp-${item.value})` : `var(--size-${item.value})`
  report(
    item.file,
    item.line,
    'off-token',
    `${item.prop}: ${item.value}px repeats ${seen.get(item.value)} times — use ${hint} or an existing token`,
  )
}

// A dependency that survives in package.json is worse than an import that does
// not, because nothing in src would ever show it again.
const pkg = JSON.parse(readFileSync(join(ROOT, 'package.json'), 'utf8'))
for (const name of ['naive-ui']) {
  if (pkg.dependencies?.[name] || pkg.devDependencies?.[name]) {
    report(join(ROOT, 'package.json'), 1, 'naive-ui', `dependency ${name} is still declared`)
  }
}

violations.sort((a, b) => (a.file === b.file ? a.line - b.line : a.file.localeCompare(b.file)))

for (const v of violations) console.log(`${v.file}:${v.line}: ${v.message} [${v.rule}]`)
console.log(`lint-web: ${violations.length} violation(s)`)
process.exit(violations.length === 0 ? 0 : 1)
