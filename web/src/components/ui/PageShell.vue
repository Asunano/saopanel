<script setup lang="ts">
// The page frame every template shares: one full-width workspace, one padding,
// one vertical rhythm, one column. A page fills slots inside it and cannot
// choose different values — that is what makes two pages look like one product.
//
// `fill` is for work surfaces that own their scrolling (lists, the file
// manager, the terminal): the shell becomes a viewport-height column so the
// page does not scroll the whole document while the work surface keeps its own
// scroll position. Every flex level below it must carry `min-height: 0`.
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
  --page-inline-padding: var(--page-padding);

  display: flex;
  flex-direction: column;
  gap: var(--page-gap);
  width: 100%;
  min-height: 100%;
  max-width: var(--page-max);
  margin: 0;
  padding: var(--page-padding) var(--page-inline-padding) var(--sp-32);
}

.page-shell-form {
  max-width: var(--page-form);
  margin-inline: auto;
}

.page-shell-fill {
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.page-shell-fill > * {
  min-width: 0;
  min-height: 0;
}

@media (max-width: 720px) {
  .page-shell {
    --page-inline-padding: var(--sp-16);
    gap: var(--page-gap);
    /* A phone with a home indicator still ends inside the safe area: every page
       (chat composer, terminal, sticky bars) must clear it, not just the ones
       that remember to add their own inset. */
    padding: var(--sp-16);
    padding-bottom: calc(var(--sp-16) + env(safe-area-inset-bottom));
  }

  .page-shell-fill {
    padding-bottom: calc(var(--sp-16) + env(safe-area-inset-bottom));
  }
}
</style>
