<script setup lang="ts">
// Form forwards to Arco's <a-form> and adds nothing visual: no props of its
// own, no styles, no defaults. Attributes, events and slots reach the official
// component unchanged, so this layer cannot drift from the shipped look.
//
// The validation API is exposed so a page holding a ref to the wrapper can
// call validate / validateField / resetFields / clearValidate / setFields /
// scrollToField exactly as it would on <a-form>.
import { ref } from 'vue'

defineOptions({ inheritAttrs: false })

type FormApi = {
  validate: (...args: unknown[]) => unknown
  validateField: (...args: unknown[]) => unknown
  resetFields: (...args: unknown[]) => unknown
  clearValidate: (...args: unknown[]) => unknown
  setFields: (...args: unknown[]) => unknown
  scrollToField: (...args: unknown[]) => unknown
}

const form = ref<FormApi | null>(null)

defineExpose({
  validate: (...args: unknown[]) => form.value?.validate(...args),
  validateField: (...args: unknown[]) => form.value?.validateField(...args),
  resetFields: (...args: unknown[]) => form.value?.resetFields(...args),
  clearValidate: (...args: unknown[]) => form.value?.clearValidate(...args),
  setFields: (...args: unknown[]) => form.value?.setFields(...args),
  scrollToField: (...args: unknown[]) => form.value?.scrollToField(...args),
})
</script>

<template>
  <a-form ref="form" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-form>
</template>
