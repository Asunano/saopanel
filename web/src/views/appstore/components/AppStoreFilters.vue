<script setup lang="ts">
import { computed } from 'vue'
import { Toolbar, UiButton, UiInput } from '../../../components/ui'

type CatalogFilter = 'all' | 'installed' | 'update'

const props = defineProps<{
  counts: { all: number; installed: number; update: number }
  shown: number
  disabled?: boolean
}>()
const filter = defineModel<CatalogFilter>('filter', { required: true })
const search = defineModel<string>('search', { required: true })

// The category strip is Arco's own primary/outline button pair, matching the
// cron filters: no local border, radius or active-state rule, so light and dark
// themes both follow the library.
const filters = computed<{ value: CatalogFilter; label: string; count: number }[]>(() => [
  { value: 'all', label: '全部', count: props.counts.all },
  { value: 'installed', label: '已安装', count: props.counts.installed },
  { value: 'update', label: '可更新', count: props.counts.update },
])
</script>

<template>
  <Toolbar aria-label="应用筛选">
    <template #start>
      <div class="chips" role="group" aria-label="应用分类">
        <UiButton
          v-for="item in filters"
          :key="item.value"
          size="small"
          :type="filter === item.value ? 'primary' : 'outline'"
          :aria-pressed="filter === item.value"
          :disabled="props.disabled"
          @click="filter = item.value"
        >
          {{ item.label }} <span class="count">{{ item.count }}</span>
        </UiButton>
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
  gap: var(--sp-8);
}

/* The button is a flex box, which drops the whitespace between the label and
   the count; the gap has to be a margin. */
.count {
  margin-left: var(--sp-4);
  font-variant-numeric: tabular-nums;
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
