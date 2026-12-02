<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import type { NodeView } from '../../../api'
import {
  describeMonitorError,
  getHistory,
  getMonitorOverview,
  type HistoryResponse,
  type MonitorOverview,
} from '../../../api/monitor'
import {
  ChartCard,
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiDescriptions,
  UiEmpty,
} from '../../../components/ui'
import SnapshotMetrics from './SnapshotMetrics.vue'
import MetricChart, { type MetricSeries } from './MetricChart.vue'
import { ago, percent } from '../format'

const props = defineProps<{ refreshKey: number }>()
const overview = ref<MonitorOverview | null>(null)
const nodes = ref<NodeView[]>([])
const selectedID = ref('')
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
const history = ref<HistoryResponse | null>(null)
const historyLoading = ref(false)
const historyError = ref('')
let timer: number | undefined
let historySeq = 0

const loadSeries: MetricSeries[] = [
  { key: 'load1', label: '1 分钟', tone: 'info' },
  { key: 'load5', label: '5 分钟', tone: 'success' },
  { key: 'load15', label: '15 分钟', tone: 'warning' },
]

const selected = computed(
  () => nodes.value.find((node) => node.id === selectedID.value) ?? nodes.value[0] ?? null,
)
const online = computed(() => nodes.value.filter((node) => node.status === 'online').length)
const summary = computed(() => [
  { label: '节点', value: String(nodes.value.length) },
  { label: '在线', value: String(online.value) },
  { label: '未关闭告警', value: String(overview.value?.open_events ?? 0) },
  { label: '启用规则', value: String(overview.value?.enabled_rules ?? 0) },
  { label: '采样保留', value: `${overview.value?.retention_days ?? 7} 天` },
  { label: '最后刷新', value: refreshedAt.value || '—' },
])

function nodeCPU(node: NodeView): string {
  if (!node.snapshot) return '—'
  return node.snapshot.cpu.warming_up ? '—' : percent(node.snapshot.cpu.usage_pct)
}

function stopTimer() {
  if (timer) window.clearInterval(timer)
  timer = undefined
}

function startTimer() {
  stopTimer()
  if (document.hidden) return
  timer = window.setInterval(() => void refresh(), 10_000)
}

async function refresh() {
  if (refreshing.value) return
  refreshing.value = true
  try {
    const result = await getMonitorOverview()
    overview.value = result
    nodes.value = result.nodes
    const previous = selectedID.value
    if (!nodes.value.some((node) => node.id === selectedID.value)) {
      selectedID.value =
        nodes.value.find((node) => node.status === 'online')?.id ?? nodes.value[0]?.id ?? ''
    }
    if (selectedID.value && selectedID.value === previous) void loadHistory()
    error.value = ''
    refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    error.value = describeMonitorError(e)
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

async function loadHistory() {
  const id = selectedID.value
  if (!id) {
    history.value = null
    return
  }
  const seq = ++historySeq
  historyLoading.value = history.value?.node !== id
  try {
    const result = await getHistory(id, '1h')
    if (seq !== historySeq) return
    history.value = result
    historyError.value = ''
  } catch (e) {
    if (seq !== historySeq) return
    historyError.value = describeMonitorError(e)
  } finally {
    if (seq === historySeq) historyLoading.value = false
  }
}

function visibility() {
  if (document.hidden) stopTimer()
  else {
    void refresh()
    startTimer()
  }
}

onMounted(() => {
  void refresh()
  startTimer()
  document.addEventListener('visibilitychange', visibility)
})
onUnmounted(() => {
  stopTimer()
  document.removeEventListener('visibilitychange', visibility)
})
watch(() => props.refreshKey, refresh)
watch(selectedID, () => void loadHistory())
</script>

<template>
  <div class="monitor-overview">
    <!-- A failed first read has nothing to show, so the tab answers with one
         centred state instead of a banner above an otherwise blank page. -->
    <div v-if="error && !nodes.length" class="overview-error">
      <EmptyState
        kind="error"
        title="监控概览读取失败"
        :reason="error"
        next="确认节点已接入、面板日志没有 5xx 后重试。"
        cta="重试"
        :busy="loading"
        @action="refresh"
      />
    </div>
    <template v-else>
      <UiAlert v-if="error" type="error" title="监控概览读取失败">
        {{ error }}
        <template #action>
          <UiButton size="small" @click="refresh">重试</UiButton>
        </template>
      </UiAlert>

      <UiCard :bordered="false">
        <UiDescriptions :data="summary" :column="{ xs: 2, sm: 2, md: 3, lg: 3, xl: 6, xxl: 6 }" />
      </UiCard>

      <div v-if="nodes.length" class="node-switcher" role="list" aria-label="节点">
        <span class="switcher-label">节点</span>
        <button
          v-for="node in nodes"
          :key="node.id"
          type="button"
          role="listitem"
          class="node-chip"
          :class="{ active: selected?.id === node.id }"
          @click="selectedID = node.id"
        >
          <strong>{{ node.name }}</strong>
          <StatusTag
            :tone="node.status === 'online' ? 'success' : 'neutral'"
            :text="node.status === 'online' ? '在线' : '离线'"
            dot
          />
          <span class="hint">CPU {{ nodeCPU(node) }}</span>
          <span class="hint">内存 {{ node.snapshot ? percent(node.snapshot.mem.used_pct) : '—' }}</span>
          <span class="hint">心跳 {{ ago(node.last_seen_sec) }}</span>
        </button>
      </div>
      <UiCard v-else-if="!loading" :bordered="false">
        <UiEmpty description="还没有节点接入">
          agent 启动后主动连接面板，节点出现后这里会显示实时指标。
        </UiEmpty>
      </UiCard>

      <UiCard v-if="selected" class="snapshot-card" :bordered="false" title="节点快照">
        <SnapshotMetrics :node="selected" :loading="loading" />
      </UiCard>

      <ChartCard
        v-if="selected"
        class="overview-trend"
        title="最近 1 小时负载"
        :legend="loadSeries.map((item) => ({ key: item.key, label: item.label, tone: item.tone }))"
        :loading="historyLoading"
        :empty="!historyLoading && !history?.points.length"
        :error="history?.points.length ? '' : historyError"
        empty-title="最近一小时还没有采样"
        empty-reason="监控采样每 60 秒写入一次；刚接入的节点需要等待一个周期。"
        empty-next="稍后刷新，或切换到历史页查看更长时间范围。"
        :refreshable="false"
      >
        <MetricChart
          :points="history?.points ?? []"
          :series="loadSeries"
          aria-label="最近一小时平均负载"
        />
      </ChartCard>
    </template>
  </div>
</template>

<style scoped>
.monitor-overview {
  display: flex;
  width: 100%;
  min-width: 0;
  min-height: 0;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--page-gap);
}

.monitor-overview > * {
  flex: 0 0 auto;
}

/* The error state owns the tab's height, so a failed read does not leave the
   panel as a banner above several hundred pixels of nothing. */
.monitor-overview > .overview-error {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  align-items: center;
  justify-content: center;
}

.node-switcher {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding: 0 var(--sp-4);
}

.switcher-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.node-chip {
  display: inline-flex;
  min-height: var(--control-height);
  min-width: 0;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.node-chip:hover,
.node-chip.active {
  border-color: rgb(var(--primary-6));
}

.node-chip.active {
  background: var(--color-fill-1);
}

.node-chip strong {
  font-size: var(--fs-body);
}

.overview-trend {
  flex: 1 1 auto;
  min-height: var(--size-260);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 1500px) {
  .monitor-overview {
    min-height: auto;
    flex: 0 0 auto;
  }

  .overview-trend {
    flex: 0 0 auto;
  }
}
</style>
