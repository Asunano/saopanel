<script setup lang="ts">
// Three-part action bar: page-level operation on the left, selection context
// in the middle, and filters/search/refresh on the right. Pages pass contents,
// never their own layout; below 720px the sections stack instead of shrinking.
withDefaults(defineProps<{ ariaLabel?: string }>(), { ariaLabel: '工具栏' })
</script>

<template>
  <div class="ui-toolbar" role="toolbar" :aria-label="ariaLabel">
    <div class="ui-toolbar-start">
      <slot name="start" />
      <slot />
    </div>
    <div v-if="$slots.context" class="ui-toolbar-context">
      <slot name="context" />
    </div>
    <div v-if="$slots.end" class="ui-toolbar-end">
      <slot name="end" />
    </div>
  </div>
</template>

<style scoped>
.ui-toolbar {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: var(--sp-8) var(--sp-12);
  width: 100%;
  min-width: 0;
}

.ui-toolbar-start,
.ui-toolbar-context,
.ui-toolbar-end {
  display: flex;
  min-width: 0;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.ui-toolbar-start {
  grid-column: 1;
}

.ui-toolbar-context {
  grid-column: 2;
  justify-content: center;
}

.ui-toolbar-end {
  grid-column: 3;
  justify-content: flex-end;
}

/*
 * Keep the three groups on one physical line on laptop and desktop widths.
 * The explicit grid columns above matter when a page has no context group:
 * the end group still lands in the last column instead of drifting left.
 */
@media (min-width: 1100px) {
  .ui-toolbar-start,
  .ui-toolbar-context,
  .ui-toolbar-end {
    flex-wrap: nowrap;
  }
}

@media (max-width: 720px) {
  .ui-toolbar {
    grid-template-columns: minmax(0, 1fr);
    align-items: stretch;
  }

  .ui-toolbar-start,
  .ui-toolbar-context,
  .ui-toolbar-end {
    grid-column: 1;
  }

  .ui-toolbar-context,
  .ui-toolbar-end {
    justify-content: flex-start;
  }
}
</style>
