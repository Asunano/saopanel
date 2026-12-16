<script setup lang="ts">
// One fixed work surface per Docker tab: toolbar and alerts stay at the top,
// the table/cards take the remaining viewport, and the footer stays visible.
// The card skin belongs to Arco (UiCard); this file only owns the fill layout
// that lets its body scroll instead of growing past the viewport.
import { UiCard } from '../../../components/ui'
</script>

<template>
  <UiCard class="docker-surface" fill>
    <div class="docker-body">
      <slot />
    </div>
  </UiCard>
</template>

<style scoped>
.docker-surface {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
}

.docker-body {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-16);
}
</style>
