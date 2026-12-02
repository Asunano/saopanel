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
  StatusTag,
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

watch(
  isAdmin,
  (admin) => {
    if (admin && !loaded.value) void loadSources()
  },
  { immediate: true },
)
</script>

<template>
  <PageShell class="logs-page" :fill="isAdmin">
    <PageHeader
      title="日志"
      description="查看实时日志、查询与错误聚合，管理切割归档和审计记录。仅管理员可用。"
      compact
      description-collapsible
    />

    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
      日志可能包含请求路径与客户端地址，只对管理员开放；当前账号不会发起任何日志请求。
    </UiAlert>

    <template v-else>
      <UiPageTabs v-model:active-key="activeTab" :items="TABS" fill aria-label="日志分类">
        <template #tab-view>
          <div class="logs-tab">
            <div class="log-view">
              <UiAlert v-if="error && sources.length" type="error" title="日志源读取失败">
                {{ error }}
                <template #action>
                  <UiButton size="small" @click="loadSources">重试</UiButton>
                </template>
              </UiAlert>
              <UiSkeleton v-if="loading && !loaded && !sources.length" :animation="true" />
              <EmptyState
                v-else-if="!sources.length"
                class="logs-empty"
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
                  @update:filter="filter = $event"
                  @refresh="loadSources"
                  @toggle-pause="togglePause"
                  @reconnect="tailRef?.reconnect()"
                />

                <div class="log-workspace">
                  <LogTailPanel :key="`tail-${selected}`"
                    ref="tailRef"
                    :source="current"
                    :filter="filter"
                    @state="onTailState"
                  />
                  <div class="log-side" :class="{ 'is-query-only': !isAccess }">
                    <LogSummaryPanel v-if="isAccess" :source="current" />
                    <div v-else-if="current" class="log-note">
                      <StatusTag tone="neutral" text="查询模式" />
                      <span class="hint">当前源没有访问摘要，右侧显示查询与错误聚合。</span>
                    </div>
                    <LogQueryPanel :key="`query-${selected}`" :source="current" />
                  </div>
                </div>
              </template>
            </div>
          </div>
        </template>

        <template #tab-archive>
          <div class="logs-tab">
            <LifecyclePanel />
          </div>
        </template>

        <template #tab-audit>
          <div class="logs-tab">
            <AuditPanel />
          </div>
        </template>
      </UiPageTabs>
    </template>
  </PageShell>
</template>

<style scoped>
/* The tab body scrolls inside the page-level strip; the panel keeps its own
   internal scroll, so only the archive/audit lists move here. */
.logs-tab {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
}

.log-view {
  display: flex;
  height: 100%;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-16);
  overflow: hidden;
}

.logs-empty {
  flex: 1 1 auto;
  min-height: 0;
}

.log-workspace {
  display: grid;
  flex: 1 1 auto;
  grid-template-columns: minmax(0, 1.45fr) minmax(360px, 1fr);
  align-items: stretch;
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
}

.log-side {
  display: flex;
  min-height: 0;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-16);
}

.log-side > :not(.log-note) {
  flex: 1 1 0;
  min-height: 0;
}

.log-note {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-8);
  padding: 0 var(--sp-4);
}

@media (max-width: 1100px) {
  .log-view {
    height: auto;
    min-height: 100%;
    overflow-y: auto;
  }

  .log-workspace {
    flex: 0 0 auto;
    grid-template-columns: minmax(0, 1fr);
  }

  .log-workspace > * {
    height: var(--size-420);
    min-height: var(--size-420);
  }

  .log-side {
    height: 520px;
    min-height: 520px;
  }
}
</style>
