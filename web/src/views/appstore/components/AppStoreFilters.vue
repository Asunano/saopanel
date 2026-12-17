<script setup lang="ts">
import { computed } from 'vue'
import { Toolbar, UiInput, UiPageTabs, type PageTab } from '../../../components/ui'

type CatalogFilter = 'all' | 'installed' | 'update'

const props = defineProps<{
  counts: { all: number; installed: number; update: number }
  shown: number
  disabled?: boolean
  panelId?: string
}>()
const filter = defineModel<CatalogFilter>('filter', { required: true })
const search = defineModel<string>('search', { required: true })

// The categories are the shared page-tab strip: Arco's look and keyboard/ARIA
// from the wrapper layer, with the result count on each tab as a badge.
const filters = computed<PageTab[]>(() => [
  { key: 'all', title: '全部', badge: props.counts.all },
  { key: 'installed', title: '已安装', badge: props.counts.installed },
  { key: 'update', title: '可更新', badge: props.counts.update },
])

function selectFilter(key: string) {
  if (key === 'all' || key === 'installed' || key === 'update') filter.value = key
}
</script>

<template>
  <Toolbar aria-label="应用筛选">
    <template #start>
      <UiPageTabs
        class="store-tabs"
        :items="filters"
        :active-key="filter"
        :panels="false"
        :panel-id="panelId"
        size="small"
        :disabled="props.disabled"
        aria-label="应用分类"
        @update:active-key="selectFilter"
      />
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
.store-tabs {
  flex: 1 1 auto;
  min-width: 0;
}

/* The toolbar filter row is a compact strip, not the 52px page header. */
.store-tabs :deep(.ui-page-tabs-head) {
  min-height: 0;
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
