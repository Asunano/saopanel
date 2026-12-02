<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { PageHeader, PageShell, UiAlert, UiButton, UiPageTabs } from '../../components/ui'
import { session } from '../../state'
import MonitorAlertsTab from './components/MonitorAlertsTab.vue'
import MonitorHistoryTab from './components/MonitorHistoryTab.vue'
import MonitorOverviewTab from './components/MonitorOverviewTab.vue'

const route = useRoute()
const router = useRouter()
const isAdmin = computed(() => session.user?.role === 'admin')
const refreshKey = ref(0)
const tabs = computed(() => [
  { key: 'overview', title: '概览', disabled: !isAdmin.value },
  { key: 'history', title: '历史', disabled: !isAdmin.value },
  { key: 'alerts', title: '告警', disabled: !isAdmin.value },
])
const valid = new Set(['overview', 'history', 'alerts'])

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    if (!isAdmin.value || !valid.has(key)) return 'overview'
    return key
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'overview') delete query.tab
    else query.tab = key
    void router.replace({ query })
  },
})

watch(tab, () => {
  void nextTick(() => document.getElementById('main-content')?.scrollTo({ top: 0 }))
})
</script>

<template>
  <PageShell class="monitor-page" fill>
    <PageHeader
      title="监控"
      description="查看节点快照、资源趋势与阈值告警；历史图表共用一套节点和时间范围。"
      compact
      description-collapsible
    >
      <template #extra>
        <UiButton v-if="tab !== 'history'" :disabled="!isAdmin" @click="refreshKey += 1">刷新</UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可查看监控">
      历史指标、告警规则和通知渠道只对管理员开放；当前账号不会发起监控请求。
    </UiAlert>

    <UiPageTabs v-else v-model:active-key="tab" :items="tabs" aria-label="监控分类">
      <template #tab-overview>
        <MonitorOverviewTab :refresh-key="refreshKey" />
      </template>
      <template #tab-history>
        <MonitorHistoryTab :refresh-key="refreshKey" />
      </template>
      <template #tab-alerts>
        <MonitorAlertsTab :refresh-key="refreshKey" />
      </template>
    </UiPageTabs>
  </PageShell>
</template>

<style scoped>
.monitor-page :deep(.ui-page-tabs) {
  flex: 1 1 auto;
  min-height: 0;
}

.monitor-page :deep(.ui-page-tabs-panel) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
}

.monitor-page :deep(.ui-tab-panel) {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
}

@media (max-width: 720px) {
  .monitor-page :deep(.ui-tab-panel) {
    overflow-y: visible;
  }
}
</style>
