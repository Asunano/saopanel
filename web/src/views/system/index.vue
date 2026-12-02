<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { PageHeader, PageShell, UiAlert, UiButton, UiPageTabs } from '../../components/ui'
import { session } from '../../state'
import SystemOverviewTab from './components/SystemOverviewTab.vue'
import SystemProcessesTab from './components/SystemProcessesTab.vue'
import SystemServicesTab from './components/SystemServicesTab.vue'

const route = useRoute()
const router = useRouter()
const isAdmin = computed(() => session.user?.role === 'admin')
const refreshKey = ref(0)

const tabs = computed(() => [
  { key: 'overview', title: '概览' },
  { key: 'services', title: '服务', disabled: !isAdmin.value },
  { key: 'processes', title: '进程', disabled: !isAdmin.value },
])
const valid = new Set(['overview', 'services', 'processes'])

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    if (!valid.has(key) || (!isAdmin.value && key !== 'overview')) return 'overview'
    return key
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'overview') delete query.tab
    else query.tab = key
    void router.replace({ query })
  },
})

function refresh() {
  refreshKey.value += 1
}

watch(tab, () => {
  void nextTick(() => {
    document.getElementById('main-content')?.scrollTo({ top: 0 })
    const pane = Array.from(
      document.querySelectorAll<HTMLElement>('.system-page .system-tab'),
    ).find((section) => !section.closest('[hidden]'))
    pane?.scrollTo({ top: 0 })
  })
})
</script>

<template>
  <PageShell fill class="system-page">
    <PageHeader
      title="系统"
      description="面板健康、节点指标、systemd 服务与宿主机进程。"
      compact
    >
      <template #extra>
        <UiButton :disabled="!isAdmin && tab !== 'overview'" @click="refresh">刷新</UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="!isAdmin" type="info" title="管理能力仅开放给管理员">
      当前账号可以查看面板健康与节点快照；服务启停和进程结束不会发起请求。
    </UiAlert>

    <UiPageTabs v-model:active-key="tab" :items="tabs" class="system-tabs" fill aria-label="系统分类">
      <template #tab-overview>
        <div class="system-tab">
          <SystemOverviewTab :refresh-key="refreshKey" :admin="isAdmin" />
        </div>
      </template>
      <template #tab-services>
        <div class="system-tab">
          <SystemServicesTab v-if="isAdmin" :refresh-key="refreshKey" />
        </div>
      </template>
      <template #tab-processes>
        <div class="system-tab">
          <SystemProcessesTab v-if="isAdmin" :refresh-key="refreshKey" />
        </div>
      </template>
    </UiPageTabs>
  </PageShell>
</template>

<style scoped>
.system-page {
  height: 100%;
  min-height: 0;
  gap: var(--sp-12);
  overflow: hidden;
}

/* The categories sit one step tighter than the shared rhythm; the page owns the
   scroll surface so a tab body can be taller than the viewport. */
.system-page .system-tabs {
  gap: var(--sp-12);
}

.system-tab {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
  overscroll-behavior: contain;
}

@media (max-width: 720px) {
  .system-tab {
    padding-bottom: var(--sp-16);
  }
}
</style>
