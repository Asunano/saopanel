<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Health, type NodeView } from '../../../api'
import { UiAlert, UiButton, UiCard, UiDescriptions, UiTag } from '../../../components/ui'
import PanelTlsCard from '../../../components/PanelTlsCard.vue'
import SnapshotMetrics from '../../monitor/components/SnapshotMetrics.vue'
import { uptimeMS } from '../../monitor/format'
import AppServiceList from './AppServiceList.vue'

const props = defineProps<{ refreshKey: number; admin: boolean }>()
const health = ref<Health | null>(null)
const nodes = ref<NodeView[]>([])
const selectedID = ref('')
const loading = ref(true)
const refreshing = ref(false)
const healthError = ref('')
const nodesError = ref('')
const refreshedAt = ref('')

const selectedNode = computed(
  () => nodes.value.find((node) => node.id === selectedID.value) ?? nodes.value[0] ?? null,
)
const healthStatus = computed(() => {
  if (!health.value) return '未知'
  return health.value.ok && health.value.db === 'ok' ? '健康' : '异常'
})
const healthColour = computed(() => {
  if (!health.value) return 'gray'
  return health.value.ok && health.value.db === 'ok' ? 'green' : 'red'
})
const panelFacts = computed(() => [
  { label: '面板版本', value: health.value?.version || '—' },
  { label: '提交', value: health.value?.commit || '—' },
  { label: '数据目录', value: health.value?.data_dir || '—' },
  { label: '数据库健康', value: health.value?.db || '—' },
  { label: '面板运行时长', value: uptimeMS(health.value?.uptime_ms) },
])

async function refresh() {
  if (refreshing.value) return
  refreshing.value = true
  const [healthResult, nodesResult] = await Promise.allSettled([api.health(), api.nodes()])
  if (healthResult.status === 'fulfilled') {
    health.value = healthResult.value
    healthError.value = ''
  } else {
    healthError.value =
      healthResult.reason instanceof Error ? healthResult.reason.message : '面板健康检查失败'
  }
  if (nodesResult.status === 'fulfilled') {
    nodes.value = nodesResult.value.nodes
    if (!nodes.value.some((node) => node.id === selectedID.value)) {
      selectedID.value =
        nodes.value.find((node) => node.status === 'online')?.id ?? nodes.value[0]?.id ?? ''
    }
    nodesError.value = ''
  } else {
    nodesError.value =
      nodesResult.reason instanceof Error ? nodesResult.reason.message : '节点状态读取失败'
  }
  refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  loading.value = false
  refreshing.value = false
}

onMounted(refresh)
watch(() => props.refreshKey, refresh)
</script>

<template>
  <UiAlert v-if="healthError" type="error" title="面板健康检查失败">
    {{ healthError }}
  </UiAlert>
  <UiAlert v-if="nodesError" type="warning" title="节点状态读取失败">
    {{ nodesError }}
  </UiAlert>

  <div class="overview-top">
    <UiCard :bordered="false" title="面板信息">
      <div class="panel-head">
        <UiTag :color="healthColour" size="small">{{ healthStatus }}</UiTag>
        <span class="hint">数据来自 /api/health · 最后刷新 {{ refreshedAt || '—' }}</span>
        <span class="spacer" />
        <UiButton size="small" :loading="refreshing" @click="refresh">刷新</UiButton>
      </div>
      <UiDescriptions
        :data="panelFacts"
        :column="{ xs: 1, sm: 2, md: 2, lg: 2, xl: 2, xxl: 2 }"
      />
    </UiCard>

    <PanelTlsCard :health="health" :loading="loading" />
  </div>

  <UiCard :bordered="false" title="节点快照">
    <div v-if="nodes.length > 1" class="node-tabs">
      <UiButton
        v-for="node in nodes"
        :key="node.id"
        size="small"
        :type="selectedNode?.id === node.id ? 'primary' : 'secondary'"
        @click="selectedID = node.id"
      >
        {{ node.name }}
      </UiButton>
    </div>
    <SnapshotMetrics :node="selectedNode" :loading="loading" :error="nodesError" />
  </UiCard>

  <AppServiceList v-if="admin" />
</template>

<style scoped>
.overview-top {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--sp-16);
  align-items: start;
}

.panel-head,
.node-tabs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.panel-head {
  margin-bottom: var(--sp-12);
}

.node-tabs {
  margin-bottom: var(--sp-12);
}

.spacer {
  flex: 1 1 auto;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (min-width: 1024px) {
  .overview-top {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
