<script setup lang="ts">
// One fixed work surface per Docker tab: toolbar and alerts stay at the top,
// the table/cards take the remaining viewport, and the footer stays visible.
</script>

<template>
  <section class="docker-surface">
    <slot />
  </section>
</template>

<style scoped>
.docker-surface {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

@media (max-width: 720px) {
  .docker-surface {
    padding: var(--sp-12);
  }
}
</style>
