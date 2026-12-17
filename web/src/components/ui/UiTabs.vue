<script setup lang="ts" generic="T extends string | number = string">
// Tabs forwards to Arco's <a-tabs> and owns exactly what Arco 2.59 leaves out:
// the accessibility of the strip. Arco renders every tab as
// <div class="arco-tabs-tab" tabindex="0"> with no role, no aria state, one
// tab stop per tab, and a keydown handler that answers Enter alone (see
// es/tabs/tabs-tab.js), so swapping a hand-written tablist for the library's
// would be a regression for keyboard and screen-reader users. Everything below
// is therefore applied to Arco's own DOM once it has rendered: role="tab" /
// aria-selected / aria-controls / id on each tab, role="tablist" on the list,
// role="tabpanel" + aria-labelledby on each pane, a single tab stop, and
// Left/Right (Up/Down when vertical), Home, End, Enter and Space.
//
// Nothing here styles Arco: its look, its ink bar and its overflow buttons stay
// the library's own. The class names below are read from the DOM, never written
// to a stylesheet (lint-web rejects `.arco-*` selectors in every file).
//
// Panes: Arco keeps all of them mounted and hides the inactive ones with
// height:0 + overflow:hidden, which leaves them in the accessibility tree and
// still focusable — so an inactive pane gets inert + aria-hidden. When the
// content area is hidden (`hide-content`), or when the caller owns the panel
// (`panelId`), the strip controls nothing inside this component and no tab
// points at a pane that is not there.
//
// Keys are read from the DOM rather than from props, because the strip and the
// panes are two lists Arco builds on its own: each UiTabPane marks its pane
// (data-ui-tab-key on Arco's content item) and its tab (the same attribute on
// the title it renders), so an id never depends on the two lists staying in the
// same order.
// `generic` keeps Arco's own key type: a view whose tab state is a union
// ('yaml' | 'env') gets that union back from v-model, exactly as it would from
// <a-tabs> itself, instead of a string it then has to narrow again.
import { nextTick, onBeforeUnmount, onMounted, onUpdated, ref, useId, watch } from 'vue'

defineOptions({ inheritAttrs: false })

const props = defineProps<{
  activeKey?: T
  /** Accessible name of the tablist. Arco renders none of its own. */
  ariaLabel?: string
  /** id a tab gets; the default is this instance's own ui-tabs-* id. The key
   *  arrives as the string the DOM carries, so a numeric key is its digits. */
  tabId?: (key: string) => string
  /** id of the element a tab controls when that panel is not Arco's own pane. */
  panelId?: (key: string) => string | undefined
}>()
const emit = defineEmits<{ (e: 'update:activeKey', key: T): void }>()

// Arco types its key as string | number; the panes carry the caller's own key
// type, so the value is only re-typed here, never re-derived.
const forward = (key: string | number) => emit('update:activeKey', key as T)

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const tabsRef = ref<{ $el?: HTMLElement } | null>(null)
let observer: MutationObserver | null = null

const LIST = '.arco-tabs-nav-tab-list'
const TAB = '.arco-tabs-tab'
const PANE = '.arco-tabs-content-item'
const KEYED = '[data-ui-tab-key]'
const safe = (key: string) => key.replace(/[^a-zA-Z0-9_-]/g, '-')
const ownTabId = (key: string) => `ui-tabs-${uid}-tab-${safe(key)}`
const ownPanelId = (key: string) => `ui-tabs-${uid}-panel-${safe(key)}`

function put(el: HTMLElement, name: string, value: string | undefined) {
  if (value === undefined) el.removeAttribute(name)
  else if (el.getAttribute(name) !== value) el.setAttribute(name, value)
}

// Arco's rendered truth wins over the props: which tab is active and which one
// is disabled is read from the classes Arco puts on the tab, so the wrapper
// cannot drift from what the operator sees.
function sync() {
  const root = tabsRef.value?.$el
  const list = root?.querySelector<HTMLElement>(LIST)
  if (!root || !list) return
  const vertical = root.classList.contains('arco-tabs-vertical')
  put(list, 'role', 'tablist')
  put(list, 'aria-orientation', vertical ? 'vertical' : 'horizontal')
  put(list, 'aria-label', props.ariaLabel)

  const content = root.querySelector<HTMLElement>('.arco-tabs-content')
  const contentHidden = !content || content.classList.contains('arco-tabs-content-hide')
  const panes = new Map<string, HTMLElement>()
  if (!contentHidden && !props.panelId) {
    for (const pane of content!.querySelectorAll<HTMLElement>(PANE)) {
      const key = pane.dataset.uiTabKey
      if (key !== undefined) panes.set(key, pane)
    }
  }

  const tabs = Array.from(list.querySelectorAll<HTMLElement>(TAB))
  const items = tabs.map((tab) => {
    const key = tab.querySelector<HTMLElement>(KEYED)?.dataset.uiTabKey ?? ''
    const active = tab.classList.contains('arco-tabs-tab-active')
    const upstreamId = props.tabId?.(key) ?? ownTabId(key)
    return { tab, key, active, id: upstreamId }
  })

  // Panes name first, then tabs point at them. On the first sync Arco's pane
  // has no id yet, so writing aria-controls in the same pass as that id would
  // find no target and drop the reference until something else re-ran sync().
  for (const { key, active, id } of items) {
    const pane = panes.get(key)
    if (!pane) continue
    put(pane, 'role', 'tabpanel')
    put(pane, 'id', ownPanelId(key))
    put(pane, 'aria-labelledby', id)
    put(pane, 'inert', active ? undefined : '')
    put(pane, 'aria-hidden', active ? undefined : 'true')
  }

  // Roving tabindex: the selected tab is the only tab stop. If the selection
  // points at nothing (a key no pane answers to) the first enabled tab keeps
  // the strip reachable instead of dropping out of the tab order entirely.
  // A disabled selected tab is not a tab stop either: an entirely disabled
  // strip leaves the tab order instead of focusing a tab that cannot be used.
  const enabled = (tab: HTMLElement) => !tab.classList.contains('arco-tabs-tab-disabled')
  const stop = tabs.find((tab) => tab.classList.contains('arco-tabs-tab-active') && enabled(tab))
    ?? tabs.find(enabled)
  for (const { tab, key, active, id } of items) {
    put(tab, 'role', 'tab')
    put(tab, 'id', id)
    put(tab, 'aria-selected', String(active))
    put(tab, 'aria-disabled', enabled(tab) ? undefined : 'true')
    put(tab, 'tabindex', tab === stop ? '0' : '-1')
    const controlled = props.panelId?.(key) ?? (panes.has(key) ? ownPanelId(key) : undefined)
    // A reference to a panel that is not rendered would dangle, so it is only
    // written once the element really exists (a v-if panel mounts later). The
    // pane loop above has already put its id in the document on this sync.
    put(tab, 'aria-controls', controlled && document.getElementById(controlled) ? controlled : undefined)
  }
}

// Capture on the strip root, so this runs before the tab's own Arco listener
// and can take the key: Enter and Space then activate exactly once, through
// Arco's own click path (which is what keeps an uncontrolled <a-tabs> working).
function onKeydown(event: KeyboardEvent) {
  const target = event.target
  if (!(target instanceof HTMLElement)) return
  const list = target.closest<HTMLElement>(LIST)
  if (!list || !target.matches(TAB)) return
  const tabs = Array.from(list.querySelectorAll<HTMLElement>(TAB))
  const current = tabs.indexOf(target)
  if (current < 0) return
  const enabled = (tab: HTMLElement) => !tab.classList.contains('arco-tabs-tab-disabled')
  // A vertical strip answers Up/Down; Left/Right are kept because the dialog
  // that owns one used to accept all four.
  const vertical = list.closest('.arco-tabs')?.classList.contains('arco-tabs-vertical') ?? false
  const back = vertical ? ['ArrowUp', 'ArrowLeft'] : ['ArrowLeft']
  const forward = vertical ? ['ArrowDown', 'ArrowRight'] : ['ArrowRight']
  let destination: HTMLElement = target
  if (event.key === 'Home') destination = tabs.find(enabled) ?? target
  else if (event.key === 'End') destination = tabs.filter(enabled).slice(-1)[0] ?? target
  else if (back.includes(event.key) || forward.includes(event.key)) {
    // Disabled tabs are skipped, and the strip wraps, as it always has.
    const step = back.includes(event.key) ? -1 : 1
    for (let hop = 1; hop <= tabs.length; hop += 1) {
      const candidate = tabs[(((current + step * hop) % tabs.length) + tabs.length) % tabs.length]
      if (enabled(candidate)) {
        destination = candidate
        break
      }
    }
  } else if (event.key !== 'Enter' && event.key !== ' ') return
  event.preventDefault()
  event.stopPropagation()
  destination.focus()
  destination.click()
  // The click re-renders the strip; if that swapped the element, the focus
  // would otherwise stay behind on the old one.
  void nextTick(() => { if (destination.isConnected) destination.focus() })
}

onMounted(() => {
  const root = tabsRef.value?.$el
  // Capture: see onKeydown. A native listener rather than @keydown, because the
  // phase is the whole point and Arco declares no keydown event of its own.
  root?.addEventListener('keydown', onKeydown, true)
  // Arco adds its tabs after its own onMounted (it reads its children then) and
  // re-creates them when the pane list changes, so the DOM is observed instead
  // of assuming which render the strip is in. sync() never touches a class or
  // a child node, so it cannot feed this observer.
  if (root && typeof MutationObserver !== 'undefined') {
    observer = new MutationObserver(sync)
    observer.observe(root, { childList: true, subtree: true, attributes: true, attributeFilter: ['class'] })
  }
  void nextTick(sync)
})

onUpdated(() => { void nextTick(sync) })

onBeforeUnmount(() => {
  observer?.disconnect()
  observer = null
  tabsRef.value?.$el?.removeEventListener('keydown', onKeydown, true)
})

// The strip also moves when the caller (not this component) re-renders it, and
// Arco's own state does the same for an uncontrolled <a-tabs>; both end in a
// class change the observer sees, this only makes the common case immediate.
watch(() => props.activeKey, () => { void nextTick(sync) })
</script>

<template>
  <!-- Class is ours so a caller can lay the strip out without naming an Arco
       class; no rule in this layer styles it. Every other prop, event and slot
       travels through $attrs unchanged. -->
  <a-tabs
    ref="tabsRef"
    v-bind="$attrs"
    class="ui-tabs"
    :active-key="activeKey"
    @update:active-key="forward"
  >
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-tabs>
</template>
