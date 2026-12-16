// DS0 frozen contract: exports, density tokens, list slots and the shared
// component rules business packages are allowed to rely on.

import assert from 'node:assert/strict'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const src = join(root, 'src')

function walk(dir) {
  const out = []
  for (const entry of readdirSync(dir)) {
    const path = join(dir, entry)
    if (statSync(path).isDirectory()) out.push(...walk(path))
    else out.push(path)
  }
  return out
}

function styleBlocks(source) {
  return [...source.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map((match) => match[1])
}

test('DS0 components are exported from the shared UI entry', () => {
  const index = read('src/components/ui/index.ts')
  for (const name of [
    'Toolbar',
    'TableFooter',
    'UiTag',
    'RowActions',
    'EmptyState',
    'SettingsRow',
    'SettingsSection',
    'ChartCard',
  ]) {
    assert.match(index, new RegExp(`export \\{ default as ${name} \\}`))
  }
  assert.match(index, /STATUS_TONES/)
  assert.match(index, /type StatusTone/)
  assert.match(index, /RowActionItem \} from/)
  assert.match(index, /ChartRange, ChartLegend \} from/)
})

// tone.ts is data and two functions, so the real module runs here and the
// mapping is asserted on what it returns rather than on how it is written.
let toneLoads = 0
async function loadTone() {
  toneLoads += 1
  const source = read('src/components/ui/tone.ts')
  const { outputText } = ts.transpileModule(`// load ${toneLoads}\n${source}`, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('statusColor maps every tone to an Arco tag colour and falls back to gray', async () => {
  const { STATUS_TONES, isStatusTone, statusColor } = await loadTone()

  assert.deepEqual([...STATUS_TONES], ['success', 'warning', 'danger', 'neutral', 'info'])
  // The union's own colours, read from tone.ts: every UiTag that asks for a
  // tone gets one of these five Arco colour names.
  assert.equal(statusColor('success'), 'green')
  assert.equal(statusColor('warning'), 'orange')
  assert.equal(statusColor('danger'), 'red')
  assert.equal(statusColor('neutral'), 'gray')
  assert.equal(statusColor('info'), 'arcoblue')

  // A value outside the union keeps the neutral colour rather than no colour.
  assert.equal(statusColor('nope'), 'gray')
  assert.equal(statusColor(''), 'gray')
  assert.equal(statusColor(undefined), 'gray')
  assert.equal(statusColor(null), 'gray')

  assert.equal(isStatusTone('success'), true)
  assert.equal(isStatusTone('green'), false)
  assert.equal(isStatusTone(undefined), false)
})

test('density tokens freeze row, header, control, table and page rhythm', () => {
  const tokens = read('src/tokens.ts')
  assert.match(tokens, /table: 13/)
  assert.match(tokens, /rowHeight: 44/)
  assert.match(tokens, /tableHeaderHeight: 40/)
  assert.match(tokens, /controlHeight: 32/)
  assert.match(tokens, /controlHeightSmall: 28/)
  assert.match(tokens, /tableFont: FONT\.table/)
  assert.match(tokens, /pageGap: 16/)
  assert.match(tokens, /pagePadding: 24/)
  assert.match(tokens, /pageTabsHeight: 52/)
  for (const variable of [
    '--row-height',
    '--table-header-height',
    '--control-height',
    '--control-height-sm',
    '--table-font',
    '--page-gap',
    '--page-padding',
    '--page-tabs-height',
  ]) {
    assert.match(tokens, new RegExp(variable))
  }

  // The shared sheet re-skins neither card nor table: both keep Arco's
  // defaults, density comes from the library's own `size`/`stripe`/`bordered`
  // props, and the wrapper components add no CSS of their own. The density
  // tokens stay published because TableFooter and page surfaces align to them.
  const css = read('src/styles.css')
  const table = read('src/components/ui/UiTable.vue')
  assert.match(table, /class="ui-table"/)
  assert.doesNotMatch(css, /\.ui-table\.ui-table/)
  assert.doesNotMatch(css, /\.ui-card\.ui-card/)
  assert.match(css, /body\[arco-theme='dark'\]/)
})

test('PageHeader keeps the desktop title behind the breadcrumb and paints it on phones', () => {
  const header = read('src/components/ui/PageHeader.vue')
  const list = read('src/components/ui/ListPage.vue')
  assert.match(header, /compact\?: boolean/)
  assert.match(header, /descriptionCollapsible\?: boolean/)
  assert.match(header, /class="page-header-title"/)
  assert.match(header, /position: absolute/)
  assert.match(header, /@media \(max-width: 720px\)/)
  assert.match(header, /font-size: var\(--fs-page\)/)
  assert.match(list, /:compact="compactHeader"/)
})

test('ListPage exposes the three toolbar slots, selection footer and shared footer', () => {
  const list = read('src/components/ui/ListPage.vue')
  assert.match(list, /<Toolbar>/)
  assert.match(list, /name="toolbar-start"/)
  assert.match(list, /name="toolbar-context"/)
  assert.match(list, /name="toolbar-end"/)
  assert.match(list, /name="toolbar"/)
  assert.match(list, /name="selection-footer"/)
  assert.match(list, /<TableFooter/)
  assert.match(list, /class="list-pager"/)
  assert.doesNotMatch(list, /visibleTotal\.value > 10/)
  assert.match(list, /displayed-only="displayedOnly"/)
})

test('RowActions clamps visible actions and keeps the rest keyboard accessible', () => {
  const row = read('src/components/ui/RowActions.vue')
  // Zero visible actions is the single-dropdown row; two remains the default cap.
  assert.match(row, /Math\.min\(2, Math\.max\(0, props\.maxVisible\)\)/)
  assert.match(row, /triggerText\?: string/)
  assert.match(row, /props\.triggerText\.trim\(\)/)
  assert.match(row, /<span v-if="triggerLabel">\{\{ triggerLabel \}\}<\/span>/)
  assert.match(row, /:class="\{ 'has-text': triggerLabel \}"/)
  assert.match(row, /props\.actions\.slice\(0, limit\.value\)/)
  // The overflow menu is Arco's dropdown, reached through the wrapper layer,
  // and the trigger is the library's own button.
  assert.match(row, /import UiDropdown from '\.\/UiDropdown\.vue'/)
  assert.match(row, /<UiDropdown/)
  assert.match(row, /v-model:popup-visible="open"/)
  assert.match(row, /<UiDropdownItem/)
  assert.match(row, /<UiButton/)
  // Arco's dropdown teleports and positions the popup but ships no menu roles,
  // no group break and no key handling: RowActions adds the roles and the
  // option states, and takes the roving focus from the shared composable the
  // other three menus call too. The trigger's own ArrowUp/ArrowDown/Escape stay
  // in the row; Home and End are the composable's.
  assert.match(row, /role="menu"/)
  assert.match(row, /role="menuitem"/)
  assert.match(row, /role="separator"/)
  assert.match(row, /tabindex="-1"/)
  assert.match(row, /:aria-disabled="item\.disabled"/)
  assert.match(row, /event\.key === 'Escape'/)
  assert.match(row, /event\.key === 'ArrowDown'/)
  assert.match(row, /event\.key === 'ArrowUp'/)
  assert.match(row, /useDropdownKeyboard/)
  const keyboard = read('src/composables/useDropdownKeyboard.ts')
  assert.match(keyboard, /event\.key === 'Home'/)
  assert.match(keyboard, /event\.key === 'End'/)
  assert.match(row, /item\.danger/)
  // The destructive colour is global, and a wrapper forwards and nothing else.
  assert.match(read('src/styles.css'), /\.ui-dropdown-item\.is-danger/)
  assert.match(read('src/components/ui/UiDropdown.vue'), /<a-dropdown v-bind="\$attrs"/)
  assert.match(read('src/components/ui/UiDropdownItem.vue'), /<a-doption v-bind="\$attrs"/)
  for (const wrapper of ['UiDropdown.vue', 'UiDropdownItem.vue']) {
    const source = read(`src/components/ui/${wrapper}`)
    assert.doesNotMatch(source, /<style/, wrapper)
    assert.match(source, /defineOptions\(\{ inheritAttrs: false \}\)/, wrapper)
  }
})

test('TableFooter always carries total, page size, jump and displayed-only mode', () => {
  const footer = read('src/components/ui/TableFooter.vue')
  assert.match(footer, /displayedOnly/)
  assert.match(footer, /已显示 \$\{shown\} 条/)
  assert.match(footer, /共 \$\{total\} 条/)
  assert.match(footer, /每页/)
  assert.match(footer, /跳至/)
  assert.match(footer, /selectionCount/)
  assert.match(footer, /role="status"/)
})

test('UiPageTabs uses Arco\'s strip, UiTag badges and keeps roving focus', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  const strip = read('src/components/ui/UiTabs.vue')
  assert.match(tabs, /<UiTabs/)
  assert.match(tabs, /<UiTabPane/)
  assert.match(tabs, /<UiTag/)
  // Roving focus moved with the strip into the wrapper that owns it: one tab
  // stop, and the arrow/Home/End keys move focus and selection together.
  assert.match(strip, /role', 'tablist'/)
  assert.match(strip, /tabindex', tab === stop \? '0' : '-1'/)
  assert.match(strip, /ArrowLeft/)
  assert.match(strip, /'Home'/)
  assert.match(strip, /destination\.focus\(\)/)
  // The selected tab is scrolled into view by Arco's own scrollPosition now.
  assert.doesNotMatch(tabs, /scrollIntoView/)
  // A disabled item never becomes the selection, and the page still falls back
  // to the first enabled one.
  assert.match(tabs, /item\.disabled/)
  assert.match(tabs, /:active-key="active"/)
})

test('UiModal fixes header and footer while only the body scrolls', () => {
  const modal = read('src/components/ui/UiModal.vue')
  assert.match(modal, /\.ui-modal\.ui-modal > \*\s*\{\s*flex-shrink: 0;/)
  assert.match(modal, /\.ui-modal\.ui-modal > \.ui-modal-body\s*\{[\s\S]*?flex: 1 1 auto;/)
  assert.match(modal, /\.ui-modal\.ui-modal > \.ui-modal-body\s*\{[\s\S]*?overflow: auto;/)
  assert.match(modal, /v-for="\(_, slotName\) in \$slots"/)
})

test('UiModal owns the focus Arco leaves on body: into the dialog, trapped, and back', () => {
  // Arco 2.59 blurs the opener and never gives the focus back; these are the
  // three things the wrapper adds, and the shared overlay stack they sit on.
  // The behaviour lives in useModalFocus, so UiModal stays a wiring layer.
  const modal = read('src/components/ui/UiModal.vue')
  const focus = read('src/composables/useModalFocus.ts')
  const overlay = read('src/composables/useShellOverlay.ts')
  const template = modal.slice(modal.indexOf('<template>'))

  // The dialog is found in the whole document, through a marker on its own
  // container and Arco's dialog class inside it.
  assert.match(modal, /'data-ui-modal': uid/)
  assert.match(focus, /\[data-ui-modal="\$\{options\.uid\}"\]/)
  assert.match(focus, /querySelector<HTMLElement>\('\.arco-modal'\)/)
  assert.match(modal, /useModalFocus\(\{ uid, visible: \(\) => !!props\.visible \}\)/)

  // Opening: the focus goes in, unless something inside already has it.
  assert.match(focus, /if \(!root \|\| root\.contains\(document\.activeElement\)\) return/)
  assert.match(focus, /root\.querySelector<HTMLElement>\('\[autofocus\]'\)/)
  assert.match(focus, /const first = focusable\(root\)\[0\]/)
  assert.match(focus, /root\.tabIndex = -1\s*\n\s*root\.focus\(\)/)
  // Arco's `open` is the second chance, because the dialog renders late.
  assert.match(modal, /@open="onOpen"/)

  // Open: Tab is trapped by a document listener that exists only while open.
  assert.match(focus, /document\.addEventListener\('keydown', onKeydown, true\)/)
  assert.match(focus, /document\.removeEventListener\('keydown', onKeydown, true\)/)
  assert.match(focus, /if \(event\.key !== 'Tab'\) return/)
  assert.match(focus, /event\.shiftKey && \(current === first \|\| !inside\)/)
  assert.match(focus, /!event\.shiftKey && \(current === last \|\| !inside\)/)

  // Closing: the focus goes back to the element that had it before.
  assert.match(focus, /previousFocus = active instanceof HTMLElement && active !== document\.body/)
  assert.match(focus, /if \(top && target\?\.isConnected\) returnFocus\(target\)/)
  assert.match(focus, /onBeforeUnmount\(deactivate\)/)

  // Only the top overlay owns the keyboard, and Escape stays Arco's.
  assert.match(focus, /if \(!isTopOverlay\(token\)\) return/)
  assert.match(focus, /markKeySpent\(event\)/)
  assert.doesNotMatch(template, /esc-to-close|mask-closable|@keydown/)
  for (const name of ['pushOverlay', 'popOverlay', 'isTopOverlay', 'markKeySpent']) {
    assert.match(overlay, new RegExp(`export function ${name}\\(`))
  }

  // None of it drifted back into the wrapper: the component only wires.
  assert.doesNotMatch(modal, /addEventListener|querySelector|\.focus\(\)|tabIndex/)
})

test('AppShell keeps the compact sider, grouped nav, active indicator and rail', () => {
  const shell = read('src/components/AppShell.vue')
  const tokens = read('src/tokens.ts')
  const css = read('src/styles.css')
  assert.match(tokens, /LAYOUT = \{ sider: 208, rail: 64, topbar: 56 \}/)
  assert.match(shell, /<nav class="sider-nav"/)
  assert.match(shell, /class="nav-group-title"/)
  assert.match(shell, /class="nav-item-indicator"/)
  assert.match(shell, /class="rail-toggle"/)
  assert.match(css, /\.nav-item\.is-active/)
  assert.match(css, /\.nav-item-indicator\s*\{[\s\S]*?width: 2px;/)
  assert.match(css, /\.sider\.rail/)
})

test('Settings and chart shells expose their frozen APIs without a chart dependency', () => {
  const row = read('src/components/ui/SettingsRow.vue')
  const section = read('src/components/ui/SettingsSection.vue')
  const chart = read('src/components/ui/ChartCard.vue')
  assert.match(row, /label: string/)
  assert.match(row, /hint\?: string/)
  assert.match(row, /status\?: string/)
  assert.match(row, /name="control"/)
  assert.match(section, /dirty\?: boolean/)
  assert.match(section, /ui-settings-savebar/)
  assert.match(section, /emit\('save'\)/)
  assert.match(chart, /ranges\?: ChartRange\[\]/)
  assert.match(chart, /legend\?: ChartLegend\[\]/)
  assert.match(chart, /ui-chart-canvas/)
  assert.match(chart, /EmptyState/)
  assert.doesNotMatch(chart, /echarts/i)

  const pkg = JSON.parse(read('package.json'))
  const deps = { ...pkg.dependencies, ...pkg.devDependencies }
  assert.equal(deps.echarts, undefined)
})

test('shared source has no important overrides, Arco selectors or themeOverrides', () => {
  // The native-Arco comparison page is deliberately outside the wrapper layer:
  // it must show a-* tags and the library's own class names, which is why
  // lint-web exempts it with the same `nativePreview` rule. It stays isolated at
  // /design/arco; every production view remains covered by this contract.
  const nativePreview = (file) => file.endsWith('ArcoPreview.vue')
  const files = walk(src)
    .filter((file) => /\.(vue|ts|css)$/.test(file))
    .filter((file) => !nativePreview(file))
  for (const file of files) {
    const source = readFileSync(file, 'utf8')
    assert.doesNotMatch(source, /!important/, file)
    assert.doesNotMatch(source, /themeOverrides/, file)
    const css = [...styleBlocks(source), file.endsWith('.css') ? source : ''].join('\n')
    assert.doesNotMatch(css, /(^|[^-\w])\.arco-[\w-]+/m, file)
  }
})

test('UiFormItem names its control: for on input and textarea, aria-labelledby on switch and select', () => {
  // Arco 2.59 renders the form item's <label> without a `for` and without
  // wrapping the control, so the label names nothing. The wrapper still
  // forwards everything; the one thing it adds is the link between the two,
  // and it adds no markup and no style for it.
  const item = read('src/components/ui/UiFormItem.vue')
  const link = read('src/composables/useFormItemLabel.ts')
  const template = item.slice(item.indexOf('<template>'))

  assert.match(item, /defineOptions\(\{ inheritAttrs: false \}\)/)
  assert.match(template, /<a-form-item ref="item" v-bind="\$attrs"/)
  assert.match(template, /v-for="\(_, slotName\) in \$slots"/)
  assert.match(item, /useFormItemLabel\(item\)/)
  assert.doesNotMatch(item, /<style/)
  assert.doesNotMatch(template, /<div|<span/)

  // The three ways a control gets its name. A switch and a select are named
  // with aria-labelledby rather than `for`, because a label activates what it
  // points at: `for` would make a click on the label toggle the switch and
  // open the dropdown.
  assert.match(link, /kind: 'for'/)
  assert.match(link, /kind: 'labelledby'/)
  assert.match(link, /setAttribute\('for', link\.id\)/)
  assert.match(link, /setAttribute\('aria-labelledby', link\.labelId\)/)
  assert.match(link, /const selectRoot = control\.closest\(`\.\$\{prefix\}-select`\)/)
  assert.match(link, /control instanceof HTMLButtonElement/)

  // What is left alone, each with its own reason: nothing is guessed, and no
  // existing form changes behaviour.
  for (const reason of [
    'no-style',
    'hide-label',
    'label-slot',
    'empty-label',
    'no-control',
    'multiple-controls',
    'unsupported-control',
    'already-named',
    'id-conflict',
    'label-has-for',
  ]) {
    assert.match(link, new RegExp(`'${reason}'`))
  }
  assert.match(link, /TEXT_INPUT_TYPES/)
  assert.match(link, /flag\(attrs\.noStyle\)\s*\|\|\s*flag\(attrs\['no-style'\]\)/)
  assert.match(link, /flag\(attrs\.hideLabel\)\s*\|\|\s*flag\(attrs\['hide-label'\]\)/)
  assert.match(link, /slots\.label \|\|/)

  // A slot is re-rendered by Arco's form item, not by the component that wrote
  // it, so the changes that break a link do not reach onUpdated. The sync runs
  // on mount and from a MutationObserver on the item's own DOM; it detaches
  // the observer while it writes, so it cannot trigger itself.
  assert.match(link, /new MutationObserver\(\(\) => sync\(\)\)/)
  assert.match(link, /attributeFilter: WATCHED_ATTRIBUTES/)
  assert.match(link, /onMounted\(sync\)/)
  assert.match(link, /onUpdated\(sync\)/)
  assert.match(link, /observer\?\.disconnect\(\)/)
})
