<script setup lang="ts">
// Card forwards to Arco's <a-card>. The look — bg-2 on the fill-2 canvas,
// square corners, no shadow, `bordered` only when a page asks for it — is
// Arco's own, so there is no card rule in styles.css to drift from.
//
// Two layout switches exist because a fill page needs them on every card it
// stacks: `flush` removes the body padding, `fill` turns the body into the
// flex column that lets its content own the height. Both are expressed through
// Arco's own `bodyStyle` prop, so no page has to reach into the card's DOM.
// `body-style` is a card prop of its own, so an object a caller passes is kept
// and the two switches are layered on top of it instead of replacing it.
// `hoverable` is forwarded to the card's own prop: Arco already ships the hover
// elevation, and only cards that navigate somewhere should light up.
import { computed, useAttrs, type CSSProperties } from 'vue'

const props = withDefaults(
  defineProps<{ hoverable?: boolean; flush?: boolean; fill?: boolean }>(),
  { hoverable: false, flush: false, fill: false },
)

defineOptions({ inheritAttrs: false })

const attrs = useAttrs()

const bodyStyle = computed<CSSProperties | undefined>(() => {
  const own = attrs.bodyStyle ?? attrs['body-style']
  const base = own && typeof own === 'object' ? (own as CSSProperties) : undefined
  if (!props.flush && !props.fill) return base
  return {
    ...base,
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
    class="ui-card"
    :hoverable="hoverable"
    :body-style="bodyStyle"
  >
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-card>
</template>
