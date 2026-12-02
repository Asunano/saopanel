<script setup lang="ts">
// Workspace tabs for directories that are really open in this session. The
// active tab follows ?path=, and closing the active one walks to the remaining
// neighbour instead of leaving the listing on a hidden directory.
import { UiButton, UiIcon } from '../../../components/ui'

defineProps<{
  tabs: { path: string; name: string }[]
  active: string
}>()
const emit = defineEmits<{
  (e: 'select', path: string): void
  (e: 'close', path: string): void
  (e: 'add'): void
}>()
</script>

<template>
  <div class="workspace-tabs">
    <div class="tab-track" role="tablist" aria-label="已打开的目录">
      <div
        v-for="tab in tabs"
        :key="tab.path"
        class="workspace-tab"
        :class="{ 'is-active': tab.path === active }"
      >
        <button
          type="button"
          role="tab"
          class="tab-name"
          :aria-selected="tab.path === active"
          :title="tab.path"
          @click="emit('select', tab.path)"
        >
          <UiIcon name="folder" :size="14" />
          <span>{{ tab.name }}</span>
        </button>
        <button
          type="button"
          class="tab-close"
          :disabled="tabs.length <= 1"
          :aria-label="`关闭 ${tab.name}`"
          @click.stop="emit('close', tab.path)"
        >
          ×
        </button>
      </div>
    </div>
    <UiButton
      size="small"
      class="tab-add"
      aria-label="打开当前根目录"
      title="打开当前根目录"
      @click="emit('add')"
    >
      ＋
    </UiButton>
  </div>
</template>

<style scoped>
.workspace-tabs {
  display: flex;
  min-width: 0;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.tab-track {
  display: flex;
  min-width: 0;
  flex: 1;
  gap: var(--sp-4);
  overflow-x: auto;
  scrollbar-width: none;
  white-space: nowrap;
}

.tab-track::-webkit-scrollbar {
  display: none;
}

.workspace-tab {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-4);
  max-width: var(--size-240);
  border: 1px solid transparent;
  border-radius: var(--border-radius-small);
  background: var(--color-fill-1);
}

.workspace-tab.is-active {
  border-color: rgba(var(--primary-6), 0.35);
  background: rgba(var(--primary-6), 0.08);
}

.tab-name {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-4);
  padding: var(--sp-4) var(--sp-8);
  border: 0;
  background: transparent;
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-hint);
}

.workspace-tab.is-active .tab-name {
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.tab-name span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tab-close {
  padding: 0 var(--sp-4);
  border: 0;
  background: transparent;
  color: var(--color-text-3);
  cursor: pointer;
  font-size: var(--fs-body);
  line-height: 1;
}

.tab-close:hover:not(:disabled) {
  color: rgb(var(--danger-6));
}

.tab-close:disabled {
  cursor: not-allowed;
  opacity: 0.35;
}

.tab-add {
  flex: 0 0 auto;
}

@media (max-width: 720px) {
  .workspace-tabs {
    gap: var(--sp-4);
  }

  .workspace-tab {
    max-width: var(--size-180);
  }
}
</style>
