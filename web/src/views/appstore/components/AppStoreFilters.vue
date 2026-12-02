<script setup lang="ts">
import { Toolbar, UiInput } from '../../../components/ui'

type CatalogFilter = 'all' | 'installed' | 'update'

const props = defineProps<{
  counts: { all: number; installed: number; update: number }
  shown: number
  disabled?: boolean
}>()
const filter = defineModel<CatalogFilter>('filter', { required: true })
const search = defineModel<string>('search', { required: true })
</script>

<template>
  <Toolbar aria-label="应用筛选">
    <template #start>
      <div class="chips" role="group" aria-label="应用分类">
        <button
          type="button"
          class="chip"
          :class="{ active: filter === 'all' }"
          :aria-pressed="filter === 'all'"
          :disabled="props.disabled"
          @click="filter = 'all'"
        >
          全部 <span>{{ props.counts.all }}</span>
        </button>
        <button
          type="button"
          class="chip"
          :class="{ active: filter === 'installed' }"
          :aria-pressed="filter === 'installed'"
          :disabled="props.disabled"
          @click="filter = 'installed'"
        >
          已安装 <span>{{ props.counts.installed }}</span>
        </button>
        <button
          type="button"
          class="chip"
          :class="{ active: filter === 'update' }"
          :aria-pressed="filter === 'update'"
          :disabled="props.disabled"
          @click="filter = 'update'"
        >
          可更新 <span>{{ props.counts.update }}</span>
        </button>
      </div>
    </template>
    <template #end>
      <UiInput
        v-model="search"
        class="search"
        allow-clear
        placeholder="搜索名称、标识或能力"
        aria-label="搜索应用"
        :disabled="props.disabled"
      />
      <span class="result-count">{{ props.shown }} / {{ props.counts.all }}</span>
    </template>
  </Toolbar>
</template>

<style scoped>
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.chip {
  display: inline-flex;
  min-height: var(--control-height-sm);
  align-items: center;
  gap: var(--sp-4);
  padding: 0 var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-round);
  background: var(--color-bg-2);
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-hint);
}

.chip span {
  color: var(--color-text-3);
  font-variant-numeric: tabular-nums;
}

.chip:hover {
  border-color: rgb(var(--primary-6));
}

.chip:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}

.chip:disabled:hover {
  border-color: var(--color-border-2);
}

.chip.active {
  border-color: rgb(var(--primary-6));
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.search {
  width: var(--size-260);
  max-width: 100%;
}

.result-count {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

@media (max-width: 900px) {
  .search {
    width: 100%;
  }
}
</style>
