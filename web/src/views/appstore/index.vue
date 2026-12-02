<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  EmptyState,
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiSkeleton,
  toast,
} from '../../components/ui'
import {
  act,
  AppError,
  getIndex,
  listApps,
  refreshIndex,
  upgradeApp,
  type AppIndexStatus,
  type AppView,
} from '../../api/appstore'
import { session } from '../../state'
import AppActionModal from './components/AppActionModal.vue'
import AppStoreFilters from './components/AppStoreFilters.vue'
import AppDetailModal from './components/AppDetailModal.vue'
import AppStoreCard from './components/AppStoreCard.vue'
import IndexStatusBar from './components/IndexStatusBar.vue'

type CatalogFilter = 'all' | 'installed' | 'update'
type ActionMode = 'install' | 'upgrade' | 'uninstall'

const apps = ref<AppView[]>([])
const index = ref<AppIndexStatus | null>(null)
const error = ref('')
const indexError = ref('')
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
  error: string
}>({ open: false, mode: 'install', app: null, error: '' })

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

function describe(e: unknown): string {
  return e instanceof AppError ? `${e.code}: ${e.message}` : String(e)
}

async function loadApps() {
  if (!loadedOnce.value) loading.value = true
  try {
    apps.value = await listApps()
    error.value = ''
  } catch (e) {
    error.value = describe(e)
  } finally {
    loading.value = false
    loadedOnce.value = true
  }
}

async function loadIndex() {
  if (!isAdmin.value) return
  indexLoading.value = true
  try {
    index.value = await getIndex()
    indexError.value = ''
  } catch (e) {
    indexError.value = describe(e)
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
    indexError.value = describe(e)
    toast.error('索引刷新失败，继续使用上一份可用缓存')
  } finally {
    refreshing.value = false
  }
}

function ask(mode: ActionMode, app: AppView) {
  action.value = { open: true, mode, app, error: '' }
}

function openDetails(app: AppView) {
  detailApp.value = app
  detailOpen.value = true
}

async function confirmAction() {
  const target = action.value.app
  if (!target) return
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
    action.value.error = describe(e)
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
  } catch (e) {
    error.value = describe(e)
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
    <PageHeader
      class="store-header"
      compact
      title="应用商店"
      description="安装、升级和运行面板托管的应用；升级失败会保留旧版本，操作可审计。"
    >
      <template #extra>
        <UiButton :loading="loading" @click="loadApps">刷新应用</UiButton>
        <UiButton
          v-if="isAdmin"
          type="primary"
          :loading="refreshing"
          :disabled="!index?.configured"
          @click="refreshSignedIndex"
        >
          刷新索引
        </UiButton>
      </template>
    </PageHeader>
    <UiSkeleton v-if="indexLoading && !index" class="store-fixed" :animation="true" />
    <IndexStatusBar v-else-if="index" :status="index" />

    <UiAlert v-if="indexError" class="store-alert" type="error" title="索引状态读取失败">
      {{ indexError }}
      <template #action>
        <UiButton size="small" :loading="indexLoading" @click="loadIndex">重试</UiButton>
      </template>
    </UiAlert>

    <UiAlert
      v-else-if="error && apps.length"
      class="store-alert"
      type="error"
      title="应用操作失败"
    >
      {{ error }}
      <template #action>
        <UiButton size="small" @click="loadApps">重新读取</UiButton>
      </template>
    </UiAlert>

    <UiAlert v-else-if="!isAdmin" class="store-alert" type="info" title="索引状态仅管理员可见">
      当前账号可以查看和操作本地应用清单；签名索引配置与刷新不向非管理员开放。
    </UiAlert>

    <UiAlert
      v-else-if="index && !index.configured"
      class="store-alert"
      type="warning"
      title="签名索引尚未配置"
    >
      <p>
        当前使用本地清单。要启用热更新，请在面板环境设置
        <code>SAOPANEL_APPSTORE_INDEX_URL</code> 与
        <code>SAOPANEL_APPSTORE_INDEX_PUBKEY</code>，然后重启面板。
      </p>
      <p class="hint">
        生产环境只接受 HTTPS；索引和每个 manifest 都会校验大小、签名与 sha256。
      </p>
    </UiAlert>
    <div class="store-body">
      <AppStoreFilters
        class="store-filters"
        v-model:filter="filter"
        v-model:search="search"
        :counts="counts"
        :shown="filteredApps.length"
        :disabled="apps.length === 0"
      />

      <div
        class="store-content"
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
            :busy="busy === app.id"
            @install="ask('install', $event)"
            @upgrade="ask('upgrade', $event)"
            @uninstall="ask('uninstall', $event)"
            @start="run('start', $event)"
            @stop="run('stop', $event)"
            @cancel="run('cancel', $event)"
            @details="openDetails"
          />
        </div>
      </div>
    </div>

    <AppActionModal
      v-model:visible="action.open"
      :app="action.app"
      :mode="action.mode"
      :busy="!!busy"
      :error="action.error"
      @confirm="confirmAction"
    />

    <AppDetailModal v-model:visible="detailOpen" :app="detailApp" />
  </PageShell>
</template>

<style scoped>
.store-body {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--page-gap);
  min-height: 0;
}

.store-header,
.store-alert,
.store-fixed,
.store-filters {
  flex: 0 0 auto;
}

.store-content {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
  overflow: auto;
}

.store-content.is-empty {
  display: grid;
  align-items: center;
  justify-items: center;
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
  align-content: start;
  width: 100%;
}

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 480px) {
  .app-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
