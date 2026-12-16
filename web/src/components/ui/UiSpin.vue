<script setup lang="ts">
// Spin forwards to Arco's <a-spin> and finishes the status contract Arco 2.59 only half ships. What
// Arco renders is a <div> holding an icon and an optional tip, with no role and no live region, so
// "正在读取…" is as silent to a screen reader as the icon is.
//
// * A spinner on its own is the status message: role="status" and aria-live="polite" go on Arco's own
//   root, so the tip is announced when it appears or when its text changes. A caller that names the
//   region itself (role / aria-live through $attrs) keeps its own.
// * A spinner that wraps content is not a status message — the content would sit inside the live
//   region and every change to it would be read out — so there the region is the mask Arco draws over
//   the content while it loads, which is the one element that exists only while there is something to
//   announce.
//
// Everything else is Arco's: no props of its own, no styles, no defaults. Attributes, events and slots
// reach the official component unchanged, so this layer cannot drift from the shipped look.
import { nextTick, onBeforeUnmount, onMounted, ref, useSlots } from 'vue'

defineOptions({ inheritAttrs: false })

const slots = useSlots()
const root = ref<{ $el?: HTMLElement } | null>(null)
let observer: MutationObserver | null = null

// Arco creates the mask when `loading` turns true and drops it again when it turns false.
const MASK = '.arco-spin-mask'

function mark(target: HTMLElement | null) {
  if (!target) return
  if (!target.hasAttribute('role')) target.setAttribute('role', 'status')
  if (!target.hasAttribute('aria-live')) target.setAttribute('aria-live', 'polite')
}

function sync() {
  const el = root.value?.$el
  if (!el) return
  if (!slots.default) {
    mark(el)
    return
  }
  mark(el.querySelector<HTMLElement>(MASK))
}

onMounted(() => {
  const el = root.value?.$el
  if (!el) return
  // Child list only: this wrapper's own attribute writes must not queue another sync.
  observer = new MutationObserver(() => void nextTick(sync))
  observer.observe(el, { childList: true, subtree: true })
  void nextTick(sync)
})
onBeforeUnmount(() => observer?.disconnect())
</script>

<template>
  <a-spin ref="root" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-spin>
</template>
