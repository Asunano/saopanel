<script setup lang="ts">
// The page frame every template shares: one max width, one padding, one
// vertical rhythm, one column. A page fills slots inside it and cannot choose
// different values — that is what makes two pages look like one product.
withDefaults(defineProps<{ form?: boolean }>(), { form: false })
</script>

<template>
  <section class="page-shell" :class="{ 'page-shell-form': form }">
    <slot />
  </section>
</template>

<style scoped>
.page-shell {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  width: 100%;
  min-height: 100%;
  max-width: var(--page-max);
  margin: 0 auto;
  padding: var(--sp-24) var(--sp-24) var(--sp-32);
}

.page-shell-form {
  max-width: var(--page-form);
}

@media (max-width: 720px) {
  .page-shell {
    gap: var(--sp-12);
    padding: var(--sp-12) var(--sp-12) var(--sp-24);
  }
}
</style>
