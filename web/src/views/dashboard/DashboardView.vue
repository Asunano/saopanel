<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Health, type NodeView } from '../../api'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiIcon,
  UiPageTabs,
  UiSkeleton,
} from '../../components/ui'
import { menu } from '../../state'
import { nodeState, primaryNode, selectNode } from '../../composables/useNodeContext'
import AssetOverview from './AssetOverview.vue'
import DashboardNodes from './DashboardNodes.vue'
import DashboardResourceCards from './DashboardResourceCards.vue'
import DashboardStatus from './DashboardStatus.vue'

type TabTone = 'neutral' | 'success' | 'warning' | 'danger'
interface TabItem {
  key: string
  title: string
  badge?: string
  tone?: TabTone
}
interface DashboardQuickLink {
  path: string
  title: string
  icon: string
}

const route = useRoute()
const router = useRouter()
const nodes = ref<NodeView[]>([])
const health = ref<Health | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
const assetRefresh = ref(0)
let timer: number | undefined
let refreshSeq = 0

// The selected node is the page context even when it is offline: showing a
// different host's numbers would be a silent switch.
const primary = computed(() => {
  const selected = nodes.value.find((node) => node.id === nodeState.nodeId)
  return (
    selected ??
    primaryNode.value ??
    nodes.value.find((node) => node.status === 'online') ??
    nodes.value[0]
  )
})
const onlineCount = computed(() => nodes.value.filter((node) => node.status === 'online').length)
const hasData = computed(() => nodes.value.length > 0 || !!health.value)
const quickLinks = computed<DashboardQuickLink[]>(() =>
  menu.modules
    .filter((module) => ['/site', '/database', '/security', '/logs'].includes(module.path))
    .map((module) => ({ path: module.path, title: module.title, icon: module.icon })),
)

const tabs = computed<TabItem[]>(() => [
  {
    key: 'overview',
    title: '运行概况',
    badge: primary.value?.status === 'online' ? '在线' : '等待',
    tone: primary.value?.status === 'online' ? 'success' : 'warning',
  },
  {
    key: 'nodes',
    title: '节点与接入',
    badge: `${onlineCount.value}/${nodes.value.length}`,
    tone: nodes.value.length > 0 && onlineCount.value === nodes.value.length ? 'success' : 'neutral',
  },
])
const validTabs = new Set(tabs.value.map((item) => item.key))

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return validTabs.has(key) ? key : 'overview'
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'overview') delete query.tab
    else query.tab = key
    void router.replace({ query })
  },
})

function messageOf(value: unknown): string {
  return value instanceof Error ? value.message : String(value)
}

async function refresh() {
  if (refreshing.value) return
  const seq = ++refreshSeq
  refreshing.value = true
  if (!hasData.value) loading.value = true
  try {
    const [nodeResult, healthResult] = await Promise.allSettled([api.nodes(), api.health()])
    if (seq !== refreshSeq) return
    const issues: string[] = []
    if (nodeResult.status === 'fulfilled') nodes.value = nodeResult.value.nodes
    else issues.push(`节点数据：${messageOf(nodeResult.reason)}`)
    if (healthResult.status === 'fulfilled') health.value = healthResult.value
    else issues.push(`面板健康：${messageOf(healthResult.reason)}`)
    error.value = issues.join('；')
    refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function manualRefresh() {
  assetRefresh.value += 1
  void refresh()
}

function scrollToTop() {
  document.getElementById('main-content')?.scrollTo({ top: 0, behavior: 'auto' })
}

onMounted(() => {
  void refresh()
  timer = window.setInterval(() => {
    if (!document.hidden) void refresh()
  }, 10_000)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})

watch(tab, () => {
  void nextTick(scrollToTop)
})

// A node switch re-pulls the page; a late response from the previous node is
// discarded by refreshSeq.
watch(() => nodeState.epoch, () => void refresh())
</script>

<template>
  <PageShell>
    <PageHeader
      title="概览"
      description="主机状态每 10 秒自动刷新，资产概览只在打开页面或手动刷新时读取。"
    >
      <template #extra>
        <span v-if="refreshedAt" class="hint">更新于 {{ refreshedAt }}</span>
        <UiButton :loading="refreshing" @click="manualRefresh">
          <template #icon>
            <UiIcon name="refresh" :size="16" />
          </template>
          刷新
        </UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="error" type="error" title="部分概览数据读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="manualRefresh">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && !hasData" :animation="true" />

    <UiCard v-else-if="!hasData" :bordered="false">
      <UiEmpty description="暂时无法读取主机状态">
        面板健康或节点接口不可用。稍后重试；已有节点不会因此被删除。
      </UiEmpty>
    </UiCard>

    <UiPageTabs v-else v-model:active-key="tab" :items="tabs" aria-label="概览分类">
      <template #tab-overview>
        <DashboardStatus
          :primary="primary"
          :health="health"
          :online-count="onlineCount"
          :node-count="nodes.length"
          :refreshed-at="refreshedAt"
          :quick-links="quickLinks"
          @open-nodes="tab = 'nodes'"
        />
        <DashboardResourceCards :snapshot="primary?.snapshot" :loading="loading" />
        <AssetOverview :refresh-key="assetRefresh" />
      </template>

      <template #tab-nodes>
        <DashboardNodes
          :nodes="nodes"
          :loading="loading || refreshing"
          :selected-id="nodeState.nodeId"
          @select="selectNode"
        />
      </template>
    </UiPageTabs>
  </PageShell>
</template>

<style scoped>
.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
