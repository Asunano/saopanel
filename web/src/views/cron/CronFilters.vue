<script setup lang="ts">
import { UiButton, UiInput } from '../../components/ui'
import type { CronFilter } from './useCronPage'

defineProps<{ refreshing: boolean }>()
const typeFilter = defineModel<CronFilter>('typeFilter', { required: true })
const search = defineModel<string>('search', { required: true })
const emit = defineEmits<{ (e: 'refresh'): void }>()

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
      {{ item.label }}
    </button>
  </div>
  <UiInput
    v-model="search"
    class="search"
    allow-clear
    placeholder="搜索任务名或命令"
    aria-label="搜索计划任务"
  />
  <UiButton :loading="refreshing" @click="emit('refresh')">刷新</UiButton>
</template>

<style scoped>
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.chip {
  min-height: var(--control-height-sm);
  padding: 0 var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-round);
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

.search {
  width: 200px;
  max-width: 100%;
}

@media (max-width: 900px) {
  .search {
    width: 100%;
  }
}
</style>
