<script setup lang="ts">
import type { CronFilter } from './useCronPage'

withDefaults(
  defineProps<{ counts?: Partial<Record<CronFilter, number>> }>(),
  { counts: () => ({}) },
)
const typeFilter = defineModel<CronFilter>('typeFilter', { required: true })

const filters: { key: CronFilter; label: string }[] = [
  { key: 'all', label: '全部' },
  { key: 'shell', label: 'Shell' },
  { key: 'backup', label: '备份' },
  { key: 'url', label: 'URL' },
  { key: 'log', label: '日志' },
]
</script>

<template>
  <div class="chips" role="group" aria-label="任务类型筛选">
    <button
      v-for="item in filters"
      :key="item.key"
      type="button"
      class="chip"
      :class="{ active: typeFilter === item.key }"
      :aria-pressed="typeFilter === item.key"
      @click="typeFilter = item.key"
    >
      <span>{{ item.label }}</span>
      <span class="count">{{ counts?.[item.key] ?? 0 }}</span>
    </button>
  </div>
</template>

<style scoped>
.chips {
  display: flex;
  min-width: 0;
  flex: 1 1 200px;
  gap: var(--sp-8);
  overflow-x: auto;
  overscroll-behavior-x: contain;
  scrollbar-width: thin;
  white-space: nowrap;
}

.chip {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-8);
  min-height: var(--control-height-sm);
  padding: 0 var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-hint);
}

.chip:hover {
  border-color: rgb(var(--primary-6));
}

.chip.active {
  border-color: rgb(var(--primary-6));
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.count {
  min-width: var(--sp-16);
  color: var(--color-text-3);
  font-variant-numeric: tabular-nums;
  text-align: center;
}

.chip.active .count {
  color: inherit;
}
</style>
