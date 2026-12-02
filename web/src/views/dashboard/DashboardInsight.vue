<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import {
  describeMonitorError,
  getHistory,
  listEvents,
  type AlertEvent,
  type HistoryResponse,
} from '../../api/monitor'
import {
  ChartCard,
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  type StatusTone,
} from '../../components/ui'
import MetricChart, { type MetricSeries } from '../monitor/components/MetricChart.vue'

const props = defineProps<{ nodeId: string; isAdmin: boolean; refreshKey: number }>()

type Range = '1h' | '24h'
type Mode = 'load' | 'network' | 'disk'

const range = ref<Range>('1h')
const mode = ref<Mode>('load')
const history = ref<HistoryResponse | null>(null)
const chartLoading = ref(false)
const chartError = ref('')
const events = ref<AlertEvent[]>([])
const eventLoading = ref(false)
const eventError = ref('')
let chartSeq = 0
let eventSeq = 0

const modes: { key: Mode; label: string }[] = [
  { key: 'load', label: '负载' },
  { key: 'network', label: '网络' },
  { key: 'disk', label: '磁盘' },
]
const ranges = [
  { key: '1h', label: '1 小时' },
  { key: '24h', label: '24 小时' },
]

const chartTitle = computed(
  () => ({ load: '运行负载', network: '网络吞吐', disk: '磁盘使用率' })[mode.value],
)
const series = computed<MetricSeries[]>(() => {
  if (mode.value === 'network') {
    return [
      { key: 'net_rx', label: '下行', tone: 'info', factor: 1 / 1024, suffix: ' KiB/s' },
      { key: 'net_tx', label: '上行', tone: 'success', factor: 1 / 1024, suffix: ' KiB/s' },
    ]
  }
  if (mode.value === 'disk') {
    return [{ key: 'disk_pct', label: '根盘使用率', tone: 'warning', suffix: '%' }]
  }
  return [
    { key: 'load1', label: '1 分钟', tone: 'info', suffix: '' },
    { key: 'load5', label: '5 分钟', tone: 'success', suffix: '' },
    { key: 'load15', label: '15 分钟', tone: 'warning', suffix: '' },
  ]
})
const legend = computed(() =>
  series.value.map((item) => ({ key: item.key, label: item.label, tone: item.tone })),
)

function setRange(key: string) {
  range.value = key === '24h' ? '24h' : '1h'
}

function severityTone(value: string): StatusTone {
  if (value === 'critical') return 'danger'
  if (value === 'warning') return 'warning'
  return 'info'
}

function severityText(value: string): string {
  if (value === 'critical') return '严重'
  if (value === 'warning') return '警告'
  return '提示'
}

function time(value: number): string {
  return new Date(value * 1000).toLocaleString('zh-CN', { hour12: false })
}

async function loadChart() {
  if (!props.isAdmin) return
  const seq = ++chartSeq
  chartLoading.value = !history.value
  try {
    const result = await getHistory(props.nodeId, range.value)
    if (seq !== chartSeq) return
    history.value = result
    chartError.value = ''
  } catch (error) {
    if (seq !== chartSeq) return
    chartError.value = describeMonitorError(error)
  } finally {
    if (seq === chartSeq) chartLoading.value = false
  }
}

async function loadEvents() {
  if (!props.isAdmin) return
  const seq = ++eventSeq
  eventLoading.value = !events.value.length
  try {
    events.value = await listEvents('all', props.nodeId, 6)
    eventError.value = ''
  } catch (error) {
    if (seq !== eventSeq) return
    eventError.value = describeMonitorError(error)
  } finally {
    if (seq === eventSeq) eventLoading.value = false
  }
}

function reload() {
  void loadChart()
  void loadEvents()
}

watch(range, loadChart)
watch(
  () => [props.nodeId, props.refreshKey, props.isAdmin],
  reload,
)
onMounted(reload)
</script>

<template>
  <div class="insights">
    <ChartCard
      class="insight-chart"
      :title="chartTitle"
      :legend="legend"
      :ranges="ranges"
      :range="range"
      :loading="chartLoading"
      :empty="isAdmin && !history?.points.length"
      :error="history?.points.length ? '' : chartError"
      empty-title="暂无历史采样"
      empty-reason="监控采样每 60 秒写入一次；刚接入的节点需要等待一个周期。"
      empty-next="稍后刷新，或先确认节点在线。"
      :refreshable="false"
      @update:range="setRange"
    >
      <template #tools>
        <div class="mode-tabs" role="group" aria-label="图表指标">
          <button
            v-for="item in modes"
            :key="item.key"
            type="button"
            class="mode-tab"
            :class="{ active: mode === item.key }"
            :aria-pressed="mode === item.key"
            @click="mode = item.key"
          >
            {{ item.label }}
          </button>
        </div>
      </template>
      <EmptyState
        v-if="!isAdmin"
        title="监控历史仅管理员可见"
        reason="当前账号没有读取节点时间序列的权限。"
        next="如需查看资源趋势，请使用管理员账号。"
      />
      <template v-else>
        <UiAlert v-if="chartError && history?.points.length" type="error" title="趋势刷新失败">
          {{ chartError }}；继续显示上一次成功读取的数据。
        </UiAlert>
        <MetricChart
          :points="history?.points ?? []"
          :series="series"
          :aria-label="`${chartTitle}历史曲线`"
        />
      </template>
    </ChartCard>

    <UiCard class="event-card" :bordered="false">
      <div class="event-head">
        <div>
          <h2>最近事件</h2>
          <span class="hint">当前节点的最近告警事件</span>
        </div>
        <RouterLink class="event-link" :to="{ path: '/monitor', query: { tab: 'alerts', sub: 'events' } }">
          查看全部
        </RouterLink>
      </div>

      <UiAlert v-if="eventError" type="error" title="事件读取失败">
        {{ eventError }}
        <template #action>
          <UiButton size="small" @click="loadEvents">重试</UiButton>
        </template>
      </UiAlert>
      <UiSkeleton v-if="eventLoading" :animation="true" />
      <EmptyState
        v-else-if="!eventLoading && !events.length && !eventError"
        :title="isAdmin ? '暂无告警事件' : '仅管理员可见'"
        :reason="isAdmin ? '阈值触发后，事件会出现在这里。' : '当前账号不会发起监控请求。'"
        :next="isAdmin ? '可在监控页配置告警规则。' : '使用管理员账号查看。'"
      />
      <ol v-else class="event-list">
        <li v-for="event in events" :key="event.id">
          <StatusTag :tone="severityTone(event.severity)" :text="severityText(event.severity)" dot />
          <div class="event-body">
            <strong>{{ event.rule_name }}</strong>
            <span class="hint">{{ event.message }}</span>
          </div>
          <time>{{ time(event.started_at) }}</time>
        </li>
      </ol>
    </UiCard>
  </div>
</template>

<style scoped>
.insights {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(320px, 1fr);
  align-items: stretch;
  gap: var(--sp-16);
  height: 100%;
  min-width: 0;
}

.insight-chart {
  height: 100%;
  min-height: 260px;
}

.mode-tabs {
  display: inline-flex;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.mode-tab {
  min-height: var(--control-height-sm);
  padding: 0 var(--sp-8);
  border: 0;
  border-right: 1px solid var(--color-border-2);
  background: var(--color-bg-2);
  color: var(--color-text-3);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.mode-tab:last-child {
  border-right: 0;
}

.mode-tab.active,
.mode-tab:hover {
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.event-card {
  display: flex;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
}

.event-card > :deep(*) {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}

.event-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.event-head h2 {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-section);
  font-weight: 600;
}

.event-link {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  text-decoration: none;
}

.event-link:hover {
  text-decoration: underline;
}

.event-list {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}

.event-list li {
  display: flex;
  min-width: 0;
  align-items: flex-start;
  gap: var(--sp-8);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.event-list li:last-child {
  padding-bottom: 0;
  border-bottom: 0;
}

.event-body {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
}

.event-body strong,
.event-body .hint {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.event-list time {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

@media (max-width: 1500px) {
  .insights {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 720px) {
  .event-list li {
    flex-wrap: wrap;
  }

  .event-list time {
    flex-basis: 100%;
  }
}
</style>
