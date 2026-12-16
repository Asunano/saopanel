// Keyboard navigation for Arco's dropdown, which ships none.
//
// Arco's Dropdown positions, teleports and closes its popup, but its options
// are plain <li> elements: no role, no tabindex, no key handling. Every menu
// that uses it therefore wires the same roving focus on top — open focuses the
// first option, the arrows move (and wrap), Home/End jump, Enter/Space
// activate, Escape closes and gives the focus back, Tab leaves from the opener.
// This composable is that wiring, once, so the four menus cannot drift apart.
//
// A menu keeps its own popup flag, its trigger and its actions; it passes the
// three things the wiring needs — which elements count as options, whether the
// popup is open, and how to close it — and nothing of its own business logic.
import { nextTick } from 'vue'

export interface DropdownKeyboardOptions {
  /**
   * CSS selector for the focusable options inside the popup, in DOM order.
   * A menu that marks a disabled option with `aria-disabled="true"` appends
   * `:not([aria-disabled="true"])` so the arrows step over it.
   */
  optionSelector: string
  /** Whether the popup is open right now. */
  isOpen: () => boolean
  /**
   * Closes the popup. `restoreFocus` also hands the focus back to whatever
   * opened it: Escape needs both, and so does Tab, which lets the browser
   * continue from there instead of from the popup at the end of <body>.
   */
  close: (restoreFocus: boolean) => void
  /**
   * What Enter and Space do. Defaults to a synthetic click on the keydown
   * target, which is the option that has the focus.
   */
  activate?: (event: KeyboardEvent) => void
}

export interface DropdownKeyboard {
  /** Keydown handler for the popup element: ArrowUp/ArrowDown/Home/End, Enter/Space, Escape, Tab. */
  onMenuKeydown: (event: KeyboardEvent) => void
  /**
   * Focuses the first option of the popup the menu opens. Call it when the
   * popup flag turns true; it waits for the popup to render first.
   */
  focusFirst: (popup: () => ParentNode | null) => void
  /**
   * Focuses the option at `index`, wrapping around; a negative index counts
   * from the end, so `-1` is the last option. An empty list does nothing.
   */
  focusAt: (root: ParentNode | null, index: number) => void
}

function clickTarget(event: KeyboardEvent): void {
  ;(event.target as HTMLElement).click()
}

export function useDropdownKeyboard(options: DropdownKeyboardOptions): DropdownKeyboard {
  const { optionSelector, isOpen, close, activate = clickTarget } = options

  function enabled(root: ParentNode | null): HTMLElement[] {
    return Array.from(root?.querySelectorAll<HTMLElement>(optionSelector) ?? [])
  }

  function focusAt(root: ParentNode | null, index: number): void {
    const list = enabled(root)
    if (!list.length) return
    list[(index + list.length) % list.length]?.focus()
  }

  function focusFirst(popup: () => ParentNode | null): void {
    if (!isOpen()) return
    // The popup is teleported to <body> and renders one tick after the flag
    // flips, so the options only exist after that tick.
    void nextTick(() => focusAt(popup(), 0))
  }

  function onMenuKeydown(event: KeyboardEvent): void {
    // A menu that keeps its popup mounted (unmount-on-close=false) must not
    // answer keys while it is closed.
    if (!isOpen()) return
    const root = event.currentTarget as HTMLElement
    const list = enabled(root)
    const index = list.indexOf(document.activeElement as HTMLElement)
    if (event.key === 'Escape') {
      event.preventDefault()
      close(true)
    } else if (event.key === 'ArrowDown') {
      event.preventDefault()
      focusAt(root, index + 1)
    } else if (event.key === 'ArrowUp') {
      event.preventDefault()
      focusAt(root, index - 1)
    } else if (event.key === 'Home') {
      event.preventDefault()
      focusAt(root, 0)
    } else if (event.key === 'End') {
      event.preventDefault()
      focusAt(root, list.length - 1)
    } else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      activate(event)
    } else if (event.key === 'Tab') {
      // No preventDefault: the focus goes back to the opener and the browser's
      // own Tab continues from the row, not from the popup.
      close(true)
    }
  }

  return { onMenuKeydown, focusFirst, focusAt }
}
