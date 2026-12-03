<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Health, type NodeView } from '../../api'
import {
  EmptyState,
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiPageTabs,
  UiSkeleton,
  type StatusTone,
} from '../../components/ui'
import { session } from '../../state'
import { nodeState, primaryNode, selectNode } from '../../composables/useNodeContext'
import AssetOverview from './AssetOverview.vue'
import DashboardApps from './DashboardApps.vue'
import DashboardInsight from './DashboardInsight.vue'
import DashboardNodes from './DashboardNodes.vue'
import DashboardResourceCards from './DashboardResourceCards.vue'
import DashboardStatus from './DashboardStatus.vue'

interface TabItem {
  key: string
  title: string
  badge?: string
  tone?: StatusTone
}

const route = useRoute()
const router = useRouter()
const nodes = ref<NodeView[]>([])
const health = ref<Health | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
const dataRefresh = ref(0)
let timer: number | undefined
let refreshSeq = 0

const isAdmin = computed(() => session.user?.role === 'admin')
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
  dataRefresh.value += 1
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

watch(() => nodeState.epoch, () => {
  dataRefresh.value += 1
  void refresh()
})
</script>

<template>
  <PageShell class="dashboard-page" fill>
    <PageHeader
      title="概览"
      description="主机资源、已安装软件和最近告警；状态每 10 秒自动刷新。"
      compact
      description-collapsible
    >
      <template #extra>
        <span v-if="refreshedAt" class="hint">更新于 {{ refreshedAt }}</span>
        <UiButton :loading="refreshing" @click="manualRefresh">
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

    <UiPageTabs v-else v-model:active-key="tab" :items="tabs" fill aria-label="概览分类">
      <template #extra>
        <DashboardStatus
          :primary="primary"
          :health="health"
          :online-count="onlineCount"
          :node-count="nodes.length"
          :refreshed-at="refreshedAt"
          @open-nodes="tab = 'nodes'"
        />
      </template>

      <template #tab-overview>
        <div class="dashboard-tab">
          <div class="dashboard-overview">
            <DashboardResourceCards v-if="primary?.snapshot" :snapshot="primary.snapshot" />
            <UiCard v-else-if="nodes.length" :bordered="false">
              <EmptyState
                title="等待主机指标"
                reason="节点已连接，但首份快照尚未到达。"
                next="快照通常在一个上报周期内到达；也可以先查看节点与接入。"
              />
            </UiCard>

            <AssetOverview :refresh-key="dataRefresh" />

            <div class="dashboard-split" :class="{ 'is-single': !primary }">
              <DashboardApps :is-admin="isAdmin" :refresh-key="dataRefresh" />
              <DashboardInsight
                v-if="primary"
                :node-id="primary.id"
                :is-admin="isAdmin"
                :refresh-key="dataRefresh"
                :snapshot="primary.snapshot"
              />
            </div>
          </div>
        </div>
      </template>

      <template #tab-nodes>
        <div class="dashboard-tab">
          <DashboardNodes
            :nodes="nodes"
            :loading="loading || refreshing"
            :selected-id="nodeState.nodeId"
            @select="selectNode"
          />
        </div>
      </template>
    </UiPageTabs>
  </PageShell>
</template>

<style scoped>
/* The tabs own the stretch; this page owns only the scroll surface and the
   rhythm between the cards it puts in a tab. */
.dashboard-tab {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
}

.dashboard-overview {
  display: flex;
  width: 100%;
  min-width: 0;
  min-height: 0;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--page-gap);
}

.dashboard-split {
  display: grid;
  min-width: 0;
  min-height: var(--size-320);
  flex: 1 1 auto;
  grid-template-columns: minmax(0, 1fr);
  align-items: stretch;
  gap: var(--page-gap);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (min-width: 1200px) {
  .dashboard-split {
    grid-template-columns: minmax(300px, 0.92fr) minmax(0, 1.35fr);
  }

  /* Without a connected node there is no insight card; the installed-app card
     must take the row instead of leaving half the screen empty. */
  .dashboard-split.is-single {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 1500px) {
  .dashboard-split {
    min-height: 0;
    flex: 0 0 auto;
  }
}

@media (max-width: 720px) {
  .dashboard-overview,
  .dashboard-split {
    gap: var(--sp-12);
  }

  .dashboard-overview {
    flex: 0 0 auto;
  }

  .dashboard-split {
    min-height: 0;
    flex: 0 0 auto;
  }
}
</style>
