<script setup lang="ts">
// FormItem forwards to Arco's <a-form-item> and adds no style of its own:
// attributes, events and slots reach the official component unchanged, so this
// layer cannot drift from the shipped look.
//
// The one thing it adds is a name. Arco 2.59 renders the label as a <label>
// with no `for` that wraps nothing, so the control beside it has no accessible
// name; useFormItemLabel links the two after mount and after every change to
// the item's DOM, and only where the link is valid (see that file for what is
// linked and what is deliberately left alone). Nothing is added to the markup.
import { ref } from 'vue'
import { useFormItemLabel } from '../../composables/useFormItemLabel'

defineOptions({ inheritAttrs: false })

const item = ref<unknown>(null)
useFormItemLabel(item)
</script>

<template>
  <a-form-item ref="item" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-form-item>
</template>
