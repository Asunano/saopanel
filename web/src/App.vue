<script setup lang="ts">
import { RouterView } from 'vue-router'
// Deep import on purpose: this is the entry module, and the barrel would pull
// every wrapper into the first chunk.
import UiConfigProvider from './components/ui/UiConfigProvider.vue'

// No theme overrides: the panel ships Arco's default theme as-is, and dark mode
// is one attribute on <body> (see theme.ts), which is the only theme switch Arco
// needs.
//
// The provider is here for one behaviour switch. Every page scrolls inside
// `.content` (styles.css), and Arco's trigger does not follow a scroll by
// default: an open select / dropdown / tooltip / popconfirm stayed where its
// trigger used to be. Arco's FAQ recommends turning update-at-scroll on
// globally when the scrolling container holds many popups.
</script>

<template>
  <UiConfigProvider :update-at-scroll="true">
    <RouterView />
  </UiConfigProvider>
</template>
