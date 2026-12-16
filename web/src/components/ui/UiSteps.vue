<script setup lang="ts">
// Steps forwards to Arco's <a-steps> and gives the strip the list semantics Arco 2.59 omits: role="list"
// on the strip, role="listitem" on every step, and aria-current="step" on the step Arco counts as current.
// That is what a plain <ol> of steps reported before the strip moved to Arco.
//
// The state of a step (wait / process / finish / error) is colour and icon in Arco, so it stays whatever
// text the caller renders inside the step. `current` is a prop only so the wrapper can mark the current
// step; it is handed to <a-steps> unchanged.
//
// The steps come through the slot, so the strip changes without this component re-rendering: a
// MutationObserver marks whatever is drawn.
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'

defineOptions({ inheritAttrs: false })


const props = defineProps<{ current?: number }>()
const root = ref<{ $el?: HTMLElement } | null>(null)
let observer: MutationObserver | null = null

function sync() {
  const el = root.value?.$el
  if (!el) return
  el.setAttribute('role', 'list')
  el.querySelectorAll<HTMLElement>('.arco-steps-item').forEach((item, index) => {
    item.setAttribute('role', 'listitem')
    // Arco numbers its steps from 1, in the DOM order used here.
    if (props.current !== undefined && props.current === index + 1) {
      item.setAttribute('aria-current', 'step')
    } else {
      item.removeAttribute('aria-current')
    }
  })
}

onMounted(() => {
  const el = root.value?.$el
  if (!el) return
  // The current step is the one Arco gives its active class, so that class is the signal to re-mark.
  observer = new MutationObserver(() => void nextTick(sync))
  observer.observe(el, { childList: true, subtree: true, attributes: true, attributeFilter: ['class'] })
  void nextTick(sync)
})
onBeforeUnmount(() => observer?.disconnect())
</script>

<template>
  <a-steps ref="root" :current="current" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-steps>
</template>
