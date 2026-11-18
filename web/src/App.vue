<script setup lang="ts">
import { RouterView } from 'vue-router'

// No ConfigProvider, no overrides: the panel ships Arco's default theme as-is.
// Dark mode is one attribute on <body> (see theme.ts), which is the only theme
// switch Arco needs.
</script>

<template>
  <RouterView />
</template>
