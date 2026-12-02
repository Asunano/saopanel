<script setup lang="ts">
// The installed-app grid is the dashboard's only link into the store. It reads
// the same list the store page does and never invents a price, memory or
// expiry: the card shows what the app view actually carries.
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { act, listApps, type AppView } from '../../api/appstore'
import {
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  reportError,
  toast,
  type StatusTone,
} from '../../components/ui'

const props = withDefaults(
  defineProps<{ isAdmin: boolean; refreshKey?: number }>(),
  { refreshKey: 0 },
)
const router = useRouter()

const apps = ref<AppView[]>([])
const loading = ref(true)
const error = ref('')
const busy = ref('')
let sequence = 0

const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}
const stateToneMap: Record<string, StatusTone> = {
  running: 'success',
  installing: 'warning',
  removing: 'warning',
  stopped: 'neutral',
  not_installed: 'neutral',
}

const installed = computed(() =>
  apps.value
    .filter((app) => app.state !== 'not_installed')
    .sort((a, b) => {
      const rank = (state: string) => (state === 'running' ? 0 : state === 'stopped' ? 1 : 2)
      return rank(a.state) - rank(b.state) || a.name.localeCompare(b.name, 'zh-CN')
    }),
)
const visibleApps = computed(() => installed.value.slice(0, 8))
const hiddenCount = computed(() => Math.max(0, installed.value.length - visibleApps.value.length))
const runningCount = computed(
  () => installed.value.filter((app) => app.state === 'running').length,
)
const stoppedCount = computed(
  () => installed.value.filter((app) => app.state === 'stopped').length,
)

function initial(name: string): string {
  return name.trim().slice(0, 1).toUpperCase() || '?'
}

function label(app: AppView): string {
  return stateText[app.state] ?? app.state
}

function tone(app: AppView): StatusTone {
  return stateToneMap[app.state] ?? 'neutral'
}

function version(app: AppView): string {
  return app.installed_version || app.version
}

function canToggle(app: AppView): boolean {
  return (
    props.isAdmin &&
    app.kind !== 'files' &&
    app.runtime !== 'files' &&
    (app.state === 'running' || app.state === 'stopped')
  )
}

async function load() {
  const current = ++sequence
  if (!apps.value.length) loading.value = true
  try {
    const next = await listApps()
    if (current !== sequence) return
    apps.value = next
    error.value = ''
  } catch (e) {
    if (current !== sequence) return
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    if (current === sequence) loading.value = false
  }
}

async function toggle(app: AppView) {
  if (busy.value) return
  const op = app.state === 'running' ? 'stop' : 'start'
  busy.value = app.id
  try {
    apps.value = await act(op, app.id)
    toast.success(`${app.name}：${op === 'stop' ? '已停止' : '已启动'}`)
    error.value = ''
  } catch (e) {
    reportError(e, `${app.name} ${op === 'stop' ? '停止' : '启动'}失败`)
  } finally {
    busy.value = ''
  }
}

function goStore() {
  void router.push('/appstore')
}

function onEmptyAction() {
  if (error.value) void load()
  else goStore()
}

onMounted(() => void load())
watch(() => props.refreshKey, () => void load())
</script>

<template>
  <UiCard class="apps-card" :bordered="false">
    <div class="apps-head">
      <div>
        <h2>已安装软件</h2>
        <span class="hint">
          {{ installed.length ? `共 ${installed.length} 个，按运行状态排序` : '应用商店中的已安装应用' }}
        </span>
      </div>
      <RouterLink class="apps-link" to="/appstore">应用商店</RouterLink>
    </div>

    <UiAlert v-if="error && apps.length" type="error" title="软件列表读取失败">
      {{ error }}；继续显示上一次成功读取的状态。
      <template #action>
        <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && !apps.length" :animation="true" />

    <EmptyState
      v-else-if="!visibleApps.length"
      :kind="error ? 'error' : 'empty'"
      :title="error ? '软件状态不可用' : '还没有已安装的软件'"
      :reason="error || '应用商店里的应用安装后会出现在这里。'"
      :next="error ? '检查应用商店接口后重试。' : '先到应用商店挑选运行环境或工具。'"
      :cta="error ? '重新读取' : '去应用商店'"
      @action="onEmptyAction"
    />

    <div v-else class="app-grid">
      <article v-for="app in visibleApps" :key="app.id" class="app-item">
        <RouterLink class="app-avatar" :to="{ path: '/appstore' }" :aria-label="`打开 ${app.name}`">
          {{ initial(app.name) }}
        </RouterLink>
        <div class="app-identity">
          <RouterLink class="app-name" :to="{ path: '/appstore' }" :title="app.name">
            {{ app.name }}
          </RouterLink>
          <span class="app-version" :title="`版本 ${version(app)}`">v{{ version(app) }}</span>
        </div>
        <StatusTag :tone="tone(app)" :text="label(app)" dot />
        <p v-if="app.summary" class="app-summary" :title="app.summary">
          {{ app.summary }}
        </p>
        <UiButton
          v-if="canToggle(app)"
          class="app-action"
          size="small"
          :loading="busy === app.id"
          :disabled="!!busy && busy !== app.id"
          @click="toggle(app)"
        >
          {{ app.state === 'running' ? '停止' : '启动' }}
        </UiButton>
        <span
          v-else-if="isAdmin && (app.kind === 'files' || app.runtime === 'files')"
          class="app-action hint"
        >
          无独立服务
        </span>
        <span v-else-if="isAdmin" class="app-action hint">
          状态处理中
        </span>
      </article>
    </div>

    <div v-if="visibleApps.length" class="apps-foot">
      <span class="hint">运行 {{ runningCount }} · 停止 {{ stoppedCount }}</span>
      <RouterLink to="/appstore">管理应用</RouterLink>
    </div>

    <p v-if="hiddenCount" class="apps-more hint">
      还有 {{ hiddenCount }} 个已安装应用，
      <RouterLink to="/appstore">去应用商店查看</RouterLink>。
    </p>
  </UiCard>
</template>

<style scoped>
.apps-card {
  display: flex;
  height: 100%;
  min-width: 0;
  flex-direction: column;
}

.apps-card > :deep(*) {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}

.apps-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.apps-head h2 {
  display: inline;
  margin: 0 var(--sp-8) 0 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.apps-link,
.apps-more a {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  text-decoration: none;
}

.apps-link:hover,
.apps-more a:hover {
  text-decoration: underline;
}

.app-grid {
  display: grid;
  flex: 1 1 auto;
  grid-template-columns: repeat(auto-fill, minmax(min(180px, 100%), 1fr));
  align-content: start;
  gap: var(--sp-8);
}

.app-item {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  grid-template-areas:
    'avatar identity status'
    'summary summary summary'
    'action action action';
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
  min-width: 0;
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
}

.app-avatar {
  display: grid;
  grid-area: avatar;
  width: var(--sp-32);
  height: var(--sp-32);
  place-items: center;
  border-radius: var(--border-radius-medium);
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
  font-size: var(--fs-section);
  font-weight: 600;
  text-decoration: none;
}

.app-summary {
  display: -webkit-box;
  grid-area: summary;
  margin: 0;
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.4;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}

.app-identity {
  display: flex;
  grid-area: identity;
  min-width: 0;
  flex-direction: column;
}

.app-name {
  overflow: hidden;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.app-name:hover {
  color: rgb(var(--primary-6));
}

.app-version {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.app-item :deep(.ui-status-tag) {
  grid-area: status;
}

.app-action {
  grid-area: action;
  justify-self: start;
}

.apps-foot {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-top: auto;
  padding-top: var(--sp-8);
  border-top: 1px solid var(--color-border-1);
}

.apps-foot a {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  text-decoration: none;
}

.apps-foot a:hover {
  text-decoration: underline;
}

.apps-more {
  margin: var(--sp-8) 0 0;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .app-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
