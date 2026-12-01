<script setup lang="ts">
// Title, one-line subtitle, and a right-aligned action area. The height is
// fixed by min-height + one title size, so the header of a list page and the
// header of a form page are the same height without either page deciding it.
defineProps<{ title: string; description?: string }>()
</script>

<template>
  <header class="page-header">
    <div class="page-header-text">
      <h1 class="page-header-title">{{ title }}</h1>
      <p v-if="description" class="page-header-desc">{{ description }}</p>
    </div>
    <div v-if="$slots.extra" class="page-header-extra">
      <slot name="extra" />
    </div>
  </header>
</template>

<style scoped>
.page-header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--sp-8) var(--sp-16);
  min-height: var(--sp-32);
}

.page-header-text {
  flex: 1 1 240px;
  min-width: 0;
  max-width: 960px;
}

.page-header-title {
  margin: 0;
  font-size: var(--fs-page);
  font-weight: 600;
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.page-header-desc {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.4;
  overflow-wrap: anywhere;
}

.page-header-extra {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-left: auto;
  min-width: 0;
}

@media (max-width: 720px) {
  /* A phone header is two rows, never a shrunken title column. The model name
     and the action share the second row; the description keeps full width. */
  .page-header {
    align-items: flex-start;
  }

  .page-header-text,
  .page-header-extra {
    flex-basis: 100%;
  }

  .page-header-extra {
    margin-left: 0;
  }

  .page-header-title {
    white-space: normal;
  }
}
</style>
