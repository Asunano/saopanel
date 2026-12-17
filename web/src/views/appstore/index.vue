<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  EmptyState,
  PageShell,
  UiButton,
  UiSkeleton,
  toast,
} from '../../components/ui'
import {
  act,
  appConflict,
  getIndex,
  listApps,
  refreshIndex,
  upgradeApp,
  type AppConflict,
  type AppIndexStatus,
  type AppView,
} from '../../api/appstore'
import { session } from '../../state'
import { describeApiError } from '../../errors'
import AppActionModal from './components/AppActionModal.vue'
import AppStoreFilters from './components/AppStoreFilters.vue'
import AppDetailModal from './components/AppDetailModal.vue'
import AppStoreCard from './components/AppStoreCard.vue'
import IndexStatusBar from './components/IndexStatusBar.vue'
import StoreNotices from './components/StoreNotices.vue'

type CatalogFilter = 'all' | 'installed' | 'update'
type ActionMode = 'install' | 'upgrade' | 'uninstall'

const apps = ref<AppView[]>([])
const index = ref<AppIndexStatus | null>(null)
const error = ref('')
const indexError = ref('')
const indexErrorFromRefresh = ref(false)
const loading = ref(true)
const loadedOnce = ref(false)
const indexLoading = ref(false)
const refreshing = ref(false)
const busy = ref('')
const search = ref('')
const filter = ref<CatalogFilter>('all')
const detailApp = ref<AppView | null>(null)
const detailOpen = ref(false)
let timer: number | undefined

const isAdmin = computed(() => session.user?.role === 'admin')
const anyBusy = computed(() =>
  apps.value.some((app) => app.state === 'installing' || app.state === 'removing'),
)

const action = ref<{
  open: boolean
  mode: ActionMode
  app: AppView | null
  conflict: AppConflict | null
  error: string
}>({ open: false, mode: 'install', app: null, conflict: null, error: '' })

const counts = computed(() => ({
  all: apps.value.length,
  installed: apps.value.filter((app) => app.state !== 'not_installed').length,
  update: apps.value.filter((app) => !!app.update_available).length,
}))

const filteredApps = computed(() => {
  const query = search.value.trim().toLowerCase()
  return apps.value.filter((app) => {
    if (filter.value === 'installed' && app.state === 'not_installed') return false
    if (filter.value === 'update' && !app.update_available) return false
    if (!query) return true
    const haystack = [app.name, app.id, app.summary, ...app.capabilities].join(' ').toLowerCase()
    return haystack.includes(query)
  })
})

const hasFilter = computed(() => filter.value !== 'all' || search.value.trim() !== '')

async function loadApps() {
  if (!loadedOnce.value) loading.value = true
  try {
    apps.value = await listApps()
    error.value = ''
  } catch (e) {
    error.value = describeApiError(e)
  } finally {
    loading.value = false
    loadedOnce.value = true
  }
}

async function loadIndex() {
  if (!isAdmin.value) return
  indexErrorFromRefresh.value = false
  indexLoading.value = true
  try {
    index.value = await getIndex()
    indexError.value = ''
  } catch (e) {
    indexError.value = describeApiError(e)
  } finally {
    indexLoading.value = false
  }
}
async function refreshSignedIndex() {
  if (!isAdmin.value || refreshing.value) return
  refreshing.value = true
  try {
    const result = await refreshIndex()
    index.value = result
    apps.value = result.apps ?? []
    indexError.value = ''
    error.value = ''
    toast.success(`索引已刷新，共 ${result.manifest_count} 个应用`)
  } catch (e) {
    // The notice strip owns this failure inline (with a retry), never a toast.
    indexErrorFromRefresh.value = true
    indexError.value = `索引刷新失败，继续使用上一份可用缓存：${describeApiError(e)}`
  } finally {
    refreshing.value = false
  }
}
function ask(mode: ActionMode, app: AppView) {
  const conflict = mode === 'install' ? appConflict(app, apps.value) : null
  action.value = { open: true, mode, app, conflict, error: '' }
}
function openDetails(app: AppView) {
  detailApp.value = app
  detailOpen.value = true
}

async function confirmAction() {
  const target = action.value.app
  if (!target || (action.value.mode === 'install' && action.value.conflict)) return
  busy.value = target.id
  action.value.error = ''
  try {
    if (action.value.mode === 'upgrade') {
      const result = await upgradeApp(target.id)
      apps.value = result.apps ?? []
    } else {
      apps.value = await act(action.value.mode, target.id)
    }
    const label =
      action.value.mode === 'upgrade'
        ? `已提交 ${target.name} 升级`
        : action.value.mode === 'uninstall'
          ? `已提交 ${target.name} 卸载`
          : `已提交 ${target.name} 安装`
    action.value.open = false
    action.value.app = null
    error.value = ''
    toast.success(label)
  } catch (e) {
    action.value.error = describeApiError(e)
  } finally {
    busy.value = ''
  }
}

async function run(op: string, app: AppView) {
  busy.value = app.id
  try {
    apps.value = await act(op, app.id)
    error.value = ''
    toast.success(`${app.name}：操作已提交`)
    // start/stop/reload keep the row's current state until the job settles, so
    // refresh once after the queue action to pick up the new running/stopped state.
    window.setTimeout(() => void loadApps(), 1500)
  } catch (e) {
    error.value = describeApiError(e)
  } finally {
    busy.value = ''
  }
}

function clearFilters() {
  search.value = ''
  filter.value = 'all'
}

onMounted(() => {
  void loadApps()
  void loadIndex()
  timer = window.setInterval(() => {
    if (anyBusy.value || apps.value.length === 0) void loadApps()
  }, 1500)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})
</script>

<template>
  <PageShell fill>
    <section class="store-workbench">
      <UiSkeleton
        v-if="indexLoading && !index"
        class="store-status-skeleton"
        :animation="true"
      />
      <IndexStatusBar
        v-else-if="index"
        class="store-index"
        :status="index"
        :refreshing="refreshing"
        @refresh="refreshSignedIndex"
      />
      <StoreNotices
        :index="index"
        :index-error="apps.length === 0 && error ? '' : indexError"
        :index-error-title="indexErrorFromRefresh ? '索引刷新失败' : '索引状态读取失败'"
        :error="error"
        :has-apps="apps.length > 0"
        :is-admin="isAdmin"
        :index-loading="indexLoading || refreshing"
        @retry-index="indexErrorFromRefresh ? refreshSignedIndex() : loadIndex()"
        @reload-apps="loadApps"
      />
      <div class="store-filter-row">
        <AppStoreFilters
          class="store-filters"
          v-model:filter="filter"
          v-model:search="search"
          :counts="counts"
          :shown="filteredApps.length"
          :disabled="apps.length === 0" panel-id="appstore-results"
        />
      </div>

      <div
        id="appstore-results" class="store-content" role="tabpanel" aria-label="应用列表"
        :class="{ 'is-empty': !loading && (apps.length === 0 || filteredApps.length === 0) }"
      >
        <UiSkeleton v-if="loading && apps.length === 0" :animation="true" />

        <EmptyState
          v-else-if="apps.length === 0 && error"
          kind="error"
          title="应用清单读取失败"
          :reason="error"
          next="检查面板与节点状态后重试；已有卡片不会被清空。"
          cta="重新读取"
          :busy="loading"
          @action="loadApps"
        />

        <EmptyState
          v-else-if="apps.length === 0"
          title="当前索引没有可用应用"
          reason="本地清单为空，或签名索引还没有生成可用的应用记录。"
          next="管理员可以刷新签名索引，或检查面板内置清单。"
        >
          <template #actions>
            <UiButton
              v-if="isAdmin && index?.configured"
              type="primary"
              :loading="refreshing"
              @click="refreshSignedIndex"
            >
              刷新签名索引
            </UiButton>
            <UiButton v-else :loading="loading" @click="loadApps">重新读取</UiButton>
          </template>
        </EmptyState>

        <EmptyState
          v-else-if="filteredApps.length === 0"
          kind="filtered"
          title="没有匹配的应用"
          reason="当前搜索词或分类没有匹配记录。"
          next="清除筛选后查看完整应用目录。"
          cta="清除筛选"
          @action="clearFilters"
        />

        <div v-else class="app-grid">
          <AppStoreCard
            v-for="app in filteredApps"
            :key="app.id"
            :app="app"
            :conflict="appConflict(app, apps)"
            :busy="busy === app.id"
            @install="ask('install', $event)"
            @upgrade="ask('upgrade', $event)"
            @uninstall="ask('uninstall', $event)"
            @start="run('start', $event)"
            @stop="run('stop', $event)"
            @details="openDetails"
          />
        </div>
      </div>
    </section>
    <AppActionModal
      v-model:visible="action.open"
      :app="action.app"
      :mode="action.mode"
      :conflict="action.conflict"
      :busy="!!busy"
      :error="action.error"
      @confirm="confirmAction"
    />

    <AppDetailModal v-model:visible="detailOpen" :app="detailApp" />
  </PageShell>
</template>

<style scoped>
.store-workbench {
  --store-gutter: var(--sp-16);

  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  width: 100%;
  min-width: 0;
  max-width: none;
  min-height: 0;
  overflow: hidden;
}

.store-status-skeleton,
.store-filters {
  flex: 0 0 auto;
}

.store-status-skeleton {
  margin: var(--sp-12) var(--store-gutter);
}

.store-filter-row {
  flex: 0 0 auto;
  width: 100%;
  min-width: 0;
  max-width: none;
  padding: var(--sp-8) var(--store-gutter);
  border-bottom: 1px solid var(--color-border-2);
  /*
   * The grid below scrolls, so a classic scrollbar would end 8px left of this
   * row. Reserve the same gutter on the non-scrolling row (overflow: hidden is
   * required for scrollbar-gutter to apply) and both share one right edge. On
   * overlay-scrollbar platforms both gutters are zero, so they still line up.
   */
  overflow: hidden;
  scrollbar-gutter: stable;
}

.store-content {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  width: 100%;
  min-width: 0;
  max-width: none;
  min-height: 0;
  padding: var(--store-gutter);
  overflow: auto;
  scrollbar-gutter: stable;
}

.store-content.is-empty {
  display: grid;
  align-items: center;
  justify-items: center;
  /* Centre the empty state in the full width, not in the width left over from
     the scrollbar gutter. */
  scrollbar-gutter: stable both-edges;
}

.store-content.is-empty > * {
  width: 100%;
  max-width: 640px;
}

.app-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
  gap: var(--sp-16);
  align-items: stretch;
  justify-items: stretch;
  align-content: start;
  width: 100%;
  min-width: 0;
  max-width: none;
}

@media (max-width: 480px) {
  .store-workbench {
    --store-gutter: var(--sp-12);
  }

  .app-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
