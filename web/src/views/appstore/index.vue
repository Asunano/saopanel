<script setup lang="ts">
// Card grid, not a wide table: an app has a version pair, state, requirements
// and a primary action, and those do not fit into five narrow columns on the
// same 1600px workspace. Index state sits above the grid so a signature or
// download failure is never hidden behind a generic list error.

import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiEmpty,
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
import AppStoreCard from './components/AppStoreCard.vue'
import IndexStatusBar from './components/IndexStatusBar.vue'

const apps = ref<AppView[]>([])
const index = ref<AppIndexStatus | null>(null)
const error = ref('')
const indexError = ref('')
const loading = ref(true)
const indexLoading = ref(false)
const refreshing = ref(false)
const busy = ref('')
let timer: number | undefined

const isAdmin = computed(() => session.user?.role === 'admin')
const anyBusy = computed(() =>
  apps.value.some((app) => app.state === 'installing' || app.state === 'removing'),
)

const action = ref<{
  open: boolean
  mode: 'install' | 'upgrade'
  app: AppView | null
  error: string
}>({ open: false, mode: 'install', app: null, error: '' })

function describe(e: unknown): string {
  return e instanceof AppError ? `${e.code}: ${e.message}` : String(e)
}

async function loadApps() {
  try {
    apps.value = await listApps()
    error.value = ''
  } catch (e) {
    error.value = describe(e)
  } finally {
    loading.value = false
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

function ask(mode: 'install' | 'upgrade', app: AppView) {
  action.value = { open: true, mode, app, error: '' }
}

async function confirmAction() {
  const target = action.value.app
  if (!target) return
  busy.value = target.id
  action.value.error = ''
  try {
    const result =
      action.value.mode === 'upgrade'
        ? await upgradeApp(target.id)
        : { apps: await act('install', target.id), job: undefined }
    apps.value = result.apps ?? []
    action.value.open = false
    action.value.app = null
    error.value = ''
    toast.success(action.value.mode === 'upgrade' ? `已提交 ${target.name} 升级` : `已提交 ${target.name} 安装`)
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
  <PageShell>
    <PageHeader
      title="应用商店"
      description="静态包由面板托管；可选签名索引热更新，升级复用安装 job，失败保留或回滚旧版本。"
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

    <UiAlert v-if="!isAdmin" type="info" title="索引状态仅管理员可见">
      当前账号可以查看和操作本地应用清单；签名索引配置与刷新不向非管理员开放。
    </UiAlert>

    <UiSkeleton v-if="indexLoading && !index" :animation="true" />
    <IndexStatusBar v-else-if="index" :status="index" />

    <UiAlert v-if="indexError" type="error" title="索引状态读取失败">
      {{ indexError }}
      <template #action>
        <UiButton size="small" :loading="indexLoading" @click="loadIndex">重试</UiButton>
      </template>
    </UiAlert>

    <UiAlert v-if="index && !index.configured" type="warning" title="签名索引尚未配置">
      <p>
        当前使用本地清单。要启用热更新，请在面板环境设置
        <code>SAOPANEL_APPSTORE_INDEX_URL</code> 与
        <code>SAOPANEL_APPSTORE_INDEX_PUBKEY</code>，然后重启面板。
      </p>
      <p class="hint">
        生产环境只接受 HTTPS；本地回环地址仅用于测试。索引和每个 manifest 都会校验大小、签名与 sha256。
      </p>
    </UiAlert>

    <UiAlert v-if="error" type="error" title="应用操作失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="loadApps">重新读取</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && apps.length === 0" :animation="true" />
    <UiEmpty v-else-if="apps.length === 0 && !error" description="当前索引没有可用应用">
      <UiButton
        v-if="isAdmin && index?.configured"
        type="primary"
        :loading="refreshing"
        @click="refreshSignedIndex"
      >
        刷新签名索引
      </UiButton>
    </UiEmpty>

    <div v-else class="app-grid">
      <AppStoreCard
        v-for="app in apps"
        :key="app.id"
        :app="app"
        :busy="busy === app.id"
        @install="ask('install', $event)"
        @upgrade="ask('upgrade', $event)"
        @start="run('start', $event)"
        @stop="run('stop', $event)"
        @uninstall="run('uninstall', $event)"
        @cancel="run('cancel', $event)"
      />
    </div>

    <AppActionModal
      v-model:visible="action.open"
      :app="action.app"
      :mode="action.mode"
      :busy="!!busy"
      :error="action.error"
      @confirm="confirmAction"
    />
  </PageShell>
</template>

<style scoped>
.app-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
  gap: var(--sp-16);
  align-items: stretch;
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
