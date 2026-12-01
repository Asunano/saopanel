<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import type { NodeView } from '../../../api'
import { describeMonitorError, getMonitorOverview, type MonitorOverview } from '../../../api/monitor'
import { UiAlert, UiButton, UiCard, UiDescriptions, UiEmpty, UiTag } from '../../../components/ui'
import SnapshotMetrics from './SnapshotMetrics.vue'
import { ago, percent } from '../format'

const props = defineProps<{ refreshKey: number }>()
const overview = ref<MonitorOverview | null>(null)
const nodes = ref<NodeView[]>([])
const selectedID = ref('')
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
let timer: number | undefined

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
    if (!nodes.value.some((node) => node.id === selectedID.value)) {
      selectedID.value =
        nodes.value.find((node) => node.status === 'online')?.id ?? nodes.value[0]?.id ?? ''
    }
    error.value = ''
    refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    error.value = describeMonitorError(e)
  } finally {
    loading.value = false
    refreshing.value = false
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
</script>

<template>
  <UiAlert v-if="error" type="error" title="监控概览读取失败">
    {{ error }}
    <template #action>
      <UiButton size="small" @click="refresh">重试</UiButton>
    </template>
  </UiAlert>

  <UiCard :bordered="false">
    <UiDescriptions :data="summary" :column="{ xs: 2, sm: 2, md: 3, lg: 3, xl: 6, xxl: 6 }" />
  </UiCard>

  <UiCard :bordered="false" title="节点">
    <div v-if="loading" class="hint">正在读取节点状态…</div>
    <UiEmpty v-else-if="nodes.length === 0 && !error" description="还没有节点接入">
      agent 启动后主动连接面板，节点出现后这里会显示实时指标。
    </UiEmpty>
    <div v-else class="node-grid">
      <button
        v-for="node in nodes"
        :key="node.id"
        type="button"
        class="node-card"
        :class="{ active: selected?.id === node.id }"
        @click="selectedID = node.id"
      >
        <span class="node-head">
          <strong>{{ node.name }}</strong>
          <UiTag :color="node.status === 'online' ? 'green' : 'gray'" size="small">
            {{ node.status === 'online' ? '在线' : '离线' }}
          </UiTag>
        </span>
        <span class="hint">{{ node.os }}/{{ node.arch }} · agent {{ node.agent_version }}</span>
        <span class="node-line">CPU {{ nodeCPU(node) }}</span>
        <span class="node-line">
          内存 {{ node.snapshot ? percent(node.snapshot.mem.used_pct) : '—' }}
        </span>
        <span class="hint">最后心跳 {{ ago(node.last_seen_sec) }}</span>
      </button>
    </div>
  </UiCard>

  <UiCard v-if="selected" :bordered="false" title="节点快照">
    <SnapshotMetrics :node="selected" :loading="loading" />
  </UiCard>
</template>

<style scoped>
.node-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: var(--sp-12);
}

.node-card {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.node-card:hover,
.node-card.active {
  border-color: rgb(var(--primary-6));
}

.node-card.active {
  background: var(--color-fill-1);
}

.node-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.node-line {
  font-size: var(--fs-body);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
