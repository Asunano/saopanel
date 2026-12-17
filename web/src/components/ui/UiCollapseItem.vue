<script setup lang="ts">
// CollapseItem forwards to Arco's <a-collapse-item> and completes the disclosure contract Arco 2.59 only
// half ships, so the wrapper is at least what a native details element gave the panel:
//
// * Arco's header is a <div role="button" tabindex="0" aria-expanded> with a click handler and no key
//   handler: Tab reaches it, Enter and Space do nothing. The keydown below turns both into the same
//   click, which is how a summary behaves.
// * The header and its region are tied together the way an accordion needs: the header names the panel
//   it controls, the panel is named by its header.
//
// `value` is the item's key: Arco identifies an open item by the vnode key of its <a-collapse-item>, and
// a vnode key cannot be forwarded through $attrs. The panel is drawn through the slot, so a
// MutationObserver re-ties it when it is created again (destroy-on-hide).
import { nextTick, onBeforeUnmount, onMounted, ref, useId } from 'vue'

defineOptions({ inheritAttrs: false })


const props = defineProps<{ value: string | number }>()

const root = ref<{ $el?: HTMLElement } | null>(null)
const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
let observer: MutationObserver | null = null

function sync() {
  const el = root.value?.$el
  const header = el?.querySelector<HTMLElement>('.arco-collapse-item-header')
  const panel = el?.querySelector<HTMLElement>('.arco-collapse-item-content')
  if (!header || !panel) return
  header.id = `${uid}-header`
  panel.id = `${uid}-panel`
  header.setAttribute('aria-controls', panel.id)
  panel.setAttribute('aria-labelledby', header.id)
}

// Interactive content placed in the header (a link, button, input or a
// focusable extra) handles its own Enter and Space; the header must not
// swallow those keys.
const INTERACTIVE = 'a[href], button, input, select, textarea, summary, [tabindex], [contenteditable], [role="button"], [role="link"], [role="checkbox"], [role="switch"], [role="tab"]'

function onKeydown(event: KeyboardEvent) {
  if (event.defaultPrevented) return
  const target = event.target
  if (!(target instanceof Element) || event.altKey || event.ctrlKey || event.metaKey) return
  const header = target.closest<HTMLElement>('.arco-collapse-item-header')
  if (!header || (event.key !== 'Enter' && event.key !== ' ')) return
  const child = target.closest(INTERACTIVE)
  if (child && child !== header) return
  // Space would scroll the page and Enter would reach a form's default button; the click is Arco's own
  // toggle, so a disabled item still does nothing.
  event.preventDefault()
  header.click()
}

onMounted(() => {
  const el = root.value?.$el
  if (!el) return
  observer = new MutationObserver(() => void nextTick(sync))
  observer.observe(el, { childList: true, subtree: true })
  void nextTick(sync)
})
onBeforeUnmount(() => observer?.disconnect())
</script>

<template>
  <a-collapse-item ref="root" :key="value" v-bind="$attrs" @keydown="onKeydown">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-collapse-item>
</template>
