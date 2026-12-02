<script setup lang="ts">
// Card forwards to Arco's <a-card> and marks the surface so the shared
// depth/radius strategy lives in one stylesheet.
//
// Two layout switches exist because a fill page needs them on every card it
// stacks: `flush` removes the body padding, `fill` turns the body into the
// flex column that lets its content own the height. Both are expressed through
// Arco's own `bodyStyle` prop, so no page has to reach into the card's DOM.
// `hoverable` stays opt-in: only cards that navigate somewhere should lift.
import { computed } from 'vue'

const props = withDefaults(
  defineProps<{ hoverable?: boolean; flush?: boolean; fill?: boolean }>(),
  { hoverable: false, flush: false, fill: false },
)

defineOptions({ inheritAttrs: false })

const bodyStyle = computed(() => {
  if (!props.flush && !props.fill) return undefined
  return {
    ...(props.flush ? { padding: '0' } : {}),
    ...(props.fill
      ? {
          display: 'flex',
          flex: '1 1 auto',
          flexDirection: 'column',
          minWidth: '0',
          minHeight: '0',
        }
      : {}),
  }
})
</script>

<template>
  <a-card
    v-bind="$attrs"
    :class="['ui-card', { 'ui-card-hover': hoverable }]"
    :body-style="bodyStyle"
  >
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-card>
</template>
