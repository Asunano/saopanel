<script setup lang="ts">
// Textarea forwards to Arco's <a-textarea> and adds no style of its own:
// attributes, events and slots reach the official component unchanged, so this
// layer cannot drift from the shipped look.
//
// One exception is deliberate: Arco applies fallthrough attributes to the
// wrapper, so an id or aria-label written on <UiTextarea> would not name the
// control. Both leave the wrapper and reach the real <textarea> through
// Arco's own textareaAttrs. That prop is also Arco's documented way to reach
// the control, so a textarea-attrs a caller passes is kept; the id / aria-*
// written on the wrapper still wins, because that is what this wrapper exists
// for.
import { useAttrs } from 'vue'

// The Arco props are declared so a mistyped prop fails the build; the
// attribute split below still sees only what is left in $attrs.

defineOptions({ inheritAttrs: false })

const CONTROL_ATTR = /^(?:id$|aria-)/
const attrs = useAttrs()

function splitAttrs(): { wrapper: Record<string, unknown>; control: Record<string, unknown> } {
  const wrapper: Record<string, unknown> = {}
  const control: Record<string, unknown> = {}
  const own = attrs.textareaAttrs
  if (own && typeof own === 'object') Object.assign(control, own)
  for (const [name, value] of Object.entries(attrs)) {
    if (name === 'textareaAttrs') continue
    if (CONTROL_ATTR.test(name)) control[name] = value
    else wrapper[name] = value
  }
  return { wrapper, control }
}
</script>

<template>
  <a-textarea v-bind="splitAttrs().wrapper" :textarea-attrs="splitAttrs().control">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-textarea>
</template>
