<script setup lang="ts">


// Tag forwards to Arco's <a-tag> and adds nothing: no props of its own,
// no styles, no defaults. Attributes, events and slots reach the official
// component unchanged, so this layer cannot drift from the shipped look.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-tag v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-tag>
</template>
