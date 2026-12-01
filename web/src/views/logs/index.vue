<script setup lang="ts">
// 日志: sources, live tail, bounded queries, rotation policy and the audit
// trail. Tabs are URL-backed so a refresh keeps the operator in the same
// context; a non-administrator sees one explanation and makes no request.
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { listLogSources, type LogSource } from '../../api/logs'
import {
  EmptyState,
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiPageTabs,
  UiSkeleton,
} from '../../components/ui'
import { session } from '../../state'
import type { TailState } from './useLogTail'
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
const filter = ref('')
const loading = ref(true)
const loaded = ref(false)
const error = ref('')
const tailRef = ref<InstanceType<typeof LogTailPanel> | null>(null)
const tailState = ref<{ state: TailState; follow: boolean; lines: number }>({
  state: 'idle',
  follow: true,
  lines: 0,
})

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
    const next = await listLogSources()
    sources.value = next
    loaded.value = true
    if (!next.some((source) => source.id === selected.value)) {
      selected.value = next[0]?.id ?? ''
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
    if (!sources.value.length) selected.value = ''
  } finally {
    loading.value = false
  }
}

function onTailState(value: { state: TailState; follow: boolean; lines: number }) {
  tailState.value = value
}

function togglePause() {
  if (tailState.value.state === 'paused') tailRef.value?.resume()
  else tailRef.value?.pause()
}

function toggleFollow() {
  tailRef.value?.toggleFollow()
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
      description="查看实时尾部与查询结果、管理切割归档，并检查哈希链审计。全部仅管理员可用。"
      compact
      description-collapsible
    />

    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
      日志可能包含请求路径与客户端地址，只对管理员开放；当前账号不会发起任何日志请求。
    </UiAlert>

    <template v-else>
      <UiPageTabs v-model:active-key="activeTab" :items="TABS" aria-label="日志分类">
        <template #tab-view>
          <UiAlert v-if="error && sources.length" type="error" title="日志源读取失败">
            {{ error }}
            <template #action>
              <UiButton size="small" @click="loadSources">重试</UiButton>
            </template>
          </UiAlert>
          <UiSkeleton v-if="loading && !loaded && !sources.length" :animation="true" />
          <EmptyState
            v-else-if="!sources.length"
            :kind="error ? 'error' : 'empty'"
            :title="error ? '日志源不可用' : '还没有日志源'"
            :reason="error || '站点尚未产生访问或错误日志。'"
            :next="error ? '检查日志模块状态后重试。' : '站点产生日志后，它会自动出现在顶部选择器中。'"
            cta="刷新日志源"
            :busy="loading"
            @action="loadSources"
          />
          <template v-else>
            <LogSourceBar v-model="selected"
              :sources="sources"
              :loading="loading"
              :filter="filter"
              :tail-state="tailState.state"
              :following="tailState.follow"
              @update:filter="filter = $event"
              @refresh="loadSources"
              @toggle-pause="togglePause"
              @toggle-follow="toggleFollow"
              @reconnect="tailRef?.reconnect()"
            />

            <div class="log-workspace">
              <LogTailPanel :key="`tail-${selected}`"
                ref="tailRef"
                :source="current"
                :filter="filter"
                @state="onTailState"
              />
              <div class="log-side">
                <LogSummaryPanel v-if="isAccess" :source="current" />
                <UiAlert v-else-if="current" type="info">
                  只有站点访问日志提供摘要；当前源仍可查看实时尾部和查询结果。
                </UiAlert>
                <LogQueryPanel :key="`query-${selected}`" :source="current" />
              </div>
            </div>
          </template>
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

<style scoped>
.log-workspace {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-items: start;
  gap: var(--sp-16);
  min-width: 0;
}

.log-side {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-16);
}

@media (min-width: 1440px) {
  .log-workspace {
    grid-template-columns: minmax(0, 1.4fr) minmax(360px, 1fr);
  }
}
</style>
