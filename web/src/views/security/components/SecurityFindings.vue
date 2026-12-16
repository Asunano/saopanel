<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import type { Overall, SecurityFinding } from '../../../api/security'
import {
  EmptyState,
  TableFooter,
  UiAlert,
  UiCard,
  UiTable,
  UiTag,
  statusColor,
  type StatusTone,
} from '../../../components/ui'

const props = defineProps<{ findings: SecurityFinding[]; overall: Overall }>()

const page = ref(1)
const pageSize = ref(10)
const narrow = ref(false)
const rank: Record<string, number> = { high: 0, medium: 1, low: 2, info: 3 }
const labels: Record<string, string> = { high: '高风险', medium: '中风险', low: '低风险', info: '提示' }
const columns = computed(() =>
  narrow.value
    ? [
        { title: '等级', slotName: 'severity', width: 92 },
        { title: '发现', slotName: 'finding' },
      ]
    : [
        { title: '等级', slotName: 'severity', width: 100 },
        { title: '发现', slotName: 'finding' },
        { title: '来源', slotName: 'source', width: 220 },
      ],
)
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 420 : 720 }))
let media: MediaQueryList | null = null

function syncNarrow() {
  narrow.value = media?.matches ?? false
}

const sorted = computed(() =>
  [...props.findings].sort(
    (a, b) => (rank[a.severity] ?? 9) - (rank[b.severity] ?? 9) || a.title.localeCompare(b.title),
  ),
)
const paged = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return sorted.value.slice(start, start + pageSize.value)
})

// Arco reads `rowKey` as a field name, not a function: the key has to be a real
// field on every row, so the composite key is written onto the rows the table
// renders instead of being passed as a getter.
const rows = computed(() => paged.value.map((finding) => ({ ...finding, row_key: rowKey(finding) })))

function tone(value: string): StatusTone {
  if (value === 'high') return 'danger'
  if (value === 'medium') return 'warning'
  if (value === 'low') return 'info'
  return 'neutral'
}

function rowKey(finding: SecurityFinding): string {
  return `${finding.code}-${finding.source}-${finding.title}`
}

function changeSize(size: number) {
  pageSize.value = size
  page.value = 1
}

watch(
  () => props.findings.length,
  () => {
    const pages = Math.max(1, Math.ceil(props.findings.length / pageSize.value))
    if (page.value > pages) page.value = pages
  },
)

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})

onUnmounted(() => {
  media?.removeEventListener('change', syncNarrow)
})
</script>

<template>
  <UiCard id="security-findings" title="风险与提示">
    <UiAlert v-if="overall === 'risk'" type="error" title="存在高风险项">
      先处理高风险项，再考虑加固写操作。基线不会自动修复，也不会隐藏不可读的项。
    </UiAlert>
    <UiAlert v-else-if="overall === 'attention'" type="warning" title="有需要关注的项">
      这些项不一定立刻造成故障，但应在下一次维护窗口处理。
    </UiAlert>
    <UiAlert v-else-if="overall === 'unknown'" type="info" title="信息不完整">
      至少一个采集源不可用；页面不会用零值冒充正常。
    </UiAlert>

    <div class="table-wrap">
      <UiTable
        :columns="columns"
        :data="rows"
        :pagination="false"
        :scroll="scroll"
        row-key="row_key"
      >
        <template #severity="{ record }">
          <UiTag size="small" :color="statusColor(tone(record.severity))">
            {{ labels[record.severity] ?? record.severity }}
          </UiTag>
        </template>
        <template #finding="{ record }">
          <div class="finding-cell">
            <strong>{{ record.title }}</strong>
            <span>{{ record.detail }}</span>
            <code>{{ record.code }}</code>
            <span v-if="narrow" class="mono source-inline">{{ record.source }}</span>
          </div>
        </template>
        <template #source="{ record }">
          <span class="mono">{{ record.source }}</span>
        </template>
        <template #empty>
          <EmptyState
            title="没有发现需要列出的风险"
            reason="当前采集源返回的发现项为空。"
            next="刷新基线以确认最新状态。"
          />
        </template>
      </UiTable>
    </div>

    <TableFooter
      :total="sorted.length"
      :shown="paged.length"
      :page="page"
      :page-size="pageSize"
      :page-sizes="[10, 20, 50]"
      @page-change="page = $event"
      @page-size-change="changeSize"
    />
  </UiCard>
</template>

<style scoped>
.table-wrap {
  min-width: 0;
  margin-top: var(--sp-12);
  overflow-x: auto;
}

.finding-cell {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding-block: var(--sp-8);
}

.finding-cell span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  white-space: normal;
}

.finding-cell code {
  color: var(--color-text-3);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.source-inline {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
