// Label ↔ control association for Arco's form item, which ships none.
//
// Arco 2.59 renders a form item as two columns: a <label
// class="arco-form-item-label"> on the left, the control on the right. The
// label carries no `for` and wraps nothing, so it is decoration — every field
// in the panel has a visible label that names no control. This composable
// links the two once the DOM exists, and only where the link is valid HTML:
//
//   <input> / <textarea>   label[for] → the control's id (generated if it has none)
//   Arco switch            control[aria-labelledby] → the label's id
//   Arco select            the readonly <input> inside it, aria-labelledby → the label's id
//
// `for` is not used for the last two on purpose: a label activates whatever it
// points at, so `for` on a switch would make a click on the label toggle it and
// `for` on a select would open the dropdown — behaviour no form in the panel
// has today. aria-labelledby gives the control its name without that.
//
// Everything else is left exactly as it was: a checkbox, radio, slider, date
// picker or native <select> (which of them a label describes is a guess), a
// form item holding several controls, a control the caller already named, and
// the form items that have no label to give (no-style, hide-label, an empty
// label, a custom #label slot). The pure decision is exported so a check can
// ask why an item was left alone.
//
// When to run: on mount, and after every change to the form item's own DOM.
// onUpdated is not enough for the second half. A slot is re-rendered by the
// component that renders it — Arco's form item, not the component that wrote
// the slot — so a v-if that swaps the control, or an id bound to state, changes
// the DOM under a form item that never re-rendered itself. A MutationObserver
// on the form item's root sees those changes wherever they come from.

import { onBeforeUnmount, onMounted, onUpdated, useAttrs, useId, useSlots, type Ref } from 'vue'

/** Why a form item was left untouched. Each reason is a deliberate "do nothing". */
export type FormItemSkipReason =
  | 'no-style'
  | 'hide-label'
  | 'label-slot'
  | 'empty-label'
  | 'not-a-form-item'
  | 'no-label'
  | 'no-content'
  | 'no-control'
  | 'multiple-controls'
  | 'unsupported-control'
  | 'already-named'
  | 'id-conflict'
  | 'label-has-for'

/** The two ids one form item may generate: for its control and for its label. */
export interface FormItemIds {
  control: string
  label: string
}

export type FormItemLink =
  | {
      kind: 'for'
      label: HTMLLabelElement
      control: HTMLInputElement | HTMLTextAreaElement
      id: string
      /** Whether `id` is generated here, rather than already on the control. */
      ownId: boolean
    }
  | {
      kind: 'labelledby'
      label: HTMLLabelElement
      control: HTMLElement
      labelId: string
      /** Whether `labelId` is generated here, rather than already on the label. */
      ownLabelId: boolean
    }
  | { kind: 'skip'; reason: FormItemSkipReason }

// The text-like <input> types. Each is a labelable element that takes a typed
// value, so label[for] → id is what a native form would do. The others are
// left alone: a checkbox or radio already sits inside Arco's own <label>, a
// hidden input is not labelable at all, and file / range / color / button
// inputs are not fields a form item's label can be assumed to describe.
const TEXT_INPUT_TYPES = new Set([
  'text',
  'password',
  'email',
  'number',
  'search',
  'tel',
  'url',
  'date',
  'time',
  'datetime-local',
  'month',
  'week',
])

// What counts as a control when looking for the one a label names: elements
// that hold a value and need a name. A plain <button> is not on the list — it
// is named by its own text, and "copy" or "generate" next to a field is an
// action, not the thing the label describes.
const CONTROL_SELECTOR = 'input, textarea, select, button[role="switch"]'

const ITEM = '-form-item'

const skip = (reason: FormItemSkipReason): FormItemLink => ({ kind: 'skip', reason })

// The columns of this form item. The prefix is read from the root's own
// `<prefix>-form-item` class instead of being hard-coded, so a ConfigProvider
// prefix could not silently break the lookup; a class that does not own a
// content column is not the one. The label column is optional: hide-label
// renders the item without it.
function columns(root: HTMLElement): { prefix: string; labelCol: HTMLElement | null; wrapperCol: HTMLElement } | null {
  const children = [...root.children]
  const column = (name: string): HTMLElement | undefined =>
    children.find((el): el is HTMLElement => el instanceof HTMLElement && el.classList.contains(name))
  for (const name of root.classList) {
    if (!name.endsWith(ITEM)) continue
    const wrapperCol = column(`${name}-wrapper-col`)
    if (wrapperCol) {
      return { prefix: name.slice(0, -ITEM.length), labelCol: column(`${name}-label-col`) ?? null, wrapperCol }
    }
  }
  return null
}

// A caller that named the control itself keeps that name.
function isNamed(el: Element): boolean {
  return el.hasAttribute('aria-label') || el.hasAttribute('aria-labelledby')
}

function labelledBy(label: HTMLLabelElement, control: HTMLElement, ids: FormItemIds): FormItemLink {
  // aria-labelledby needs the label to have an id; one is generated only when
  // the label has none.
  return { kind: 'labelledby', label, control, labelId: label.id || ids.label, ownLabelId: !label.id }
}

/**
 * Decide how `root`'s label and control belong together, without touching the
 * DOM. `label` is the form item's `label` attribute; `ids` are this item's two
 * generated ids.
 */
export function resolveFormItemLink(root: unknown, label: unknown, ids: FormItemIds): FormItemLink {
  // no-style renders the slot alone, so its root is the slot's first node.
  if (!(root instanceof HTMLElement)) return skip('not-a-form-item')
  const cols = columns(root)
  if (!cols) return skip('not-a-form-item')
  const { prefix, labelCol, wrapperCol } = cols

  // The label is looked up inside this item's own label column, so a form item
  // nested in the content can never hand over its label.
  const labelEl = labelCol?.querySelector(`.${prefix}${ITEM}-label`)
  // hide-label renders no label column at all, and label-component can render
  // something that is not a <label> — `for` would mean nothing on either.
  if (!(labelEl instanceof HTMLLabelElement)) return skip('no-label')
  // A `for` that is already on the label came from the caller (label-attrs):
  // that association is theirs and is not overwritten.
  if (labelEl.hasAttribute('for')) return skip('label-has-for')
  // An empty label names nothing, and a required asterisk or a colon does not
  // turn it into a name.
  if (label === undefined || label === null || String(label).trim() === '') return skip('empty-label')

  const content = wrapperCol.querySelector(`.${prefix}${ITEM}-content`)
  if (!(content instanceof HTMLElement)) return skip('no-content')

  // A control inside a nested form item belongs to that item, and a hidden
  // input is not a control anyone can name.
  const candidates = [...content.querySelectorAll<HTMLElement>(CONTROL_SELECTOR)].filter(
    (el) =>
      el.closest(`.${prefix}${ITEM}`) === root &&
      !(el instanceof HTMLInputElement && el.type === 'hidden'),
  )
  if (candidates.length === 0) return skip('no-control')
  // One label cannot name two controls: which of them it describes is a guess,
  // so an item holding several is left as it was.
  if (candidates.length > 1) return skip('multiple-controls')
  const control = candidates[0]

  const selectRoot = control.closest(`.${prefix}-select`)
  if (selectRoot) {
    // UiSelect: its id / aria-* land on the outer <span class="arco-select">,
    // which is not labelable; the control is the readonly <input> inside it.
    if (isNamed(selectRoot) || isNamed(control)) return skip('already-named')
    return labelledBy(labelEl, control, ids)
  }

  if (control instanceof HTMLButtonElement) {
    // UiSwitch: the root is <button role="switch">, which aria names directly.
    if (isNamed(control) || control.labels?.length) return skip('already-named')
    return labelledBy(labelEl, control, ids)
  }

  if (control instanceof HTMLInputElement || control instanceof HTMLTextAreaElement) {
    if (control instanceof HTMLInputElement && !TEXT_INPUT_TYPES.has(control.type)) {
      return skip('unsupported-control')
    }
    // `labels` covers both a <label for> written elsewhere and a <label> that
    // wraps the control: either way it already has a name.
    if (isNamed(control) || control.labels?.length) return skip('already-named')
    // An id the control already has is used as it is — unless an earlier
    // element in the document carries the same one, in which case `for` would
    // resolve to that element and not to this control.
    if (control.id && document.getElementById(control.id) !== control) return skip('id-conflict')
    return { kind: 'for', label: labelEl, control, id: control.id || ids.control, ownId: !control.id }
  }

  // A native <select>, and anything a future selector matches.
  return skip('unsupported-control')
}

// What a run wrote, so the next one can take exactly that back.
interface Applied {
  label: HTMLLabelElement
  control: HTMLElement
  attribute: 'for' | 'aria-labelledby'
  value: string
  /** Ids this run generated; null when the element already had one. */
  controlId: string | null
  labelId: string | null
}

function apply(link: FormItemLink): Applied | null {
  if (link.kind === 'skip') return null
  if (link.kind === 'for') {
    if (link.ownId) link.control.setAttribute('id', link.id)
    link.label.setAttribute('for', link.id)
    return {
      label: link.label,
      control: link.control,
      attribute: 'for',
      value: link.id,
      controlId: link.ownId ? link.id : null,
      labelId: null,
    }
  }
  if (link.ownLabelId) link.label.setAttribute('id', link.labelId)
  link.control.setAttribute('aria-labelledby', link.labelId)
  return {
    label: link.label,
    control: link.control,
    attribute: 'aria-labelledby',
    value: link.labelId,
    controlId: null,
    labelId: link.ownLabelId ? link.labelId : null,
  }
}

// Take back what the previous run wrote, and only that: a value that changed in
// the meantime is the caller's and stays. This runs before every fresh
// decision, because a `for` left behind would point at a control that is gone
// (a v-if swapped it for another one).
function undo(applied: Applied | null): null {
  if (!applied) return null
  const written = applied.attribute === 'for' ? applied.label : applied.control
  if (written.getAttribute(applied.attribute) === applied.value) {
    written.removeAttribute(applied.attribute)
  }
  if (applied.controlId && applied.control.id === applied.controlId) applied.control.removeAttribute('id')
  if (applied.labelId && applied.label.id === applied.labelId) applied.label.removeAttribute('id')
  return null
}

function rootOf(item: unknown): unknown {
  return (item as { $el?: unknown } | null | undefined)?.$el
}

// The attributes that can change a decision: an id a caller binds to state, a
// `for` a caller puts on the label, an aria name a caller adds, and the input
// type that says whether the control is one this composable names. Class and
// style changes (a focus ring, an auto-sized textarea) are not watched, so
// typing does not run a sync.
const WATCHED_ATTRIBUTES = ['id', 'for', 'aria-label', 'aria-labelledby', 'type']

/**
 * Keep the label of one Arco form item and its control linked, on mount and
 * after every change to its DOM. `item` is the template ref of that form item.
 */
export function useFormItemLabel(item: Ref<unknown>): void {
  const attrs = useAttrs()
  const slots = useSlots()
  const uid = useId()
  // useId is unique per app, and the prefix keeps these ids apart from any
  // other useId() in the tree and from ids a caller writes by hand.
  const ids: FormItemIds = { control: `ui-form-item-${uid}`, label: `ui-form-item-${uid}-label` }
  let applied: Applied | null = null
  let observer: MutationObserver | null = null

  // A bare `no-style` / `hide-label` in a template arrives as "" here: Vue
  // casts an empty string to true only for a declared Boolean prop, and this
  // wrapper declares none.
  const flag = (value: unknown) => value !== undefined && value !== null && value !== false

  function sync(): void {
    // Detach first. This run's own writes (id / for / aria-labelledby) would
    // otherwise come back as records and run it again, and disconnecting also
    // drops the records of anything that changed before this run.
    observer?.disconnect()
    applied = undo(applied)
    const root = rootOf(item.value)
    if (
      // no-style: Arco renders the slot alone — no label, no content column.
      flag(attrs.noStyle) ||
      flag(attrs['no-style']) ||
      // hide-label: there is nothing visible to name the control with.
      flag(attrs.hideLabel) ||
      flag(attrs['hide-label']) ||
      // A #label slot can hold anything — markup, an icon, a button — so what
      // it says, and whether it is a name at all, is not something to guess.
      slots.label ||
      !(root instanceof HTMLElement)
    ) {
      return
    }
    applied = apply(resolveFormItemLink(root, attrs.label, ids))
    // Every change that can break a link happens inside this one element: the
    // control is swapped or removed, its id changes, the caller names it, the
    // label column appears or goes.
    observer ??= new MutationObserver(() => sync())
    observer.observe(root, { childList: true, subtree: true, attributes: true, attributeFilter: WATCHED_ATTRIBUTES })
  }

  // Mount and update only: on the server neither runs, so the markup that is
  // hydrated is exactly the markup Arco rendered. The update hook is here for
  // the one change the observer cannot see — a prop that replaces the root
  // element itself (no-style switching on) leaves the old root detached.
  onMounted(sync)
  onUpdated(sync)
  onBeforeUnmount(() => observer?.disconnect())
}
