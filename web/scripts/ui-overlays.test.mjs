// Contracts for the shared overlay layer: UiModal's footer and busy policy,
// UiTypedConfirm's typed gate, and the focus/scroll/inert behaviour shared by
// the shell drawers and the terminal's mobile drawer.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

const modal = read('src/components/ui/UiModal.vue')
const typed = read('src/components/ui/UiTypedConfirm.vue')
const focus = read('src/composables/useModalFocus.ts')
const overlay = read('src/composables/useShellOverlay.ts')

test('UiModal keeps actions in #footer and lets the slot win over footer=false', () => {
  // The wrapper owns the footer prop (default true) and forwards every slot,
  // so a caller that supplies #footer always renders its action row instead of
  // silently losing it behind a stale footer=false.
  assert.match(modal, /footer\?: boolean/)
  assert.match(modal, /busy\?: boolean/)
  assert.match(modal, /\{ busy: false, footer: true \}/)
  assert.match(modal, /:footer="footer \|\| !!\$slots\.footer"/)
  assert.match(modal, /v-for="\(_, slotName\) in \$slots"/)
  assert.match(modal, /#\[slotName\]="slotProps"/)
  // Only the body scrolls; header and footer stay put on a short viewport.
  assert.match(modal, /\.ui-modal\.ui-modal > \.ui-modal-body\s*\{[\s\S]*?overflow: auto;/)
})

test('UiModal busy locks the mask, Escape, close button and cancel in one place', () => {
  // Callers set `:busy` instead of repeating four close props. The override is
  // merged after $attrs so a stale caller value cannot reopen a close path.
  assert.match(modal, /\.\.\.\$attrs,[\s\S]*?\.\.\.\(busy/)
  assert.match(modal, /maskClosable: false/)
  assert.match(modal, /escToClose: false/)
  assert.match(modal, /closable: false/)
  assert.match(modal, /okLoading: true/)
  assert.match(modal, /onBeforeCancel: \(\) => false/)
  assert.match(modal, /'aria-busy': busy \? 'true' : undefined/)
  // Outside busy the caller's own props remain in $attrs untouched.
  assert.match(modal, /\? \{[\s\S]*?\}[\s\S]*?: \{\}\)/)
})

test('UiModal keeps focus handling in useModalFocus, including stale-open guard', () => {
  assert.match(modal, /useModalFocus\(\{ uid, visible: \(\) => !!props\.visible \}\)/)
  assert.match(modal, /@open="onOpen"/)
  assert.match(modal, /@close="onClose"/)
  assert.doesNotMatch(modal, /addEventListener|querySelector|\.focus\(\)|tabIndex/)
  // A dialog closed in the same tick must not be labelled or focused after
  // its container has started leaving.
  assert.match(focus, /void nextTick\(\(\) => \{[\s\S]*?if \(!open\) return[\s\S]*?labelDialog\(\)[\s\S]*?focusIntoDialog\(\)/)
  // Escape is marked spent so an underlying shell overlay stays open.
  assert.match(focus, /if \(event\.key === 'Escape'\) \{[\s\S]*?markKeySpent\(event\)/)
})

test('UiTypedConfirm reuses the modal busy guard, footer slot and inline error', () => {
  const template = typed.slice(typed.indexOf('<template>'))
  assert.match(typed, /const ready = computed\([\s\S]*?expected\.value !== ''[\s\S]*?typed\.value\.trim\(\) === expected\.value[\s\S]*?!props\.busy/)
  assert.match(typed, /const expected = computed\(\(\) => props\.expected\.trim\(\)\)/)
  assert.match(typed, /watch\(\[visible, expected\]/)
  assert.match(typed, /if \(props\.busy\) return/)
  assert.match(typed, /emit\('confirm', typed\.value\.trim\(\)\)/)

  // Busy must come through the wrapper so the mask, Esc and close button are
  // all guarded together; the dialog no longer hand-writes mask-closable.
  assert.match(template, /<UiModal[\s\S]*?:busy="busy"/)
  assert.doesNotMatch(template, /mask-closable|esc-to-close|on-before-cancel/)
  // Buttons live in the modal footer so long descriptions cannot scroll them
  // away, while the error stays inline in the body above the gate.
  assert.doesNotMatch(template, /:footer="false"/)
  assert.match(template, /<template #footer>[\s\S]*?<UiButton[\s\S]*?取消[\s\S]*?\{\{ confirmLabel \}\}/)
  assert.match(template, /<UiAlert v-if="error" type="error" title="操作失败" role="alert">\{\{ error \}\}<\/UiAlert>/)
  assert.match(template, /:type="danger \? 'warning' : 'info'"/)
  assert.match(template, /:status="danger \? 'danger' : 'normal'"/)
  assert.match(template, /:disabled="busy"/)
  assert.match(template, /:disabled="!ready"/)
  assert.match(template, /:loading="busy"/)
  assert.match(template, /@keyup\.enter="submit"/)
})

test('useShellOverlay can inert the background for an in-app drawer', () => {
  // Optional capability: terminal (or any non-teleported drawer) passes the
  // overlay root; siblings along its path become inert and are restored with
  // reference counting so nested overlays do not undo each other.
  assert.match(overlay, /inertRoot\?: \(\) => HTMLElement \| null \| undefined/)
  assert.match(overlay, /const inertEntries = new Map<HTMLElement, InertEntry>\(\)/)
  assert.match(overlay, /el\.setAttribute\('inert', ''\)/)
  assert.match(overlay, /if \(entry\.previous === null\) el\.removeAttribute\('inert'\)/)
  assert.match(overlay, /function overlaySiblings\(root: HTMLElement\): HTMLElement\[\]/)
  assert.match(overlay, /if \(parent === document\.body\) \{[\s\S]*?if \(!first\) break/)
  assert.match(overlay, /!child\.hasAttribute\('data-ui-modal'\)/)
  assert.match(overlay, /applyInert\(\)/)
  assert.match(overlay, /clearInert\(\)/)
  assert.match(overlay, /onBeforeUnmount\(\(\) => \{[\s\S]*?clearInert\(\)/)
})

test('useShellOverlay falls back to the first focusable when initial focus misses', () => {
  assert.match(overlay, /function focusInitial\(\): void \{[\s\S]*?const wanted = options\.initialFocus\?\.\(\)[\s\S]*?wanted\.focus\(\)[\s\S]*?if \(document\.activeElement === wanted\) return[\s\S]*?focusable\(\)\[0\]\?\.focus\(\)/)
  // The background is guarded before the next-tick focus lands.
  assert.match(overlay, /void nextTick\(\(\) => \{[\s\S]*?if \(!options\.active\(\)\) return[\s\S]*?applyInert\(\)[\s\S]*?if \(!isTopOverlay\(token\)\) return[\s\S]*?focusInitial\(\)/)
})

test('only one shared overlay composable serves drawers and modals', () => {
  // ChatDrawer and ShellDrawer already use this composable; the terminal must
  // reuse it rather than fork a second layer. No alternate file exists.
  assert.match(read('src/views/ai/components/ChatDrawer.vue'), /useShellOverlay\(/)
  assert.match(read('src/components/shell/ShellDrawer.vue'), /useShellOverlay\(/)
  assert.match(read('src/components/shell/CommandPalette.vue'), /useShellOverlay\(/)
  assert.doesNotMatch(read('src/views/terminal/index.vue'), /useTerminalOverlay|createFocusTrap/)
})
