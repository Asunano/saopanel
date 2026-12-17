<script setup lang="ts">
// InputPassword forwards to Arco's <a-input-password> and adds no style of its
// own: attributes, events and slots reach the official component unchanged, so
// this layer cannot drift from the shipped look.
//
// One exception is deliberate, and it is the one UiInput makes. InputPassword
// renders an <a-input> as its root, so fallthrough attributes land on that
// input's wrapper <span> rather than on the real <input>. The id, aria-* and
// native control attributes therefore leave the wrapper and reach the real
// control through the inner input's own inputAttrs, which InputPassword passes
// on as a fallthrough prop. A caller's inputAttrs / input-attrs object is
// merged under them; attributes written directly on the wrapper still win.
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
  <a-input-password v-bind="{ ...splitAttrs().wrapper, 'input-attrs': splitAttrs().control }">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-input-password>
</template>
