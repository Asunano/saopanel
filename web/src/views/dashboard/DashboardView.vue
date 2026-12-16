<script setup lang="ts">
// Single-node home: the current node's live state. CPU/memory/disk/load,
// network and disk IO (one card, two modes), and installed applications.
// History lives in the monitor page; multi-node management is a later page.
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, type AgentInventory, type Health, type NodeView } from '../../api'
import {
  EmptyState,
  PageShell,
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiSkeleton,
  UiTag,
  statusColor,
} from '../../components/ui'
import { nodeState, primaryNode } from '../../composables/useNodeContext'
import DashboardApps from './DashboardApps.vue'
import DashboardResourceCards from './DashboardResourceCards.vue'
import NetworkDiskDetails from './NetworkDiskDetails.vue'
import { uptime } from './format'

const nodes = ref<NodeView[]>([])
const health = ref<Health | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
const dataRefresh = ref(0)
const inventory = ref<AgentInventory | null>(null)
const inventoryError = ref('')
// lastCPU survives one refresh cycle: a snapshot that is warming up (or is
// briefly absent) must not turn an already visible percentage back into "—".
const lastCPU = ref<{ nodeId: string; usage_pct: number; estimated: boolean } | null>(null)
let timer: number | undefined
let refreshSeq = 0
let inventorySeq = 0

const primary = computed(() => {
  const selected = nodes.value.find((node) => node.id === nodeState.nodeId)
  // The context store is loaded once per selection, while this page polls
  // /nodes every 5 s. Reading the store first froze the live cards on the first
  // snapshot: the network / disk IO card never gained a second sample and its
  // rates never moved. The local list is the live one; the store is only the
  // fallback while that list is still empty.
  return (
    selected ??
    nodes.value.find((node) => node.status === 'online') ??
    nodes.value[0] ??
    primaryNode.value
  )
})
const online = computed(() => primary.value?.status === 'online')
const hostname = computed(
  () => primary.value?.snapshot?.hostname || primary.value?.name || '未命名节点',
)
const nodeMeta = computed(() => {
  const node = primary.value
  if (!node) return ''
  const parts = [`${node.os || '—'}/${node.arch || '—'}`]
  if (node.agent_version) parts.push(`agent ${node.agent_version}`)
  const seconds = node.snapshot?.uptime_sec
  if (seconds) parts.push(`已运行 ${uptime(seconds)}`)
  return parts.join(' · ')
})
const hasData = computed(() => nodes.value.length > 0 || !!health.value)
const fallbackCPU = computed(() =>
  lastCPU.value && lastCPU.value.nodeId === primary.value?.id ? lastCPU.value : undefined,
)

function messageOf(value: unknown): string {
  return value instanceof Error ? value.message : String(value)
}

function rememberCPU(
  nodeId: string,
  cpu?: { usage_pct?: number; warming_up?: boolean; estimated?: boolean },
) {
  if (!cpu || cpu.warming_up || typeof cpu.usage_pct !== 'number') return
  lastCPU.value = { nodeId, usage_pct: cpu.usage_pct, estimated: cpu.estimated === true }
}

function rememberSnapshotCPU(node?: NodeView) {
  if (!node?.snapshot) return
  rememberCPU(node.id, node.snapshot.cpu)
}

async function loadInventory(nodeId: string) {
  if (!nodeId) {
    inventorySeq += 1
    inventory.value = null
    inventoryError.value = ''
    return
  }
  const seq = ++inventorySeq
  try {
    const result = await api.nodeInventory(nodeId)
    if (seq !== inventorySeq) return
    inventory.value = result
    inventoryError.value = ''
    rememberCPU(nodeId, result.host?.cpu)
  } catch (e) {
    if (seq !== inventorySeq) return
    if (inventory.value?.node_id !== nodeId) inventory.value = null
    inventoryError.value = messageOf(e)
  }
}

async function refresh() {
  if (refreshing.value) return
  const seq = ++refreshSeq
  const epoch = nodeState.epoch
  // Start the inventory GET in the same tick as the node list: it only needs
  // the selected node id, which the URL state already knows on every refresh
  // after the first. Waiting for /nodes first made the CPU card arrive one
  // round-trip later than the rest of the dashboard.
  const startNodeID = nodeState.nodeId || primary.value?.id || ''
  const inventoryStarted = startNodeID ? loadInventory(startNodeID) : Promise.resolve()
  refreshing.value = true
  if (!hasData.value) loading.value = true
  try {
    const [nodeResult, healthResult] = await Promise.allSettled([api.nodes(), api.health()])
    if (seq !== refreshSeq) return
    const issues: string[] = []
    if (nodeResult.status === 'fulfilled') {
      nodes.value = nodeResult.value.nodes
      rememberSnapshotCPU(primary.value)
    } else {
      issues.push(`节点数据：${messageOf(nodeResult.reason)}`)
    }
    if (healthResult.status === 'fulfilled') health.value = healthResult.value
    else issues.push(`面板健康：${messageOf(healthResult.reason)}`)
    if (nodeResult.status === 'fulfilled' && epoch === nodeState.epoch) {
      // The guess was wrong (first load without a selected node, or the
      // preferred node changed): re-read inventory for the resolved node.
      const nodeID = primary.value?.id ?? ''
      if (nodeID && nodeID !== startNodeID) await loadInventory(nodeID)
      await inventoryStarted
      if (seq !== refreshSeq) return
      if (inventoryError.value) issues.push(`节点清单：${inventoryError.value}`)
    }
    error.value = issues.join('；')
    refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function manualRefresh() {
  dataRefresh.value += 1
  void refresh()
}

onMounted(() => {
  void refresh()
  timer = window.setInterval(() => {
    if (!document.hidden) void refresh()
  }, 5_000)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})

// The current node can still change from the single global context (for example
// after a future multi-node page); refresh the live values when it does.
watch(() => nodeState.epoch, () => {
  dataRefresh.value += 1
  inventory.value = null
  inventoryError.value = ''
  lastCPU.value = null
  void refresh()
})
</script>

<template>
  <PageShell class="dashboard-page">
    <UiAlert v-if="error" type="error" title="部分数据读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="manualRefresh">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && !hasData" :animation="true" />

    <UiCard v-else-if="!hasData">
      <UiEmpty description="暂时无法读取当前节点状态">
        面板健康或节点接口不可用。稍后重试。
      </UiEmpty>
    </UiCard>

    <template v-else>
      <div class="node-line">
        <div class="node-identity">
          <strong>{{ hostname }}</strong>
          <UiTag size="small" :color="statusColor(online ? 'success' : 'neutral')">
            {{ online ? '在线' : '离线' }}
          </UiTag>
        </div>
        <span class="node-meta">{{ nodeMeta }}</span>
        <span v-if="!online" class="hint">节点离线，展示最后一次快照</span>
        <div class="node-actions">
          <span v-if="refreshedAt" class="hint">更新于 {{ refreshedAt }}</span>
          <UiButton size="small" :loading="refreshing" @click="manualRefresh">刷新</UiButton>
        </div>
      </div>

      <DashboardResourceCards
        v-if="primary?.snapshot || inventory?.host"
        :snapshot="primary?.snapshot"
        :inventory="inventory ?? undefined"
        :fallback-cpu="fallbackCPU"
      />
      <UiCard v-else>
        <EmptyState
          title="等待主机指标"
          reason="节点已连接，但首份快照尚未到达。"
          next="快照通常在一个上报周期内到达；可以稍后刷新。"
        />
      </UiCard>

      <div class="live-grid">
        <NetworkDiskDetails :snapshot="primary?.snapshot" />
        <DashboardApps :refresh-key="dataRefresh" />
      </div>
    </template>
  </PageShell>
</template>

<style scoped>
.node-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-16);
  padding: 0 var(--sp-4);
}

.node-identity {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-8);
}

.node-identity strong {
  font-size: var(--fs-section);
  font-weight: 600;
}

.node-meta {
  flex: 1 1 auto;
  min-width: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.node-actions {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-left: auto;
}

.live-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
  align-items: stretch;
  gap: var(--sp-16);
  min-width: 0;
}

.live-grid > * {
  min-width: 0;
  min-height: 0;
}

@media (max-width: 1200px) {
  .live-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 720px) {
  .node-actions {
    margin-left: 0;
  }
}
</style>
