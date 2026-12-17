<script setup lang="ts">
// Type filter as the shared page-tab strip: the same compact categories the
// app store uses, with the row counts as badges. The result table stays below
// and is linked to the strip through panelId.
import { computed } from 'vue'
import { UiPageTabs, type PageTab } from '../../components/ui'
import type { CronFilter } from './useCronPage'

const props = withDefaults(
  defineProps<{
    counts?: Partial<Record<CronFilter, number>>
    panelId?: string
  }>(),
  { counts: () => ({}) },
)
const typeFilter = defineModel<CronFilter>('typeFilter', { required: true })

const filters = computed<PageTab[]>(() => [
  { key: 'all', title: '全部', badge: props.counts?.all ?? 0 },
  { key: 'shell', title: 'Shell', badge: props.counts?.shell ?? 0 },
  { key: 'backup', title: '备份', badge: props.counts?.backup ?? 0 },
  { key: 'url', title: 'URL', badge: props.counts?.url ?? 0 },
  { key: 'log', title: '日志', badge: props.counts?.log ?? 0 },
])

function selectFilter(key: string) {
  if (filters.value.some((item) => item.key === key)) typeFilter.value = key as CronFilter
}
</script>

<template>
  <UiPageTabs
    class="cron-filter-tabs"
    :items="filters"
    :active-key="typeFilter"
    :panels="false"
    :panel-id="panelId"
    size="small"
    aria-label="任务类型筛选"
    @update:active-key="selectFilter"
  />
</template>

<style scoped>
.cron-filter-tabs {
  flex: 1 1 200px;
  min-width: 0;
}

/* The toolbar filter strip is compact; Arco still owns overflow and scrolling. */
.cron-filter-tabs :deep(.ui-page-tabs-head) {
  min-height: 0;
}
</style>
