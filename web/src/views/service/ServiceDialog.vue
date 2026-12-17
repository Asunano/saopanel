<script setup lang="ts">
// The applications behind a site or a database, in one place.
//
// A site is a rendered nginx config and a database is a row in the panel; what
// actually listens is an app from the store, which lives on another page. The
// operator who sees "502" or "connection refused" should not have to leave the
// detail page, find the store, and work out which card is the server. This
// dialog keeps the two views together without changing either's semantics: it
// starts, stops and reloads the app, and never edits the site's config or the
// target database.
import { computed, onUnmounted, ref, useId, watch } from 'vue'
import {
  EmptyState,
  UiAlert,
  UiButton,
  UiDescriptions,
  UiModal,
  UiSpin,
  UiTabPane,
  UiTabs,
  UiTag,
  reportError,
  toast,
} from '../../components/ui'
import { act, listApps, reloadApp, type AppView } from '../../api/appstore'
import { describeApiError } from '../../errors'

type Op = 'stop' | 'start' | 'restart' | 'reload'

/** Callers pass ids; an AppView they already have is accepted as well. */
type ServiceTarget = string | Pick<AppView, 'id'>

const props = withDefaults(
  defineProps<{ visible: boolean; apps: ServiceTarget[]; title?: string }>(),
  { title: '服务' },
)
const emit = defineEmits<{ (e: 'close'): void }>()

const sections = [
  { key: 'status', title: '状态' },
  { key: 'actions', title: '操作' },
  { key: 'about', title: '说明' },
]
const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}
const busyText: Record<Op, string> = {
  stop: '停止',
  start: '启动',
  restart: '重启',
  reload: '重载配置',
}

const section = ref('status')
const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const tabId = (key: string) => `service-tab-${uid}-${key}`
const panelId = () => `service-panel-${uid}`
const storeApps = ref<AppView[]>([])
const loading = ref(true)
const error = ref('')
const busy = ref('')
let timer: number | undefined

/** Ids the caller asked for, in order and without duplicates. */
const ids = computed(() => {
  const out: string[] = []
  for (const target of props.apps) {
    const id = typeof target === 'string' ? target : target.id
    if (id && !out.includes(id)) out.push(id)
  }
  return out
})

function placeholder(id: string): AppView {
  return {
    id,
    name: id,
    version: '',
    build: '',
    summary: '',
    capabilities: [],
    kind: '',
    runtime: 'systemd',
    requires: [],
    ports: [],
    state: 'not_installed',
  }
}

/** What the store says now; an id it does not list is shown as 未安装. */
const targets = computed(() =>
  ids.value.map((id) => storeApps.value.find((app) => app.id === id) ?? placeholder(id)),
)
const known = computed(() => new Set(storeApps.value.map((app) => app.id)))
const targetNames = computed(() =>
  targets.value.map((app) => (known.value.has(app.id) ? app.name : app.id)).join('、'),
)

function facts(app: AppView) {
  return [
    { label: '应用', value: app.id },
    { label: '版本', value: app.version ? `${app.version}-${app.build}` : '—' },
    { label: '安装目录', value: app.installed_version || '—' },
    { label: '最近消息', value: app.message || '—' },
  ]
}

const canStop = (app: AppView) => app.state === 'running'
const canStart = (app: AppView) => app.state === 'stopped'

function select(key: string) {
  section.value = String(key)
}

// A read failure stays inline with a retry; the poll shares the same surface
// instead of stacking a toast over the dialog's own message.
async function load() {
  try {
    storeApps.value = await listApps()
    error.value = ''
  } catch (e) {
    error.value = describeApiError(e)
  } finally {
    loading.value = false
  }
}

function stopPoll() {
  if (timer) window.clearInterval(timer)
  timer = undefined
}

// A start/stop is a job, so the card the operator is looking at lags behind the
// click by one job. Polling while the dialog is open is what makes the tag flip
// from 运行中 to 已停止 without closing and reopening it.
function startPoll() {
  stopPoll()
  timer = window.setInterval(() => {
    if (!busy.value) load()
  }, 2000)
}

watch(
  () => props.visible,
  (visible) => {
    if (visible) {
      loading.value = true
      load()
      startPoll()
    } else {
      stopPoll()
    }
  },
  { immediate: true },
)
onUnmounted(stopPoll)

/** waitForState polls the list until the job that is changing it has landed. */
async function waitForState(id: string, states: AppView['state'][]): Promise<boolean> {
  for (let i = 0; i < 40; i += 1) {
    const list = await listApps()
    storeApps.value = list
    const app = list.find((row) => row.id === id)
    if (!app || states.includes(app.state)) return true
    await new Promise((resolve) => setTimeout(resolve, 300))
  }
  return false
}

async function run(op: Op, app: AppView) {
  busy.value = `${op}:${app.id}`
  try {
    if (op === 'reload') {
      storeApps.value = await reloadApp(app.id)
      toast.success(`${app.name} 配置已重载`)
    } else if (op === 'restart') {
      storeApps.value = await act('stop', app.id)
      // The agent runs one job per app at a time: submitting start while the
      // stop is still in flight would answer app_busy and leave it stopped.
      if (!(await waitForState(app.id, ['stopped', 'not_installed']))) {
        throw new Error('停止没有在 12 秒内完成，重启已中止；请稍后查看状态')
      }
      storeApps.value = await act('start', app.id)
      toast.success(`${app.name} 已提交重启（停止后启动）`)
    } else {
      storeApps.value = await act(op, app.id)
      toast.success(`${app.name} 已提交${op === 'stop' ? '停止' : '启动'}`)
    }
  } catch (e) {
    reportError(e, `${app.name} ${busyText[op]}失败`)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <UiModal :visible="visible" :title="title" :width="720" :footer="false" @cancel="emit('close')">
    <div class="service">
      <nav class="service-nav" aria-label="服务分区">
        <UiTabs
          :active-key="section"
          class="service-tabs"
          direction="vertical"
          size="small"
          aria-label="服务分区"
          :tab-id="tabId"
          :panel-id="panelId"
          hide-content
          @update:active-key="(key) => select(String(key))"
        >
          <UiTabPane v-for="item in sections" :key="item.key" :title="item.title" />
        </UiTabs>
      </nav>

      <div :id="panelId()" class="service-body" role="tabpanel" :aria-labelledby="tabId(section)">
        <UiAlert v-if="error && storeApps.length" type="warning" title="应用状态刷新失败">
          {{ error }}
          <template #action>
            <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
          </template>
        </UiAlert>
        <div v-if="loading && !storeApps.length" class="service-state">
          <UiSpin tip="正在读取应用状态…" />
        </div>
        <UiAlert v-else-if="error && !storeApps.length" type="error" title="应用状态读取失败" role="alert">
          {{ error }}
          <template #action>
            <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
          </template>
        </UiAlert>
        <EmptyState
          v-else-if="!targets.length" title="没有需要操作的应用"
          reason="这个弹窗没有收到任何应用标识。" next="从站点或数据库页面重新打开服务面板。"
        />

        <template v-else-if="section === 'status'">
          <div v-for="app in targets" :key="app.id" class="app">
            <div class="app-head">
              <strong>{{ app.name }}</strong>
              <UiTag :color="app.state === 'running' ? 'green' : 'gray'" size="small">
                {{ stateText[app.state] ?? app.state }}
              </UiTag>
            </div>
            <UiDescriptions :data="facts(app)" :column="1" />
            <p v-if="!known.has(app.id)" class="hint">
              应用商店没有 {{ app.id }}：面板没有随包提供它，或清单目录为空。
            </p>
          </div>
          <div class="row">
            <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
            <span class="hint">打开期间每 2 秒自动刷新；启动和停止是后台任务，状态会稍后变化。</span>
          </div>
        </template>

        <template v-else-if="section === 'actions'">
          <div v-for="app in targets" :key="app.id" class="app">
            <div class="app-head">
              <strong>{{ app.name }}</strong>
              <UiTag :color="app.state === 'running' ? 'green' : 'gray'" size="small">
                {{ stateText[app.state] ?? app.state }}
              </UiTag>
            </div>
            <UiAlert v-if="app.state === 'not_installed'" type="warning">
              {{ app.name }} 未安装：先在应用商店安装，再回到这里操作。
            </UiAlert>
            <template v-else>
              <div class="row">
                <UiButton
                  size="small"
                  :loading="busy === `stop:${app.id}`"
                  :disabled="!canStop(app) || busy !== ''"
                  @click="run('stop', app)"
                >
                  停止
                </UiButton>
                <UiButton
                  size="small"
                  :loading="busy === `restart:${app.id}`"
                  :disabled="!canStop(app) || busy !== ''"
                  @click="run('restart', app)"
                >
                  重启
                </UiButton>
                <UiButton
                  size="small"
                  :loading="busy === `reload:${app.id}`"
                  :disabled="!canStop(app) || busy !== ''"
                  @click="run('reload', app)"
                >
                  重载配置
                </UiButton>
                <UiButton
                  size="small"
                  :loading="busy === `start:${app.id}`"
                  :disabled="!canStart(app) || busy !== ''"
                  @click="run('start', app)"
                >
                  启动
                </UiButton>
              </div>
              <p class="hint">
                重载只让进程重新读取配置，不重启；应用没有 reload_signal 时会拒绝。重启是停止后再启动，
                连接会短暂中断。
              </p>
            </template>
          </div>
        </template>

        <template v-else>
          <p class="about">这里操作的是应用商店安装的应用，不是站点配置，也不是目标数据库里的数据。</p>
          <ul class="about-list">
            <li>站点由 nginx 与 php-fpm 提供；这里操作的是商店安装的这两个应用，不是站点配置本身。</li>
            <li>数据库由 mariadb / postgresql 应用提供；面板只改应用状态，不写目标库。</li>
            <li>停止后端口不再监听：站点会返回 502，数据库连接会断开。</li>
            <li>启动、停止在后台任务里执行，状态会晚几秒变化；重载在当前请求里完成。</li>
            <li>按钮置灰表示当前状态不允许该操作（未安装、安装中或已经处于该状态）。</li>
          </ul>
          <p class="hint">本弹窗当前的应用：{{ targetNames || '无' }}。</p>
        </template>
      </div>
    </div>
  </UiModal>
</template>

<style scoped>
.service {
  display: flex;
  gap: var(--sp-16);
  min-height: var(--size-300);
}

.service-nav {
  flex: none;
  width: var(--size-120);
  border-right: 1px solid var(--color-border-2);
  padding-right: var(--sp-8);
}

.service-tabs {
  width: 100%;
}

.service-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-12);
  min-width: 0;
}

.service-state {
  display: flex;
  min-height: var(--size-180);
  align-items: center;
  justify-content: center;
}

.app {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.app-head {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.hint,
.about {
  margin: 0;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.about {
  color: var(--color-text-2);
}

.about-list {
  margin: 0;
  padding-left: 1.2em;
  font-size: var(--fs-hint);
  color: var(--color-text-2);
}
</style>
