<script setup lang="ts">
// Breadcrumb forwards to Arco's <a-breadcrumb> and adds the two things a breadcrumb needs and Arco 2.59
// does not put on it: the landmark (Arco renders <div role="list"> with role="listitem" items and
// aria-hidden separators, which is the list; the <nav> here says this list is a trail of places) and the
// current page (aria-current="page" on the last crumb, as the shell breadcrumb does). `label` names the
// landmark.
//
// The crumbs come through the slot, so the trail changes without this component re-rendering (the slot
// renders in Arco's update, not in this one): a MutationObserver keeps the marker on the last crumb.
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'

defineOptions({ inheritAttrs: false })


const props = withDefaults(defineProps<{ label?: string }>(), { label: '面包屑' })
const root = ref<HTMLElement | null>(null)
let observer: MutationObserver | null = null

function sync() {
  const el = root.value
  if (!el) return
  el.querySelectorAll('[aria-current]').forEach((node) => node.removeAttribute('aria-current'))
  // Items Arco hides for max-count are not rendered, so the last one in the DOM is always the current page.
  const items = el.querySelectorAll<HTMLElement>('[role="listitem"]')
  const last = items[items.length - 1]
  if (!last) return
  // The marker belongs on the link the operator lands on, as the breadcrumb pattern has it; an item that
  // is plain text keeps it itself.
  const link = last.querySelector<HTMLElement>('a[href], [role="link"]')
  ;(link ?? last).setAttribute('aria-current', 'page')
}

onMounted(() => {
  const el = root.value
  if (!el) return
  // Child list only: this wrapper's own attribute writes must not queue another sync.
  observer = new MutationObserver(() => void nextTick(sync))
  observer.observe(el, { childList: true, subtree: true })
  void nextTick(sync)
})
onBeforeUnmount(() => observer?.disconnect())
</script>

<template>
  <nav ref="root" :aria-label="label">
    <a-breadcrumb v-bind="$attrs">
      <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
        <slot :name="slotName" v-bind="slotProps ?? {}" />
      </template>
    </a-breadcrumb>
  </nav>
</template>
