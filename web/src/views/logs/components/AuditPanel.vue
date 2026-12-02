<script setup lang="ts">
// Hash-chained audit trail. Filters are server-side; the detail dialog shows
// the stored detail JSON and both hashes so an operator can see the chain
// without a separate forensic tool.
import { computed, onMounted, ref } from 'vue'
import {
  queryAudit,
  type AuditArchive,
  type AuditPage,
  type AuditRow,
} from '../../../api/logs'
import {
  EmptyState,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiSelect,
  UiSkeleton,
  UiTable,
  UiTag,
} from '../../../components/ui'

const items = ref<AuditRow[]>([])
const total = ref(0)
const page = ref(1)
const size = ref(20)
const range = ref('7d')
const event = ref('')
const actor = ref('')
const loading = ref(true)
const error = ref('')
const retention = ref(90)
const archives = ref<AuditArchive[]>([])
const selected = ref<AuditRow | null>(null)
const detailVisible = ref(false)

const rangeOptions = [
  { label: '最近 24 小时', value: '24h' },
  { label: '最近 7 天', value: '7d' },
  { label: '最近 30 天', value: '30d' },
  { label: '最近 90 天', value: '90d' },
  { label: '全部（库里保留的部分）', value: 'all' },
]

const columns = [
  { title: '时间', dataIndex: 'ts', slotName: 'ts', width: 180 },
  { title: '操作者', dataIndex: 'actor', slotName: 'actor', width: 120 },
  { title: '事件', dataIndex: 'event', slotName: 'event', width: 220 },
  { title: '目标', dataIndex: 'target', slotName: 'target' },
  { title: '哈希', dataIndex: 'hash', slotName: 'hash', width: 120 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 90 },
]

const archiveSummary = computed(() => {
  if (!archives.value.length) return '暂无月归档'
  return `${archives.value.length} 个月归档 · 最新 ${archives.value[0]?.month}`
})

function formatTime(value: string): string {
  const at = new Date(value)
  if (Number.isNaN(at.getTime())) return value
  return at.toLocaleString('zh-CN', { hour12: false })
}

function fromISO(): string | undefined {
  const spans: Record<string, number> = {
    '24h': 24 * 3600_000,
    '7d': 7 * 24 * 3600_000,
    '30d': 30 * 24 * 3600_000,
    '90d': 90 * 24 * 3600_000,
  }
  const ms = spans[range.value]
  return ms ? new Date(Date.now() - ms).toISOString() : undefined
}

async function load(nextPage = page.value) {
  loading.value = true
  try {
    const res: AuditPage = await queryAudit({
      from: fromISO(),
      event: event.value.trim() || undefined,
      actor: actor.value.trim() || undefined,
      page: nextPage,
      size: size.value,
    })
    items.value = res.items
    total.value = res.total
    page.value = res.page
    retention.value = res.retention_days
    archives.value = res.archives ?? []
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

function search() {
  page.value = 1
  void load(1)
}

function changeSize(sizeNext: number) {
  size.value = sizeNext
  page.value = 1
  void load(1)
}

function openDetail(row: AuditRow) {
  selected.value = row
  detailVisible.value = true
}

function detailText(row: AuditRow): string {
  return JSON.stringify(row.detail ?? {}, null, 2)
}

function shortHash(value: string): string {
  return value ? `${value.slice(0, 10)}…` : '—'
}

onMounted(() => load(1))
</script>

<template>
  <Toolbar aria-label="审计筛选">
    <template #start>
      <div class="range-wrap">
        <UiSelect v-model="range" :options="rangeOptions" />
      </div>
    </template>
    <template #context>
      <UiInput v-model="event" class="filter-input" placeholder="事件，如 security.ssh_harden" allow-clear @press-enter="search" />
      <UiInput v-model="actor" class="filter-input" placeholder="操作者（admin）" allow-clear @press-enter="search" />
    </template>
    <template #end>
      <span class="hint">库内保留 {{ retention }} 天 · {{ archiveSummary }}</span>
      <UiButton type="primary" :loading="loading" @click="search">查询</UiButton>
    </template>
  </Toolbar>

  <UiAlert v-if="error" type="error" title="审计查询失败">
    {{ error }}
    <template #action><UiButton size="small" @click="load()">重试</UiButton></template>
  </UiAlert>

  <UiSkeleton v-if="loading && !items.length" :animation="true" />

  <template v-else>
    <UiTable
      :columns="columns"
      :data="items"
      :loading="loading"
      :pagination="false"
      row-key="id"
      :scroll="{ x: '100%', minWidth: 900 }"
    >
      <template #ts="{ record }">
        <span class="mono">{{ formatTime(record.ts) }}</span>
      </template>
      <template #actor="{ record }">
        <span>{{ record.actor || '—' }}</span>
      </template>
      <template #event="{ record }">
        <UiTag size="small" color="arcoblue">{{ record.event }}</UiTag>
      </template>
      <template #target="{ record }">
        <span class="target">{{ record.target || '—' }}</span>
      </template>
      <template #hash="{ record }">
        <span class="mono hint">{{ shortHash(record.hash) }}</span>
      </template>
      <template #actions="{ record }">
        <UiButton size="mini" type="text" @click="openDetail(record)">详情</UiButton>
      </template>
      <template #empty>
        <EmptyState
          title="这段时间没有审计记录"
          reason="登录、审批、安全写操作和 AI 工具调用都会写入哈希链。"
          next="调整时间范围或清除事件/操作者筛选后再试。"
        />
      </template>
    </UiTable>

    <TableFooter
      :total="total"
      :shown="items.length"
      :page="page"
      :page-size="size"
      :page-sizes="[20, 50, 100]"
      @page-change="(p) => load(p)"
      @page-size-change="changeSize"
    />
  </template>

  <UiModal
    v-model:visible="detailVisible"
    title="审计详情"
    :footer="false"
    width="min(720px, calc(100vw - var(--sp-32)))"
  >
    <div v-if="selected" class="detail">
      <div class="facts">
        <div class="fact"><span class="fact-label">ID</span><span>{{ selected.id }}</span></div>
        <div class="fact"><span class="fact-label">时间</span><span>{{ formatTime(selected.ts) }}</span></div>
        <div class="fact"><span class="fact-label">操作者</span><span>{{ selected.actor || '—' }}</span></div>
        <div class="fact"><span class="fact-label">事件</span><span>{{ selected.event }}</span></div>
        <div class="fact"><span class="fact-label">目标</span><span class="mono">{{ selected.target || '—' }}</span></div>
      </div>
      <h3 class="detail-title">detail</h3>
      <pre class="json">{{ detailText(selected) }}</pre>
      <h3 class="detail-title">哈希链</h3>
      <div class="hash-row"><span class="fact-label">prev_hash</span><code class="mono">{{ selected.prev_hash || '（链首）' }}</code></div>
      <div class="hash-row"><span class="fact-label">hash</span><code class="mono">{{ selected.hash }}</code></div>
    </div>
  </UiModal>
</template>

<style scoped>
.range-wrap {
  width: var(--size-200);
  max-width: 100%;
}

.filter-input {
  width: var(--size-240);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
}

.target {
  word-break: break-all;
}

.detail {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(180px, 100%), 1fr));
  gap: var(--sp-8);
}

.fact {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8) var(--sp-12);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.fact-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.detail-title {
  margin: var(--sp-8) 0 0;
  font-size: var(--fs-section);
}

.json {
  max-height: var(--size-320);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
  word-break: break-all;
}

.hash-row {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.hash-row code {
  word-break: break-all;
}

@media (max-width: 720px) {
  .range-wrap,
  .filter-input {
    width: 100%;
  }
}
</style>
