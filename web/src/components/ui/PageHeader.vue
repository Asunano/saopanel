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
  align-items: center;
  gap: var(--sp-8) var(--sp-16);
  min-height: 40px;
}

.page-header-text {
  flex: 1;
  min-width: 0;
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
}

.page-header-extra {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}
</style>
