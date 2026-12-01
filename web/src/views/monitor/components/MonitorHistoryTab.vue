<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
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
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiSelect,
  UiSkeleton,
} from '../../../components/ui'
import MetricChart from './MetricChart.vue'

const props = defineProps<{ refreshKey: number }>()
const nodes = nodeList
const node = computed({
  get: () => nodeState.nodeId,
  set: (id: string) => {
    selectNode(id)
  },
})
const range = ref<'1h' | '24h' | '7d'>('1h')
const history = ref<HistoryResponse | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
let timer: number | undefined
let historySeq = 0

const rangeOptions = [
  { label: '最近 1 小时', value: '1h' },
  { label: '最近 24 小时', value: '24h' },
  { label: '最近 7 天', value: '7d' },
]
const nodeOptions = computed(() =>
  [
    { label: '自动（最近活跃）', value: '' },
    ...nodes.value.map((item) => ({
      label: `${item.name}${item.status === 'online' ? '' : '（离线）'}`,
      value: item.id,
    })),
  ],
)
const span = computed(() => {
  if (!history.value) return '—'
  const from = new Date(history.value.from * 1000)
  const to = new Date(history.value.to * 1000)
  return `${from.toLocaleString('zh-CN', { hour12: false })} → ${to.toLocaleTimeString('zh-CN', { hour12: false })}`
})
const step = computed(() => {
  const sec = history.value?.step_sec ?? 0
  return sec >= 60 ? `${Math.round(sec / 60)} 分钟/点` : `${sec} 秒/点`
})

async function loadHistory() {
  const seq = ++historySeq
  refreshing.value = true
  try {
    const result = await getHistory(node.value, range.value)
    if (seq !== historySeq) return
    history.value = result
    error.value = ''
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

onMounted(() => {
  void load()
  startTimer()
})
onUnmounted(stopTimer)
watch(range, loadHistory)
watch(node, loadHistory)
watch(() => props.refreshKey, load)
</script>

<template>
  <UiAlert v-if="nodeState.error" type="warning" title="节点上下文">
    {{ nodeState.error }}
  </UiAlert>

  <UiAlert v-if="error" type="error" title="历史指标读取失败">
    {{ error }}
    <template #action>
      <UiButton size="small" @click="load">重试</UiButton>
    </template>
  </UiAlert>

  <UiCard :bordered="false" title="历史曲线">
    <div class="toolbar">
      <div class="field">
        <UiSelect v-model="node" :options="nodeOptions" placeholder="选择节点" />
      </div>
      <div class="field">
        <UiSelect v-model="range" :options="rangeOptions" />
      </div>
      <UiButton :loading="refreshing" @click="loadHistory">刷新</UiButton>
      <span class="hint">
        {{ history?.count ?? 0 }} 个点 · {{ step }} · {{ span }}
      </span>
    </div>

    <UiSkeleton v-if="loading && !history" :animation="true" />
    <UiEmpty v-else-if="nodes.length === 0" description="还没有可选节点">
      agent 接入并上报快照后，这里会生成持久化历史。
    </UiEmpty>
    <UiEmpty
      v-else-if="!history?.points.length"
      description="所选范围还没有采样点"
    >
      监控采样每 60 秒写入一次；刚启动的面板需要等待一个采样周期。
    </UiEmpty>
    <div v-else class="chart-grid">
      <MetricChart
        :points="history.points"
        metric="cpu"
        title="CPU 使用率"
        unit="%"
        tone="blue"
      />
      <MetricChart
        :points="history.points"
        metric="mem_pct"
        title="内存使用率"
        unit="%"
        tone="green"
      />
      <MetricChart
        :points="history.points"
        metric="disk_pct"
        title="根盘使用率"
        unit="%"
        tone="orange"
      />
      <MetricChart
        :points="history.points"
        metric="load1"
        title="1 分钟负载"
        unit=""
        tone="violet"
      />
    </div>
  </UiCard>
</template>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.field {
  width: 190px;
  max-width: 100%;
}

.chart-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: var(--sp-12);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .field {
    flex: 1 1 100%;
    width: 100%;
  }
}
</style>
