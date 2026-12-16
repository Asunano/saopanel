<script setup lang="ts">


// Alert forwards to Arco's <a-alert> and adds nothing: no props of its own,
// no styles, no defaults. Attributes, events and slots reach the official
// component unchanged, so this layer cannot drift from the shipped look.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-alert v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-alert>
</template>
