<script setup lang="ts">
// The page frame every template shares: one max width, one padding, one
// vertical rhythm, one column. A page fills slots inside it and cannot choose
// different values — that is what makes two pages look like one product.
//
// `fill` is for work surfaces that own their scrolling (the file manager):
// the shell becomes a viewport-height column so the page does not scroll the
// whole document while the listing keeps its own scroll position.
withDefaults(defineProps<{ form?: boolean; fill?: boolean }>(), {
  form: false,
  fill: false,
})
</script>

<template>
  <section
    class="page-shell"
    :class="{ 'page-shell-form': form, 'page-shell-fill': fill }"
  >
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

.page-shell-fill {
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.page-shell-fill > * {
  min-width: 0;
}

@media (max-width: 720px) {
  .page-shell {
    gap: var(--sp-12);
    padding: var(--sp-12) var(--sp-12) var(--sp-24);
  }

  .page-shell-fill {
    padding-bottom: var(--sp-12);
  }
}
</style>
