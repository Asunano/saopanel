<script setup lang="ts">
// Progress forwards to Arco's <a-progress> and adds no style of its own:
// attributes, events and slots reach the official component unchanged, so this
// layer cannot drift from the shipped look.
//
// One exception is deliberate. Arco puts `role="progressbar"` on an inner
// wrapper, reports the 0–1 ratio as `aria-valuenow` against
// `aria-valuemax="100"` (a screen reader reads "0.95 / 100"), and drops the
// caller's `aria-label` on the root element, which has no role. The wrapper
// therefore gives the bar a readable value and mirrors the label onto it.
import { nextTick, onMounted, onUpdated, ref } from 'vue'

defineOptions({ inheritAttrs: false })

const root = ref<{ $el?: HTMLElement } | null>(null)

function syncBar() {
  const el = root.value?.$el
  const bar = el?.querySelector<HTMLElement>('[role="progressbar"]')
  if (!bar) return
  const label = el?.getAttribute('aria-label')
  if (label && !bar.getAttribute('aria-label')) bar.setAttribute('aria-label', label)
  const now = Number(bar.getAttribute('aria-valuenow'))
  if (Number.isFinite(now)) bar.setAttribute('aria-valuetext', `${Math.round(now * 100)}%`)
}

onMounted(() => {
  void nextTick(syncBar)
})
onUpdated(() => {
  void nextTick(syncBar)
})
</script>

<template>
  <a-progress ref="root" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-progress>
</template>
