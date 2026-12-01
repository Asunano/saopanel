// Focus trap, Escape close, focus return and body scroll lock for the two shell
// overlays. A module-level counter keeps two overlays from restoring the wrong
// overflow value when one closes the other.

import { nextTick, onBeforeUnmount, onMounted, watch, type Ref } from 'vue'

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

let lockCount = 0
let originalOverflow = ''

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

export interface ShellOverlayOptions {
  active: () => boolean
  container: Ref<HTMLElement | null>
  onClose: () => void
  initialFocus?: () => HTMLElement | null | undefined
}

export function useShellOverlay(options: ShellOverlayOptions): void {
  let previousFocus: HTMLElement | null = null
  let locked = false

  function focusable(): HTMLElement[] {
    const root = options.container.value
    if (!root) return []
    return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
      (node) => node.offsetParent !== null,
    )
  }

  function onKeydown(event: KeyboardEvent): void {
    if (!options.active()) return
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
        if (!locked) {
          locked = true
          lockScroll()
        }
        void nextTick(() => {
          const target = options.initialFocus?.() ?? focusable()[0]
          target?.focus()
        })
      } else {
        if (locked) {
          locked = false
          unlockScroll()
        }
        const target = previousFocus
        previousFocus = null
        if (target?.isConnected) void nextTick(() => target.focus())
      }
    },
    { immediate: true },
  )

  onMounted(() => document.addEventListener('keydown', onKeydown))
  onBeforeUnmount(() => {
    document.removeEventListener('keydown', onKeydown)
    if (locked) {
      locked = false
      unlockScroll()
    }
  })
}
