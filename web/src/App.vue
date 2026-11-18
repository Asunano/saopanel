<script setup lang="ts">
import { NConfigProvider, NMessageProvider, type GlobalThemeOverrides } from 'naive-ui'
import { RouterView } from 'vue-router'

// One place decides the accent colour. Without it Naive UI falls back to its
// own green, which looks like a second brand next to the sidebar.
const themeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#2563eb',
    primaryColorHover: '#1d4ed8',
    primaryColorPressed: '#1e40af',
    primaryColorSuppl: '#2563eb',
    borderRadius: '9px',
  },
}
</script>

<template>
  <NConfigProvider :theme-overrides="themeOverrides">
    <!-- useMessage() throws without a provider; every settings page that
         reports success/error needs this one wrapper. -->
    <NMessageProvider>
      <RouterView />
    </NMessageProvider>
  </NConfigProvider>
</template>
