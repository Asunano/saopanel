<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  describeMonitorError,
  getHistory,
  type HistoryResponse,
} from '../../../api/monitor'
import {
  loadNodes as refreshNodes,
  nodeList,
  nodeState,
  selectNode,
} from '../../../composables/useNodeContext'
import {
  ChartCard,
  EmptyState,
  Toolbar,
  UiAlert,
  UiButton,
  UiSelect,
  UiSkeleton,
  UiSkeletonShape,
  UiTag,
  statusColor,
} from '../../../components/ui'
import MetricChart, { type MetricSeries } from './MetricChart.vue'

const props = defineProps<{ refreshKey: number }>()
const route = useRoute()
const router = useRouter()
const nodes = nodeList
const node = computed({
  get: () => nodeState.nodeId,
  set: (id: string) => {
    selectNode(id)
  },
})
const range = computed<'1h' | '24h' | '7d'>({
  get: () => {
    const key = String(route.query.range ?? '')
    return key === '24h' || key === '7d' ? key : '1h'
  },
  set: (key) => {
    const query = { ...route.query }
    if (key === '1h') delete query.range
    else query.range = key
    void router.replace({ query })
  },
})
const history = ref<HistoryResponse | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
let timer: number | undefined
let historySeq = 0

const rangeOptions = [
  { label: '1 小时', value: '1h' },
  { label: '24 小时', value: '24h' },
  { label: '7 天', value: '7d' },
]
const nodeOptions = computed(() => [
  { label: '自动（最近活跃）', value: '' },
  ...nodes.value.map((item) => ({
    label: `${item.name}${item.status === 'online' ? '' : '（离线）'}`,
    value: item.id,
  })),
])
const step = computed(() => {
  const sec = history.value?.step_sec ?? 0
  if (!sec) return '—'
  return sec >= 60 ? `${Math.round(sec / 60)} 分钟/点` : `${sec} 秒/点`
})
const selectedOnline = computed(() => {
  if (!node.value) return true
  return nodes.value.find((item) => item.id === node.value)?.status === 'online'
})

const loadSeries: MetricSeries[] = [
  { key: 'load1', label: '1 分钟', tone: 'info', suffix: '' },
  { key: 'load5', label: '5 分钟', tone: 'success', suffix: '' },
  { key: 'load15', label: '15 分钟', tone: 'warning', suffix: '' },
]
const cpuSeries: MetricSeries[] = [{ key: 'cpu', label: 'CPU', tone: 'info', suffix: '%' }]
const memSeries: MetricSeries[] = [{ key: 'mem_pct', label: '内存', tone: 'success', suffix: '%' }]
const diskSeries: MetricSeries[] = [{ key: 'disk_pct', label: '根盘', tone: 'warning', suffix: '%' }]
const networkSeries: MetricSeries[] = [
  { key: 'net_rx', label: '下行', tone: 'info', factor: 1 / 1024, suffix: ' KiB/s' },
  { key: 'net_tx', label: '上行', tone: 'success', factor: 1 / 1024, suffix: ' KiB/s' },
]

function setRange(key: string) {
  range.value = key === '24h' ? '24h' : key === '7d' ? '7d' : '1h'
}

async function loadHistory() {
  const seq = ++historySeq
  refreshing.value = true
  try {
    const result = await getHistory(node.value, range.value)
    if (seq !== historySeq) return
    history.value = result
    error.value = ''
    refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    if (seq !== historySeq) return
    error.value = describeMonitorError(e)
  } finally {
    if (seq === historySeq) {
      loading.value = false
      refreshing.value = false
    }
  }
}

async function load() {
  await refreshNodes(true)
  await loadHistory()
}

function stopTimer() {
  if (timer) window.clearInterval(timer)
  timer = undefined
}

function startTimer() {
  stopTimer()
  if (!document.hidden) timer = window.setInterval(() => void loadHistory(), 60_000)
}

function visibility() {
  if (document.hidden) stopTimer()
  else {
    void loadHistory()
    startTimer()
  }
}

onMounted(() => {
  void load()
  startTimer()
  document.addEventListener('visibilitychange', visibility)
})
onUnmounted(() => {
  stopTimer()
  document.removeEventListener('visibilitychange', visibility)
})
watch(range, loadHistory)
watch(node, loadHistory)
watch(() => props.refreshKey, load)
</script>

<template>
  <div class="history-workspace">
    <Toolbar class="history-toolbar" :ariaLabel="'历史指标范围'">
      <template #start>
        <div class="node-field" role="group" aria-label="'节点'">
          <span class="field-label">节点</span>
          <UiSelect
            v-model="node"
            class="node-select"
            :options="nodeOptions"
            placeholder="选择节点"
          />
        </div>
        <div class="range-group" role="group" aria-label="'时间范围'">
          <UiButton
            v-for="item in rangeOptions"
            :key="item.value"
            size="small"
            :type="range === item.value ? 'primary' : 'secondary'"
            :aria-pressed="range === item.value"
            @click="setRange(item.value)"
          >
            {{ item.label }}
          </UiButton>
        </div>
      </template>
      <template #context>
        <UiTag v-if="nodes.length" size="small" :color="statusColor(selectedOnline ? 'success' : 'neutral')">
          {{ selectedOnline ? '在线' : '离线' }}
        </UiTag>
        <span class="hint">{{ history?.count ?? 0 }} 点 · {{ step }}</span>
      </template>
      <template #end>
        <span v-if="refreshedAt" class="hint">更新于 {{ refreshedAt }}</span>
        <UiButton :loading="refreshing" @click="loadHistory">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="nodeState.error" type="warning" title="节点上下文">
      {{ nodeState.error }}
    </UiAlert>
    <UiAlert v-if="error && history?.points.length" type="error" title="历史指标刷新失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="loadHistory">重试</UiButton>
      </template>
    </UiAlert>

    <!-- Five chart cards are on the way: one plot block per cell, in the same
         grid the loaded charts use (the first spans both columns). -->
    <div v-if="loading && !history" class="history-grid">
      <UiSkeleton
        v-for="index in 5"
        :key="index"
        class="history-skeleton"
        :class="{ full: index === 1 }"
        :animation="true"
      >
        <UiSkeletonShape class="history-skeleton-plot" />
      </UiSkeleton>
    </div>
    <EmptyState
      v-else-if="nodes.length === 0"
      title="还没有可选节点"
      reason="agent 接入并上报快照后，这里会生成持久化历史。"
      next="先完成节点接入，再回到此页查看时间序列。"
    />
    <EmptyState
      v-else-if="!history?.points.length"
      :kind="error ? 'error' : 'empty'"
      :title="error ? '历史指标读取失败' : '所选范围还没有采样点'"
      :reason="error || '监控采样每 60 秒写入一次；刚启动的面板需要等待一个采样周期。'"
      :next="error ? '检查监控存储或稍后重试。' : '切换时间范围或稍后刷新。'"
      :cta="error ? '重试' : ''"
      @action="loadHistory"
    />
    <div v-else class="history-grid">
      <ChartCard
        class="history-chart full"
        fill
        title="平均负载"
        description="1 / 5 / 15 分钟系统负载共用同一时间范围"
        :legend="loadSeries.map((item) => ({ key: item.key, label: item.label, tone: item.tone }))"
        :refreshable="false"
      >
        <MetricChart :points="history.points" :series="loadSeries" :ariaLabel="'平均负载历史曲线'" />
      </ChartCard>
      <ChartCard
        class="history-chart"
        fill
        title="CPU 使用率"
        :legend="[{ label: 'CPU', tone: 'info' }]"
        :refreshable="false"
      >
        <MetricChart :points="history.points" :series="cpuSeries" :ariaLabel="'CPU 使用率历史曲线'" />
      </ChartCard>
      <ChartCard
        class="history-chart"
        fill
        title="内存使用率"
        :legend="[{ label: '内存', tone: 'success' }]"
        :refreshable="false"
      >
        <MetricChart :points="history.points" :series="memSeries" :ariaLabel="'内存使用率历史曲线'" />
      </ChartCard>
      <ChartCard
        class="history-chart"
        fill
        title="根盘使用率"
        :legend="[{ label: '根盘', tone: 'warning' }]"
        :refreshable="false"
      >
        <MetricChart :points="history.points" :series="diskSeries" :ariaLabel="'根盘使用率历史曲线'" />
      </ChartCard>
      <ChartCard
        class="history-chart"
        fill
        title="网络吞吐"
        :legend="[
          { label: '下行', tone: 'info' },
          { label: '上行', tone: 'success' },
        ]"
        :refreshable="false"
      >
        <MetricChart :points="history.points" :series="networkSeries" :ariaLabel="'网络吞吐历史曲线'" />
      </ChartCard>
    </div>
  </div>
</template>

<style scoped>
.history-workspace {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-16);
}

.history-toolbar {
  flex: 0 0 auto;
}

.node-field {
  display: flex;
  width: var(--size-300);
  max-width: 100%;
  align-items: center;
  gap: var(--sp-8);
}

.field-label {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.node-select {
  min-width: 0;
  flex: 1;
  width: 100%;
}

.range-group {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.history-grid {
  display: grid;
  flex: 1 1 auto;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  grid-template-rows: minmax(300px, 1.35fr) minmax(220px, 1fr) minmax(220px, 1fr);
  grid-auto-rows: minmax(220px, 1fr);
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  padding-right: var(--sp-4);
}

.full {
  grid-column: 1 / -1;
}

/* Each cell holds a chart card, so the block takes the whole cell. `height:
   auto` drops the library's fixed square so the flex stretch can fill it. */
.history-skeleton {
  display: flex;
  min-height: 0;
}

.history-skeleton-plot {
  width: 100%;
  height: auto;
  flex: 1;
}

.history-chart {
  height: 100%;
  min-height: 0;
}

@media (max-width: 720px) {
  .node-field {
    width: 100%;
  }

  .history-grid {
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: none;
    grid-auto-rows: minmax(240px, auto);
    overflow-y: visible;
    padding-right: 0;
  }

  .full {
    grid-column: auto;
  }
}
</style>
