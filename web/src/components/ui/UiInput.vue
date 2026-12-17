<script setup lang="ts">
// Input forwards to Arco's <a-input> and adds no style of its own: attributes,
// events and slots reach the official component unchanged, so this layer
// cannot drift from the shipped look.
//
// One exception is deliberate. Arco's Input applies fallthrough attributes to
// the wrapper <span>, so an id, aria-* or native control attribute written on
// <UiInput> would land on a span instead of the control. All of them leave the
// wrapper and reach the real <input> through Arco's own inputAttrs; a caller's
// inputAttrs / input-attrs object is merged under them, and attributes written
// directly on the wrapper win.
import { useAttrs } from 'vue'
import { splitControlAttrs } from './controlAttrs'

// The Arco props are declared so a mistyped prop fails the build; the
// attribute split below still sees only what is left in $attrs.

defineOptions({ inheritAttrs: false })

const attrs = useAttrs()

function splitAttrs() {
  return splitControlAttrs(attrs, ['inputAttrs', 'input-attrs'])
}
</script>

<template>
  <a-input v-bind="splitAttrs().wrapper" :input-attrs="splitAttrs().control">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-input>
</template>
