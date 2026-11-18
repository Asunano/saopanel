<script setup lang="ts">
// UiError is the one wrapper with an opinion, and the opinion is semantic:
// an error is Arco's Alert in the `error` state. The type stays overridable so
// a page can reuse the name for a warning without a second component.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-alert v-bind="{ type: 'error', ...$attrs }">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-alert>
</template>
