<script setup lang="ts">
import ShellIcon from './ShellIcon.vue'

const emit = defineEmits<{ open: [] }>()
</script>

<template>
  <button
    type="button"
    class="topbar-search"
    aria-label="搜索页面与操作，快捷键 Ctrl+K"
    aria-keyshortcuts="Control+K Meta+K"
    @click="emit('open')"
  >
    <ShellIcon name="search" :size="14" />
    <span class="topbar-search-label">搜索页面、操作…</span>
    <kbd class="topbar-search-key">Ctrl K</kbd>
  </button>
</template>

<style scoped>
.topbar-search {
  display: inline-flex;
  max-width: var(--size-260);
  min-height: var(--control-height-sm);
  align-items: center;
  gap: var(--sp-8);
  padding: 0 var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-3);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.topbar-search:hover {
  border-color: rgb(var(--primary-6));
  color: var(--color-text-1);
}

.topbar-search-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.topbar-search-key {
  padding: 0 var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  color: var(--color-text-3);
  font-family: inherit;
  font-size: var(--fs-hint);
  line-height: 1.6;
}

@media (max-width: 1100px) {
  .topbar-search-key {
    display: none;
  }
}

@media (max-width: 900px) {
  .topbar-search {
    width: var(--control-height-sm);
    justify-content: center;
    padding: 0;
  }

  .topbar-search-label {
    display: none;
  }
}
</style>
