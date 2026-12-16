<script setup lang="ts">
// Badge forwards to Arco's <a-badge> and gives the mark the one thing Arco 2.59 leaves out: a name.
// What Arco renders for the mark is a plain <span> — a dot has no text at all, and a count is a bare
// number — so nothing says what the mark is for. `label` is that name: the wrapper writes role="img"
// and the label onto whichever mark Arco drew.
//
// Nothing else changes: no styles, and every other prop, event and slot reaches the official component
// unchanged, so this layer cannot drift from the shipped look.
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'

defineOptions({ inheritAttrs: false })


const props = defineProps<{ label: string }>()

const root = ref<{ $el?: HTMLElement } | null>(null)
let observer: MutationObserver | null = null

// Every shape Arco's getDot() can return, read from its own classes so the wrapper follows what is drawn.
const MARK = [
  '.arco-badge-dot',
  '.arco-badge-number',
  '.arco-badge-text',
  '.arco-badge-status-wrapper',
  '.arco-badge-custom-dot',
].join(', ')

function sync() {
  const el = root.value?.$el
  const mark = el?.querySelector<HTMLElement>(MARK)
  if (!mark) return
  mark.setAttribute('role', 'img')
  mark.setAttribute('aria-label', props.label)
}

onMounted(() => {
  const el = root.value?.$el
  if (!el) return
  // Arco swaps one mark for another when count / dot / status change, so the name follows the DOM.
  // Child list only: this wrapper's own attribute writes must not queue another sync.
  observer = new MutationObserver(() => void nextTick(sync))
  observer.observe(el, { childList: true, subtree: true })
  void nextTick(sync)
})
onBeforeUnmount(() => observer?.disconnect())
</script>

<template>
  <a-badge ref="root" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-badge>
</template>
