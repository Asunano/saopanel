// The template-prop check behind lint-web's `unknown-prop` rule.
//
// It exists because `strictTemplates` cannot be turned on in this project: the
// wrapper layer forwards Arco's props through `$attrs`, and Vue's SFC compiler
// cannot turn Arco's `ExtractPropTypes<…>` / `InstanceType<…>` prop types into
// the runtime props object it needs, so `vite build` fails the moment a wrapper
// declares them (see docs/frontend.md). Without any check, a mistyped prop is
// silently dropped at runtime — `<UiButton typ="primary">` renders a plain
// button and nothing complains.
//
// So the same guarantee is rebuilt from the source of truth instead: the prop
// names are read out of Arco's own `.d.ts` files, and every attribute written
// on a `Ui*` or `a-*` tag is checked against them.
//
// The rule is deliberately fail-open. When a component's props cannot be
// determined — no `.d.ts`, a wrapper whose props come from an imported type, a
// `v-bind="object"` — that tag is skipped rather than guessed at, because a
// linter that cries wolf gets switched off.
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'

// Attributes no component declares but every component accepts: they belong to
// the element underneath, and the wrapper forwards them there on purpose.
const PASSTHROUGH = new Set([
  'class', 'style', 'key', 'ref', 'is', 'slot',
  'id', 'role', 'title', 'tabindex', 'spellcheck',
  'autocomplete', 'autofocus', 'maxlength', 'minlength', 'pattern', 'readonly',
  // Arco's documented hook to the real control; the wrapper reads it itself.
  'inputAttrs', 'textareaAttrs',
])

// Directives are not attributes.
const DIRECTIVE = /^(v-|:|@|#)/

// tag → Arco's type declaration, for the tags the panel actually writes.
const ARCO_MODULES = {
  'a-alert': 'alert/alert',
  'a-badge': 'badge/badge',
  'a-breadcrumb': 'breadcrumb/breadcrumb',
  'a-breadcrumb-item': 'breadcrumb/breadcrumb-item',
  'a-button': 'button/button',
  'a-card': 'card/card',
  'a-checkbox': 'checkbox/checkbox',
  'a-collapse': 'collapse/collapse',
  'a-collapse-item': 'collapse/collapse-item',
  'a-config-provider': 'config-provider/config-provider',
  'a-descriptions': 'descriptions/descriptions',
  'a-doption': 'dropdown/dropdown-option',
  'a-dropdown': 'dropdown/dropdown',
  'a-empty': 'empty/empty',
  'a-form': 'form/form',
  'a-form-item': 'form/form-item',
  'a-input': 'input/input',
  'a-input-password': 'input/input-password',
  'a-menu': 'menu/menu',
  'a-menu-item': 'menu/item',
  'a-menu-item-group': 'menu/item-group',
  'a-modal': 'modal/modal',
  'a-pagination': 'pagination/pagination',
  'a-popconfirm': 'popconfirm/popconfirm',
  'a-progress': 'progress/progress',
  'a-select': 'select/select',
  'a-skeleton': 'skeleton/skeleton',
  'a-skeleton-line': 'skeleton/line',
  'a-skeleton-shape': 'skeleton/shape',
  'a-spin': 'spin/spin',
  'a-step': 'steps/step',
  'a-steps': 'steps/steps',
  'a-switch': 'switch/switch',
  'a-table': 'table/table',
  'a-tab-pane': 'tabs/tab-pane',
  'a-tabs': 'tabs/tabs',
  'a-tag': 'tag/tag',
  'a-tree': 'tree/tree',
}

// A component that renders another one takes that component's props as well:
// Arco's password entry and textarea are Input with a fixed type / an inner
// control, and they forward everything they do not declare.
const ARCO_ALSO = {
  'a-input-password': ['a-input'],
  'a-textarea': ['a-input'],
  // Both render through Arco's trigger, which owns the popup options
  // (unmountOnClose, popupOffset, popupVisible, …).
  'a-dropdown': ['trigger/trigger'],
  'a-popconfirm': ['trigger/trigger'],
}

/**
 * keysAtTopLevel returns the member names of the object or type literal that
 * starts at `open`.
 *
 * Both shapes occur in the sources this reads: Arco writes object literals
 * (`title: StringConstructor,`), the wrappers write type literals (`title: string`
 * one per line). Members are therefore split on a comma OR a line break at depth
 * zero, and nested braces / brackets / parentheses are skipped so a
 * `PropType<{ … }>` value cannot contribute a key of its own.
 */
function keysAtTopLevel(text, open) {
  const keys = []
  let depth = 0
  let segment = ''
  for (let i = open; i < text.length; i += 1) {
    const ch = text[i]
    if (ch === '"' || ch === "'" || ch === '`') {
      const quote = ch
      let j = i + 1
      while (j < text.length && text[j] !== quote) j += text[j] === '\\' ? 2 : 1
      if (depth >= 1) segment += text.slice(i, j + 1)
      i = j
      continue
    }
    if (ch === '/' && text[i + 1] === '/') {
      while (i < text.length && text[i] !== '\n') i += 1
      continue
    }
    if (ch === '{' || ch === '(' || ch === '[') depth += 1
    else if (ch === '}' || ch === ')' || ch === ']') {
      depth -= 1
      if (depth === 0) {
        push(segment)
        break
      }
    }
    if (depth === 1 && (ch === ',' || ch === ';' || ch === '\n')) {
      push(segment)
      segment = ''
      continue
    }
    // The brace that opened the block is not part of the first member.
    if (depth >= 1 && i > open) segment += ch
  }
  return keys

  function push(text) {
    const m = text.match(/^\s*(['"]?)([A-Za-z_$][\w$]*)\1\s*[?:]/)
    if (m) keys.push(m[2])
  }
}

/** Props declared by an Arco component, read from its `.d.ts`. */
function arcoProps(arcoDir, modulePath) {
  let text
  try {
    text = readFileSync(join(arcoDir, `${modulePath}.d.ts`), 'utf8')
  } catch {
    return null
  }
  const marker = text.indexOf('ExtractPropTypes<{')
  if (marker < 0) return null
  const open = text.indexOf('{', marker)
  const set = new Set(keysAtTopLevel(text, open))
  // A few components declare their props as an interface instead (menu, table's
  // sub-components); those live in the same folder under interface.d.ts.
  if (set.size < 5) {
    let extra = ''
    try {
      extra = readFileSync(join(arcoDir, modulePath.replace(/[^/]+$/, ''), 'interface.d.ts'), 'utf8')
    } catch {
      extra = ''
    }
    for (const source of [text, extra]) {
      for (const block of source.matchAll(/export interface \w*Props\b[^{]*\{/g)) {
        const blockOpen = block.index + block[0].length - 1
        for (const key of keysAtTopLevel(source, blockOpen)) set.add(key)
      }
    }
  }
  return set
}

/** Props a wrapper declares itself, plus the model names it defines. */
function ownProps(source) {
  // JSDoc sits between members in the wrappers; blank it (keeping offsets) so a
  // documented prop is still read as a prop.
  const sfc = source.replace(/\/\*[\s\S]*?\*\//g, (m) => ' '.repeat(m.length))
  const names = new Set()
  for (const m of sfc.matchAll(/defineProps\s*<\s*\{/g)) {
    const open = sfc.indexOf('{', m.index + m[0].length - 1)
    for (const key of keysAtTopLevel(sfc, open)) names.add(key)
  }
  for (const m of sfc.matchAll(/defineModel\s*(?:<[^>]*>)?\s*\(\s*['"]([\w$]+)['"]/g)) names.add(m[1])
  // A props type imported from elsewhere cannot be read here; say so.
  const imported = /defineProps\s*<\s*(?!\{)[\w$]/.test(sfc)
  return { names, imported }
}

/**
 * buildResolver returns tag → Set of accepted prop names (or null when the set
 * is unknown and the tag must be skipped).
 */
export function buildResolver({ arcoDir, uiDir }) {
  const uiFiles = new Map()
  for (const entry of readdirSync(uiDir)) {
    if (entry.endsWith('.vue')) uiFiles.set(entry.replace(/\.vue$/, ''), readFileSync(join(uiDir, entry), 'utf8'))
  }

  const cache = new Map()
  const arco = (tag) => {
    if (!cache.has(tag)) {
      const modulePath = ARCO_MODULES[tag]
      let set = modulePath ? arcoProps(arcoDir, modulePath) : null
      for (const also of ARCO_ALSO[tag] ?? []) {
        const extra = arcoProps(arcoDir, ARCO_MODULES[also] ?? also)
        if (!set || !extra) set = null
        else for (const name of extra) set.add(name)
      }
      cache.set(tag, set)
    }
    return cache.get(tag)
  }

  return (tag) => {
    if (cache.has(`tag:${tag}`)) return cache.get(`tag:${tag}`)
    let allowed = null
    if (tag.startsWith('a-')) {
      allowed = arco(tag)
    } else if (/^Ui[A-Z]/.test(tag)) {
      const sfc = uiFiles.get(tag)
      if (sfc) {
        const inner = sfc.match(/<a-[a-z][\w-]*/)
        const base = inner ? arco(inner[0].slice(1)) : new Set()
        const own = ownProps(sfc)
        if (own.imported) allowed = null
        else if (base) allowed = new Set([...(base ?? []), ...own.names])
        else allowed = own.names.size ? own.names : null
      }
    }
    cache.set(`tag:${tag}`, allowed)
    return allowed
  }
}

const camel = (name) => name.replace(/-([a-z0-9])/g, (_, c) => c.toUpperCase())

/**
 * tagBody returns the attribute text of the tag that starts at `from`, up to its
 * closing '>'. A '>' inside a quoted value — `:data="x.map((h) => …)"` — or
 * inside a `{{ }}` interpolation must not end the tag.
 */
function tagBody(text, from) {
  let quote = ''
  for (let i = from; i < text.length; i += 1) {
    const ch = text[i]
    if (quote) {
      if (ch === quote) quote = ''
      continue
    }
    if (ch === '"' || ch === "'" || ch === '`') { quote = ch; continue }
    if (ch === '>') return text.slice(from, i)
    if (ch === '<') return text.slice(from, i)
  }
  return text.slice(from)
}

/**
 * checkTemplateProps reports every attribute on a Ui* / a-* tag that the
 * component does not accept. Indexes are offsets into `text`.
 */
export function checkTemplateProps(text, allowedFor, lineOf) {
  const out = []
  // Tags whose attributes span lines; `[^<>]` keeps the scan inside one tag.
  for (const tag of text.matchAll(/<([A-Za-z][\w-]*)/g)) {
    const name = tag[1]
    if (!name.startsWith('a-') && !/^Ui[A-Z]/.test(name)) continue
    const allowed = allowedFor(name)
    if (!allowed) continue
    const raw = tagBody(text, tag.index + 1 + name.length)
    if (/v-bind\s*=\s*["']/.test(raw)) continue
    // Attribute values are not attributes: blank them before the name scan, so
    // `:input-attrs="{ min: 1 }"` cannot contribute a `min` key.
    const body = raw.replace(/"[^"]*"|'[^']*'/g, (m) => ' '.repeat(m.length))
    const bodyStart = tag.index + 1 + name.length
    for (const attr of body.matchAll(/(^|\s)([:@#]?[A-Za-z_][\w:.-]*)(?==|\s|\/?$)/g)) {
      const written = attr[2]
      if (DIRECTIVE.test(written) && !written.startsWith(':')) continue
      if (written.startsWith(':')) {
        const inner = written.slice(1)
        if (DIRECTIVE.test(inner)) continue
        if (inner.startsWith('v-bind') || inner.startsWith('v-on') || inner.startsWith('v-slot')) continue
      }
      const bare = written.replace(/^:/, '')
      // aria-* and data-* are HTML, and the prefix test has to run before the
      // name is camelized: `data-source` is a prop someone meant, `data-x` is
      // an attribute.
      if (bare.startsWith('aria-') || bare.startsWith('data-')) continue
      const prop = camel(bare)
      if (PASSTHROUGH.has(prop)) continue
      if (allowed.has(prop)) continue
      const at = bodyStart + attr.index + attr[1].length
      out.push({
        line: lineOf(text, at),
        tag: name,
        prop: bare,
        message: `<${name}> has no prop "${bare}" — check the Arco name or move it into input-attrs`,
      })
    }
  }
  return out
}
