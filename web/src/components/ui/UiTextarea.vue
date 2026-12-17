<script setup lang="ts">
// Textarea forwards to Arco's <a-textarea> and adds no style of its own:
// attributes, events and slots reach the official component unchanged, so this
// layer cannot drift from the shipped look.
//
// One exception is deliberate: Arco applies fallthrough attributes to the
// wrapper, so an id, aria-* or native control attribute written on
// <UiTextarea> would not reach the real <textarea>. All of them leave the
// wrapper and reach the control through Arco's own textareaAttrs; a caller's
// textareaAttrs / textarea-attrs object is merged under them, and attributes
// written directly on the wrapper win.
import { useAttrs } from 'vue'
import { splitControlAttrs } from './controlAttrs'

// The Arco props are declared so a mistyped prop fails the build; the
// attribute split below still sees only what is left in $attrs.

defineOptions({ inheritAttrs: false })

const attrs = useAttrs()

function splitAttrs() {
  return splitControlAttrs(attrs, ['textareaAttrs', 'textarea-attrs'])
}
</script>

<template>
  <a-textarea v-bind="splitAttrs().wrapper" :textarea-attrs="splitAttrs().control">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-textarea>
</template>
