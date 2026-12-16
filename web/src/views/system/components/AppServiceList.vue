<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiProgress,
  UiSpin,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import { act, listApps, type AppView } from '../../../api/appstore'
import { describeApiError } from '../../../errors'

type Action = 'start' | 'stop' | 'reload'

const apps = ref<AppView[]>([])
const loading = ref(true)
const refreshing = ref(false)
const actionError = ref('')
const busy = ref('')
let refreshTimer: number | undefined

const installed = computed(() => apps.value.filter((app) => app.state !== 'not_installed'))

const stateText: Record<string, string> = {
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}

const actionText: Record<Action, string> = {
  start: '启动',
  stop: '停止',
  reload: '重载配置',
}

function stateColour(state: string): string {
  if (state === 'running') return 'green'
  if (state === 'installing' || state === 'removing') return 'orange'
  return 'gray'
}

function isFiles(app: AppView): boolean {
  return app.kind === 'files'
}

function version(app: AppView): string {
  if (app.installed_version) return app.installed_version
  return app.version ? `${app.version}-${app.build}` : '—'
}

function canStart(app: AppView): boolean {
  return !isFiles(app) && app.state === 'stopped'
}

function canStop(app: AppView): boolean {
  return !isFiles(app) && app.state === 'running'
}

function canReload(app: AppView): boolean {
  return !isFiles(app) && app.state === 'running'
}

async function load() {
  refreshing.value = true
  try {
    apps.value = await listApps()
    actionError.value = ''
  } catch (e) {
    actionError.value = describeApiError(e, '读取已安装应用失败')
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function scheduleRefresh() {
  if (refreshTimer) window.clearTimeout(refreshTimer)
  refreshTimer = window.setTimeout(() => {
    void load()
  }, 2_000)
}

async function run(action: Action, app: AppView) {
  if (busy.value) return
  busy.value = `${action}:${app.id}`
  actionError.value = ''
  try {
    apps.value = await act(action, app.id)
    toast.success(`${app.name}：${actionText[action]}已提交`)
    await load()
    scheduleRefresh()
  } catch (e) {
    // The action result is a toast; the inline alert above is the list's own
    // read state and must not repeat the same sentence.
    reportError(e, `${app.name} ${actionText[action]}失败`)
  } finally {
    busy.value = ''
  }
}

function openPHPMyAdmin() {
  window.open('/phpmyadmin/', '_blank', 'noopener,noreferrer')
}

onMounted(() => {
  void load()
})

onUnmounted(() => {
  if (refreshTimer) window.clearTimeout(refreshTimer)
})
</script>

<template>
  <UiCard title="已安装应用">
    <Toolbar class="app-toolbar" aria-label="已安装应用工具栏">
      <template #start>
        <span class="hint">
          这里只做启动、停止和重载配置；安装、卸载入口在应用商店，不在这里提供删除操作。
          启动、停止和重载都是后台任务，状态可能延迟更新。
        </span>
      </template>
      <template #end>
        <UiButton size="small" :loading="refreshing" @click="load()">刷新应用</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="actionError" type="error" title="应用操作或读取失败">
      {{ actionError }}
      <template #action>
        <UiButton size="small" @click="actionError = ''">关闭</UiButton>
      </template>
    </UiAlert>
    <!-- The sentence names what is being read, so it stays as the tip of Arco's spin. -->
    <UiSpin v-if="loading" tip="正在读取应用状态…" />
    <UiEmpty
      v-else-if="installed.length === 0"
      description="还没有已安装的应用"
    >
      去应用商店安装 Nginx、PHP-FPM、MariaDB 或 PostgreSQL 后，这里会显示服务状态。
    </UiEmpty>

    <div v-else class="app-list">
      <article v-for="app in installed" :key="app.id" class="app-row">
        <div class="app-main">
          <div class="app-head">
            <strong>{{ app.name }}</strong>
            <UiTag :color="stateColour(app.state)" size="small">
              {{ stateText[app.state] ?? app.state }}
            </UiTag>
            <span class="hint mono">{{ app.id }}</span>
          </div>
          <div class="hint">
            版本 {{ version(app) }}
            <span v-if="app.ports.length"> · 端口 {{ app.ports.join(' / ') }}</span>
          </div>
          <p v-if="isFiles(app)" class="hint">
            文件型应用：由 Nginx 和 PHP-FPM 提供页面，没有独立进程可以启动或停止。
          </p>
          <p v-if="app.message" class="app-message">{{ app.message }}</p>
          <UiProgress
            v-if="app.progress"
            :percent="app.progress.percent / 100"
            :show-text="false"
            size="small"
          />
        </div>

        <div class="app-actions">
          <template v-if="isFiles(app)">
            <span class="hint">由 Web 服务托管</span>
            <UiButton
              v-if="app.id === 'phpmyadmin' && app.state === 'running'"
              size="small"
              @click="openPHPMyAdmin"
            >
              打开 phpMyAdmin
            </UiButton>
          </template>
          <template v-else-if="app.state === 'installing' || app.state === 'removing'">
            <span class="hint">后台任务处理中，完成后可操作</span>
          </template>
          <template v-else>
            <UiButton
              v-if="canReload(app)"
              size="small"
              :loading="busy === `reload:${app.id}`"
              :disabled="busy !== ''"
              @click="run('reload', app)"
            >
              重载配置
            </UiButton>
            <UiButton
              v-if="canStart(app)"
              type="primary"
              size="small"
              :loading="busy === `start:${app.id}`"
              :disabled="busy !== ''"
              @click="run('start', app)"
            >
              启动
            </UiButton>
            <UiButton
              v-if="canStop(app)"
              status="danger"
              size="small"
              :loading="busy === `stop:${app.id}`"
              :disabled="busy !== ''"
              @click="run('stop', app)"
            >
              停止
            </UiButton>
          </template>
        </div>
      </article>
    </div>
  </UiCard>
</template>

<style scoped>
.app-head,
.app-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.app-toolbar {
  margin-bottom: var(--sp-12);
}

.app-list {
  display: flex;
  flex-direction: column;
}

/* A hairline between rows, not a second bordered box: the card this list sits
   in is Arco's, and a nested self-drawn card would be a skin the library
   already owns. */
.app-row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
  padding-block: var(--sp-12);
  border-bottom: 1px solid var(--color-border-2);
}

.app-row:last-child {
  border-bottom: 0;
}

.app-main {
  display: flex;
  flex: 1 1 var(--size-320);
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.app-actions {
  justify-content: flex-end;
}

.app-message {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
