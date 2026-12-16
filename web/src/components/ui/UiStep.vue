<script setup lang="ts">


// Step forwards to Arco's <a-step> and adds nothing: no props of its own, no
// styles, no defaults. The list semantics of the strip belong to UiSteps.vue,
// which marks every step it finds, including this one.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-step v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-step>
</template>
