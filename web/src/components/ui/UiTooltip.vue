<script setup lang="ts">
// Tooltip forwards to Arco's <a-tooltip>. It exists for the same reason the
// other wrappers do: a view may not name Arco, and the composer's mode buttons
// need a real popup to explain their boundaries (a native title is not
// reachable on touch).
//
// The trigger is whatever the caller puts in the default slot, so the caller
// still owns the visible control.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-tooltip v-bind="$attrs">
    <slot />
  </a-tooltip>
</template>
