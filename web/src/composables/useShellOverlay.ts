// Focus trap, Escape close, focus return, body scroll lock and optional
// background inert for the shell/side drawers (ShellDrawer, ChatDrawer, the
// command palette and the terminal's mobile drawer). A module-level counter
// keeps two overlays from restoring the wrong overflow value when one closes
// the other.
//
// The stack below is the other half of the same problem: with two overlays
// open, a key belongs to the one the user is looking at. Every overlay that
// opens pushes a token, and only the last token on the stack reacts to Escape
// or traps Tab, so one Escape closes the top overlay and leaves the one under
// it open. UiModal pushes its dialogs onto the same stack, so a dialog opened
// over a drawer is the top overlay too, and a drawer opened over a dialog.
//
// Callers that draw their overlay inside the app root (not teleported to body)
// can pass `inertRoot`: while open, every sibling along the path from that root
// to the app root is inert, so the background is out of the tab order and the
// accessibility tree too — not only the Tab trap's cycle.

import { nextTick, onBeforeUnmount, onMounted, watch, type Ref } from 'vue'

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

let lockCount = 0
let originalOverflow = ''

// Every open overlay, lowest first. Symbols cannot collide, so a token is never
// mistaken for another overlay's.
const overlayStack: symbol[] = []

export function pushOverlay(token: symbol): void {
  overlayStack.push(token)
}

export function popOverlay(token: symbol): void {
  const index = overlayStack.indexOf(token)
  if (index >= 0) overlayStack.splice(index, 1)
}

export function isTopOverlay(token: symbol): boolean {
  return overlayStack[overlayStack.length - 1] === token
}

// A key the top overlay is about to act on. The listeners of the overlays
// below it run later in the same event, and by then the top one has closed
// and the next one looks like the top one — so the key carries the mark that
// says it is spent. A dialog needs it because Arco closes the dialog on Escape
// without calling preventDefault.
const spentKeys = new WeakSet<KeyboardEvent>()

export function markKeySpent(event: KeyboardEvent): void {
  spentKeys.add(event)
}

function lockScroll(): void {
  if (lockCount === 0) {
    originalOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
  }
  lockCount += 1
}

function unlockScroll(): void {
  lockCount = Math.max(0, lockCount - 1)
  if (lockCount === 0) document.body.style.overflow = originalOverflow
}

// Reference-counted background inertness. A second overlay marking the same
// sibling (or an app that already had `inert` bound on it) must not have its
// state restored early or cleared to the wrong value.
interface InertEntry {
  previous: string | null
  count: number
}
const inertEntries = new Map<HTMLElement, InertEntry>()
const INERT_SKIP = new Set(['SCRIPT', 'STYLE', 'LINK', 'TEMPLATE', 'NOSCRIPT'])

function markInert(el: Element, out: HTMLElement[]): void {
  if (!(el instanceof HTMLElement) || INERT_SKIP.has(el.tagName)) return
  const existing = inertEntries.get(el)
  if (existing) existing.count += 1
  else {
    inertEntries.set(el, { previous: el.getAttribute('inert'), count: 1 })
    el.setAttribute('inert', '')
  }
  out.push(el)
}

// overlaySiblings walks from the overlay root towards <body> and returns every
// sibling along that path. Ancestors (the app root and the page holding the
// overlay) stay interactive; a teleported root directly under <body> marks the
// rest of <body> except other dialog containers that may sit above it.
function overlaySiblings(root: HTMLElement): HTMLElement[] {
  const marked: HTMLElement[] = []
  let node: HTMLElement = root
  let first = true
  while (node.parentElement) {
    const parent = node.parentElement
    if (parent === document.body) {
      if (!first) break
      for (const child of Array.from(parent.children)) {
        if (child !== node && !child.hasAttribute('data-ui-modal')) markInert(child, marked)
      }
      break
    }
    for (const child of Array.from(parent.children)) {
      if (child !== node) markInert(child, marked)
    }
    node = parent
    first = false
  }
  return marked
}

function releaseInert(elements: HTMLElement[]): void {
  for (const el of elements) {
    const entry = inertEntries.get(el)
    if (!entry) continue
    entry.count -= 1
    if (entry.count > 0) continue
    inertEntries.delete(el)
    if (entry.previous === null) el.removeAttribute('inert')
    else el.setAttribute('inert', entry.previous)
  }
}

export interface ShellOverlayOptions {
  active: () => boolean
  container: Ref<HTMLElement | null>
  onClose: () => void
  initialFocus?: () => HTMLElement | null | undefined
  // Optional root of an overlay rendered inside the app (not teleported):
  // its sibling branches become inert while the overlay is open.
  inertRoot?: () => HTMLElement | null | undefined
}

export function useShellOverlay(options: ShellOverlayOptions): void {
  let previousFocus: HTMLElement | null = null
  let locked = false
  let inerted: HTMLElement[] = []
  let inertApplied = false
  const token = Symbol('shell-overlay')

  function focusable(): HTMLElement[] {
    const root = options.container.value
    if (!root) return []
    return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
      (node) => node.offsetParent !== null,
    )
  }

  function focusInitial(): void {
    const wanted = options.initialFocus?.()
    if (wanted) {
      wanted.focus()
      if (document.activeElement === wanted) return
    }
    focusable()[0]?.focus()
  }

  function applyInert(): void {
    if (inertApplied || !options.inertRoot) return
    const root = options.inertRoot()
    if (!root?.isConnected) return
    inerted = overlaySiblings(root)
    inertApplied = true
  }

  function clearInert(): void {
    if (!inertApplied) return
    releaseInert(inerted)
    inerted = []
    inertApplied = false
  }

  function onKeydown(event: KeyboardEvent): void {
    // A lower overlay keeps its own Escape and Tab to itself: the top one is
    // what the user sees, and it has its own handler for both. The listeners
    // run in mount order, not in open order, and the top overlay's close has
    // already taken effect by the time a later listener looks — so the Escape
    // it consumed (`preventDefault`, or the mark a dialog leaves) is what says
    // the key is spent. A menu inside the overlay spends its own Escape the
    // same way.
    if (event.defaultPrevented || spentKeys.has(event)) return
    if (!options.active() || !isTopOverlay(token)) return
    if (event.key === 'Escape') {
      event.preventDefault()
      options.onClose()
      return
    }
    if (event.key !== 'Tab') return
    const nodes = focusable()
    if (!nodes.length) {
      event.preventDefault()
      return
    }
    const root = options.container.value
    const first = nodes[0]
    const last = nodes[nodes.length - 1]
    const current = document.activeElement
    if (event.shiftKey && (current === first || !root?.contains(current))) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && (current === last || !root?.contains(current))) {
      event.preventDefault()
      first.focus()
    }
  }

  watch(
    options.active,
    (active) => {
      if (active) {
        previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
        pushOverlay(token)
        if (!locked) {
          locked = true
          lockScroll()
        }
        void nextTick(() => {
          if (!options.active()) return
          // The background guard is synchronous once the ref is mounted, so
          // focus is placed into a dialog that is already the only live region.
          applyInert()
          // An overlay that opened above this one in the same tick owns the
          // focus now.
          if (!isTopOverlay(token)) return
          focusInitial()
        })
      } else {
        // An overlay that opened above this one and is still open keeps the
        // focus; only the top one hands it back.
        const top = isTopOverlay(token)
        popOverlay(token)
        if (locked) {
          locked = false
          unlockScroll()
        }
        clearInert()
        const target = previousFocus
        previousFocus = null
        if (top && target?.isConnected) void nextTick(() => target.focus())
      }
    },
    { immediate: true },
  )

  onMounted(() => document.addEventListener('keydown', onKeydown))
  onBeforeUnmount(() => {
    document.removeEventListener('keydown', onKeydown)
    popOverlay(token)
    if (locked) {
      locked = false
      unlockScroll()
    }
    clearInert()
  })
}
