<script setup lang="ts">
// 日志: sources, live tail, bounded queries, rotation policy and the audit
// trail. Tabs are URL-backed so a refresh keeps the operator in the same
// context; a non-administrator sees one explanation and the page makes no
// request (the module handlers repeat the role check server-side).
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { listLogSources, type LogSource } from '../../api/logs'
import { PageHeader, PageShell, UiAlert, UiButton, UiPageTabs } from '../../components/ui'
import { session } from '../../state'
import AuditPanel from './components/AuditPanel.vue'
import LifecyclePanel from './components/LifecyclePanel.vue'
import LogQueryPanel from './components/LogQueryPanel.vue'
import LogSourceBar from './components/LogSourceBar.vue'
import LogSummaryPanel from './components/LogSummaryPanel.vue'
import LogTailPanel from './components/LogTailPanel.vue'

const TABS = [
  { key: 'view', title: '实时与查询' },
  { key: 'archive', title: '归档与切割' },
  { key: 'audit', title: '审计日志' },
]

const route = useRoute()
const router = useRouter()
const activeTab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return TABS.some((tab) => tab.key === key) ? key : 'view'
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'view') delete query.tab
    else query.tab = key
    void router.replace({ query })
  },
})

const isAdmin = computed(() => session.user?.role === 'admin')
const sources = ref<LogSource[]>([])
const selected = ref('')
const loading = ref(true)
const loaded = ref(false)
const error = ref('')

const current = computed(
  () => sources.value.find((source) => source.id === selected.value) ?? null,
)
const isAccess = computed(
  () => current.value?.kind === 'file' && current.value.stream === 'access',
)

async function loadSources() {
  loading.value = true
  error.value = ''
  try {
    sources.value = await listLogSources()
    loaded.value = true
    if (!sources.value.some((source) => source.id === selected.value)) {
      selected.value = sources.value[0]?.id ?? ''
    }
  } catch (e) {
    sources.value = []
    selected.value = ''
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

watch(
  isAdmin,
  (admin) => {
    if (admin && !loaded.value) void loadSources()
  },
  { immediate: true },
)
</script>

<template>
  <PageShell>
    <PageHeader
      title="日志"
      description="查看面板、节点与站点日志；管理切割归档；审计操作记录。全部仅管理员可用。"
    >
      <template #extra>
        <UiButton v-if="isAdmin && activeTab === 'view'" :loading="loading" @click="loadSources">
          刷新日志源
        </UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
      日志可能包含请求路径与客户端地址，只对管理员开放；当前账号不会发起任何日志请求。
    </UiAlert>

    <template v-else>
      <UiPageTabs v-model:active-key="activeTab" :items="TABS" aria-label="日志分类">
        <template #tab-view>
          <UiAlert v-if="error" type="error" title="日志源读取失败">{{ error }}</UiAlert>
          <LogSourceBar v-model="selected" :sources="sources" :loading="loading" @refresh="loadSources" />
          <UiAlert v-if="loaded && !sources.length && !error" type="info">
            还没有日志源。站点产生访问/错误日志后会自动出现在这里。
          </UiAlert>
          <LogSummaryPanel v-if="isAccess" :source="current" />
          <UiAlert v-else-if="current" type="info">
            只有站点访问日志提供摘要；当前源仍可查看实时尾部和查询结果。
          </UiAlert>
          <LogTailPanel :key="`tail-${selected}`" :source="current" />
          <LogQueryPanel :key="`query-${selected}`" :source="current" />
        </template>

        <template #tab-archive>
          <LifecyclePanel />
        </template>

        <template #tab-audit>
          <AuditPanel />
        </template>
      </UiPageTabs>
    </template>
  </PageShell>
</template>
