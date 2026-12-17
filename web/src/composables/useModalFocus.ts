// Focus and the accessible name for the dialogs UiModal forwards to Arco's
// Modal. Both live here and not in the wrapper because the wrapper's
// <script setup> was at the 200-line budget and is meant to stay a wiring
// layer that owns geometry and nothing else. (lint-web's `arco-tag` rule reads
// every line of a file outside components/ui, comments included, so the library
// component is named without its tag here.)
//
// Arco 2.59 ships neither. Opening blurs whatever had the focus and leaves it
// on <body>, Tab walks the page behind the mask, closing never gives the focus
// back — and the title element carries no id, so a dialog that already has
// role="dialog" and aria-modal="true" still has no accessible name.
//
// Nothing here is style. The two Arco class names below are read in JS to find
// the elements this behaviour talks to; lint-web's `arco-selector` rule forbids
// them in a stylesheet only, and UiModal's stylesheet stays free of them.

import { nextTick, onBeforeUnmount, useId, watch } from 'vue'
import { isTopOverlay, markKeySpent, popOverlay, pushOverlay } from './useShellOverlay'

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

export interface ModalFocusOptions {
  /** The `data-ui-modal` marker this component puts on its own container. */
  uid: string
  /** The modal's `visible` prop. */
  visible: () => boolean
}

export interface ModalFocusHandle {
  /** Arco's `open`: the dialog has finished entering. */
  onOpen: () => void
  /** Arco's `close`: the dialog has finished leaving. */
  onClose: () => void
}

export function useModalFocus(options: ModalFocusOptions): ModalFocusHandle {
  const token = Symbol('ui-modal')
  let open = false
  let previousFocus: HTMLElement | null = null

  // Arco teleports the dialog to <body> and a page keeps a dozen hidden modals
  // mounted, so the one that belongs to this component is found by a marker on
  // its own container (unrecognised attributes land on `.arco-modal-container`,
  // next to the role and aria-modal UiModal passes) and then by Arco's own
  // dialog class inside it. The marker never reaches a stylesheet.
  function container(): HTMLElement | null {
    return document.querySelector<HTMLElement>(`[data-ui-modal="${options.uid}"]`)
  }

  function dialog(): HTMLElement | null {
    return container()?.querySelector<HTMLElement>('.arco-modal') ?? null
  }

  function focusable(root: HTMLElement): HTMLElement[] {
    return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
      (node) => node.offsetParent !== null,
    )
  }

  // One id per component instance, from Vue's own counter, so it is stable for
  // the life of the component and two dialogs on one page never share it.
  const titleId = useId()

  // The dialog needs a name and Arco's title element has no id to point at, so
  // the title gets one and the container — the element that carries
  // role="dialog" — names itself through it. Called at both moments the dialog
  // is known to exist, and written to be safe to call twice.
  function labelDialog(): void {
    const root = container()
    const box = root?.querySelector<HTMLElement>('.arco-modal') ?? null
    // A caller that names the dialog itself keeps its name: `aria-label` and
    // `aria-labelledby` travel through $attrs and land on the container next to
    // role="dialog", and overwriting them would silently rename the dialog.
    // This is also what makes a second call a no-op.
    if (!root || !box || root.hasAttribute('aria-label') || root.hasAttribute('aria-labelledby')) return
    const title = box.querySelector<HTMLElement>('.arco-modal-title')
    // `hide-title`, or no title at all: Arco renders no title element, so there
    // is nothing to point at and the dialog keeps whatever name the caller gave
    // it. An element with no text is the same case — pointing at it would give
    // the dialog an empty name, which is the very thing the audit flagged.
    // `closest` keeps a raw Arco modal nested in this dialog's body from naming
    // this dialog with its own title.
    if (!title || title.closest('.arco-modal') !== box || !title.textContent?.trim()) return
    title.id = titleId
    root.setAttribute('aria-labelledby', titleId)
  }

  // The container stays mounted after the dialog closes (Arco hides it with
  // v-show unless `unmount-on-close`), so what this composable added is taken
  // away again: the next open has to decide from scratch — the caller may have
  // switched to `hide-title` or to its own `aria-label` in between — and the id
  // must not linger on an element that is no longer this dialog's title.
  function unlabelDialog(): void {
    const root = container()
    if (!root) return
    // Only what was added here: a caller's own attribute stays untouched.
    if (root.getAttribute('aria-labelledby') === titleId) root.removeAttribute('aria-labelledby')
    const title = root.querySelector<HTMLElement>('.arco-modal-title')
    if (title?.id === titleId) title.removeAttribute('id')
  }

  function focusIntoDialog(): void {
    // A dialog that opened above this one owns the focus — also when this
    // dialog's own enter transition finishes afterwards, because Arco then blurs
    // whatever is focused outside it and emits `open`.
    if (!isTopOverlay(token)) return
    const root = dialog()
    // A caller that already put the focus inside keeps it: a handler on `open`,
    // ApprovalModal's deny button, a browser that honoured `autofocus` by itself.
    // Arco has just blurred everything outside, so anything still focused here
    // was put here on purpose.
    if (!root || root.contains(document.activeElement)) return
    // `autofocus` is an instruction, not a hope: a browser only follows it for an
    // element inserted while nothing is focused, and a dialog opens from a
    // focused trigger. So the caller's own choice comes first, and it only falls
    // through when that element cannot take the focus.
    const wanted = root.querySelector<HTMLElement>('[autofocus]')
    if (wanted) {
      wanted.focus()
      if (document.activeElement === wanted) return
    }
    const first = focusable(root)[0]
    if (first) {
      first.focus()
      return
    }
    // A dialog with nothing to focus (a notice, a busy form) still has to take
    // the keyboard away from the page, so the dialog box itself takes it.
    root.tabIndex = -1
    root.focus()
  }

  function onKeydown(event: KeyboardEvent): void {
    // Only the top overlay owns the keyboard: a dialog opened over another
    // dialog or over a shell overlay is the one the user is in.
    if (!isTopOverlay(token)) return
    if (event.key === 'Escape') {
      // Arco closes this dialog on Escape without stopping the event, and a
      // shell overlay under it listens later in the same event — by then the
      // dialog is gone and that overlay would look like the top one.
      markKeySpent(event)
      return
    }
    if (event.key !== 'Tab') return
    const root = dialog()
    if (!root) return
    const nodes = focusable(root)
    const current = document.activeElement
    const inside = root.contains(current)
    if (!nodes.length) {
      event.preventDefault()
      if (!inside) focusIntoDialog()
      return
    }
    const first = nodes[0]
    const last = nodes[nodes.length - 1]
    if (event.shiftKey && (current === first || !inside)) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && (current === last || !inside)) {
      event.preventDefault()
      first.focus()
    }
  }

  function activate(): void {
    if (open) return
    open = true
    const active = document.activeElement
    previousFocus = active instanceof HTMLElement && active !== document.body ? active : null
    pushOverlay(token)
    document.addEventListener('keydown', onKeydown, true)
    // The name goes on before the focus does, so a screen reader that follows
    // the focus into the dialog reads the dialog's name, not "dialog".
    void nextTick(() => {
      // A dialog closed before its first frame must not name or focus a
      // container that is already leaving.
      if (!open) return
      labelDialog()
      focusIntoDialog()
    })
  }

  // The element that had the focus can be gone by the time the dialog closes: a
  // menu item whose menu closed behind the dialog is still in the document but
  // hidden, so focus() on it does nothing. The control that owns that popup —
  // the one whose `aria-controls` names one of its ancestors — is where the
  // keyboard user lands then, instead of on <body>.
  function returnFocus(target: HTMLElement): void {
    target.focus()
    if (document.activeElement === target) return
    for (let node = target.parentElement; node; node = node.parentElement) {
      const owner = node.id
        ? document.querySelector<HTMLElement>(`[aria-controls="${node.id}"]`)
        : null
      if (owner) {
        owner.focus()
        return
      }
    }
  }

  function deactivate(): void {
    if (!open) return
    open = false
    document.removeEventListener('keydown', onKeydown, true)
    unlabelDialog()
    // Something opened over this dialog and is still open: the focus belongs
    // there, not to the page behind it.
    const top = isTopOverlay(token)
    popOverlay(token)
    const target = previousFocus
    previousFocus = null
    if (top && target?.isConnected) returnFocus(target)
  }

  // Arco renders the dialog after the wrapper's first tick (its ClientOnly
  // wrapper, a slot that arrives late), so `open` — emitted once the dialog has
  // finished entering — is the second chance to name it and place the focus.
  function onOpen(): void {
    activate()
    labelDialog()
    focusIntoDialog()
  }

  function onClose(): void {
    deactivate()
  }

  watch(
    options.visible,
    (visible) => (visible ? activate() : deactivate()),
    { immediate: true },
  )

  onBeforeUnmount(deactivate)

  return { onOpen, onClose }
}
