// P0 workspace contract: full-width pages, a list surface that fills the
// viewport and scrolls internally, a top category strip with a visible
// overflow affordance, and a compact header whose help link hugs its text.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('PageShell is full width and only form pages keep a readable cap', () => {
  const shell = read('src/components/ui/PageShell.vue')
  assert.match(shell, /width: 100%/)
  assert.match(shell, /--page-inline-padding: var\(--page-padding\)/)
  assert.match(shell, /max-width: var\(--page-max\)/)
  assert.doesNotMatch(shell, /margin: 0 auto/)
  assert.match(shell, /\.page-shell-form\s*\{[\s\S]*?max-width: var\(--page-form\)/)
  assert.match(shell, /\.page-shell-form\s*\{[\s\S]*?margin-inline: auto/)
})

test('PageShell fill mode carries a min-height: 0 flex chain', () => {
  const shell = read('src/components/ui/PageShell.vue')
  assert.match(shell, /\.page-shell-fill\s*\{[\s\S]*?height: 100%/)
  assert.match(shell, /\.page-shell-fill\s*\{[\s\S]*?min-height: 0/)
  assert.match(shell, /\.page-shell-fill > \*\s*\{[\s\S]*?min-height: 0/)
})

test('ListPage fills the viewport, scrolls the table and pins the footer', () => {
  const list = read('src/components/ui/ListPage.vue')
  assert.match(list, /<PageShell :fill="fill">/)
  assert.match(list, /class="list-surface"/)
  assert.match(list, /\.list-surface\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(list, /\.list-surface\s*\{[\s\S]*?min-height: 0/)
  assert.match(list, /\.list-body\s*\{[\s\S]*?flex-direction: column/)
  assert.match(list, /\.list-table-scroll\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(list, /\.list-table-scroll\s*\{[\s\S]*?min-height: 0/)
  assert.match(list, /\.list-table-scroll\s*\{[\s\S]*?overflow-y: auto/)
  assert.match(list, /\.list-pager\s*\{[\s\S]*?flex: 0 0 auto/)
  assert.match(list, /<div class="list-pager">[\s\S]*?<TableFooter/)
  assert.match(list, /\.list-empty\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(list, /\.list-table-shell\.has-more \.list-table-scroll/)
  assert.match(list, /\.list-table-shell\.has-more-left \.list-table-scroll/)
  assert.match(list, /role="region"/)
  assert.match(list, /可左右滚动查看全部列/)
  assert.match(list, /overflow-hint="canScrollX \? '左右滑动查看全部列' : ''"/)
  assert.doesNotMatch(list, /visibleTotal\.value > 10/)
})

test('Toolbar keeps its end group in the last column and stays on one line on desktop', () => {
  const toolbar = read('src/components/ui/Toolbar.vue')
  assert.match(toolbar, /\.ui-toolbar-start\s*\{\s*grid-column: 1;/)
  assert.match(toolbar, /\.ui-toolbar-context\s*\{[\s\S]*?grid-column: 2;/)
  assert.match(toolbar, /\.ui-toolbar-end\s*\{[\s\S]*?grid-column: 3;/)
  assert.match(toolbar, /@media \(min-width: 1100px\)[\s\S]*?flex-wrap: nowrap/)
})

test('TableFooter always shows the total and hides only dead paging controls', () => {
  const footer = read('src/components/ui/TableFooter.vue')
  assert.match(footer, /const showPager = computed\(\(\) => !props\.displayedOnly && pages\.value > 1\)/)
  assert.match(footer, /共 \$\{total\} 条/)
  assert.match(footer, /<template v-if="showPager">/)
  assert.match(footer, /aria-label="上一页"/)
  assert.match(footer, /overflowHint/)
  assert.match(footer, /ui-table-overflow-hint/)
})

test('UiPageTabs is a 52px top strip whose overflow is Arco\'s own', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /--page-tabs-height/)
  assert.match(tabs, /min-height: var\(--page-tabs-height\)/)
  // The strip is Arco's tab nav: it never wraps, it scrolls an overflowing list
  // with its own buttons, and header-padding=false keeps the first category on
  // the page grid. The page therefore ships no scroller, mask or arrow of its own.
  assert.match(tabs, /<UiTabs/)
  assert.match(tabs, /:header-padding="false"/)
  assert.doesNotMatch(tabs, /overflow-x: auto/)
  assert.doesNotMatch(tabs, /canLeft|canRight/)
  assert.doesNotMatch(tabs, /mask-image: linear-gradient/)
  assert.doesNotMatch(tabs, /aria-label="向左滚动分类"|aria-label="向右滚动分类"/)
  assert.doesNotMatch(tabs, /flex-wrap: wrap/)
})

test('a page-level tab head sticks below the topbar while nested strips stay local', () => {
  const css = read('src/styles.css')
  assert.match(
    css,
    /\.page-shell > \.ui-page-tabs \.ui-page-tabs-head\s*\{[\s\S]*?position: sticky;[\s\S]*?top: 0;/,
  )
  assert.match(css, /margin-inline: calc\(-1 \* var\(--page-inline-padding/)
  assert.match(css, /background: var\(--color-bg-2\)/)
})

test('ListPage keeps the toolbar row separate from the table surface', () => {
  const list = read('src/components/ui/ListPage.vue')
  const toolbar = read('src/components/ui/Toolbar.vue')
  assert.match(list, /class="list-toolbar-frame"/)
  assert.match(list, /\.list-toolbar,\s*\.list-toolbar-frame\s*\{[\s\S]*?flex: 0 0 auto;/)
  assert.match(list, /\.list-toolbar\s*\{[\s\S]*?flex-wrap: wrap;/)
  assert.match(
    toolbar,
    /@media \(max-width: 720px\) \{[\s\S]*?\.ui-toolbar \{\s*grid-template-columns: minmax\(0, 1fr\);/,
  )
})

test('AppShell uses a 208px sider, full-width topbar and keeps theme on mobile', () => {
  const tokens = read('src/tokens.ts')
  const shell = read('src/components/AppShell.vue')
  const css = read('src/styles.css')
  assert.match(tokens, /LAYOUT = \{ sider: 208, rail: 64, topbar: 56 \}/)
  assert.doesNotMatch(
    shell,
    /@media \(max-width: 720px\) \{[\s\S]*?\.topbar-theme\s*\{[\s\S]*?display: none/,
  )
  const inner = css.match(/\.topbar-inner \{([\s\S]*?)\n\}/)?.[1] ?? ''
  assert.match(inner, /width: 100%/)
  assert.doesNotMatch(inner, /max-width:/)
})

test('DetailPage owns the remaining height and turns its side nav into a mobile tab strip', () => {
  const detail = read('src/components/ui/DetailPage.vue')
  assert.match(detail, /<PageShell fill>/)
  assert.match(detail, /class="detail-surface"/)
  assert.match(detail, /class="detail-nav-wrap"/)
  assert.match(detail, /:column="factColumns"/)
  assert.match(detail, /xs: 1, sm: 1, md: props\.column/)
  assert.match(detail, /role="tablist"/)
  assert.match(detail, /@keydown="onNavKeydown"/)
  assert.match(detail, /class="detail-nav-more"/)
  assert.match(detail, /aria-label="查看更多分区"/)
  assert.match(detail, /\.detail-surface\s*\{[\s\S]*?flex: 1 1 auto/)
  assert.match(detail, /\.detail-body\s*\{[\s\S]*?overflow: auto/)
  assert.match(detail, /@media \(max-width: 768px\)[\s\S]*?\.detail-nav\s*\{[\s\S]*?overflow-x: auto/)
})

test('UiModal keeps header/footer fixed and caps phone height with the shared gutter', () => {
  const modal = read('src/components/ui/UiModal.vue')
  assert.match(modal, /scrollbar-gutter: stable/)
  assert.match(modal, /@media \(max-width: 720px\)/)
  assert.match(modal, /max-height: calc\(100dvh - var\(--sp-24\)\)/)
})

test('useShellOverlay stacks the open overlays so one Escape closes only the top one', () => {
  const overlay = read('src/composables/useShellOverlay.ts')

  // The options the drawer, the chat drawer and the palette pass are unchanged.
  assert.match(overlay, /export function useShellOverlay\(options: ShellOverlayOptions\): void/)
  assert.match(overlay, /active: \(\) => boolean/)
  assert.match(overlay, /container: Ref<HTMLElement \| null>/)
  assert.match(overlay, /onClose: \(\) => void/)
  assert.match(overlay, /initialFocus\?: \(\) => HTMLElement \| null \| undefined/)

  // A stack of tokens, lowest first; the last one is the top overlay.
  assert.match(overlay, /const overlayStack: symbol\[\] = \[\]/)
  assert.match(overlay, /overlayStack\.push\(token\)/)
  assert.match(overlay, /overlayStack\.indexOf\(token\)/)
  assert.match(overlay, /overlayStack\[overlayStack\.length - 1\] === token/)

  // A key that is spent or not ours ends there; Escape closes only when top.
  assert.match(overlay, /if \(event\.defaultPrevented \|\| spentKeys\.has\(event\)\) return/)
  assert.match(overlay, /if \(!options\.active\(\) \|\| !isTopOverlay\(token\)\) return/)
  assert.match(overlay, /if \(event\.key === 'Escape'\) \{[\s\S]*?options\.onClose\(\)/)
  assert.match(overlay, /if \(event\.key !== 'Tab'\) return/)

  // An overlay that closes or unmounts leaves the stack, and the lock still counts.
  assert.match(overlay, /popOverlay\(token\)/)
  assert.match(overlay, /onBeforeUnmount\(\(\) => \{[\s\S]*?popOverlay\(token\)/)
  assert.match(overlay, /lockCount \+= 1/)
})

test('UiModal pushes its dialogs onto the same stack as the shell overlays', () => {
  // The stack is shared, so a dialog opened over a drawer is the top overlay
  // and a drawer opened over a dialog is too; the wrapper's focus composable is
  // the only other user of it.
  const modal = read('src/components/ui/UiModal.vue')
  const focus = read('src/composables/useModalFocus.ts')

  assert.match(
    focus,
    /import \{ isTopOverlay, markKeySpent, popOverlay, pushOverlay \} from '\.\/useShellOverlay'/,
  )
  assert.match(focus, /pushOverlay\(token\)/)
  assert.match(focus, /popOverlay\(token\)/)
  assert.match(focus, /if \(!isTopOverlay\(token\)\) return/)
  // The wrapper itself no longer imports the stack: it only wires the composable.
  assert.doesNotMatch(modal, /useShellOverlay/)
  assert.match(modal, /useModalFocus/)
})
