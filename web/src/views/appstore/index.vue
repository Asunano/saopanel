<script setup lang="ts">
// The store: one row per app, with the install/uninstall action and the live
// progress of whichever operation is running. The frame is ListPage, so the
// page inherits the same header, table and spacing as every other list.

import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ListPage, UiButton, UiModal, UiProgress, UiTag } from '../../components/ui'
import { act, AppError, listApps, type AppView } from '../../api/appstore'

const apps = ref<AppView[]>([])
const error = ref('')
const loading = ref(true)
const busy = ref('')
let timer: number | undefined

const columns = [
  { title: '应用', dataIndex: 'name', slotName: 'name' },
  { title: '版本', dataIndex: 'version', slotName: 'version' },
  { title: '状态', dataIndex: 'state', slotName: 'state' },
  { title: '端口', dataIndex: 'ports', slotName: 'ports' },
  { title: '操作', dataIndex: 'id', slotName: 'actions' },
]

const anyBusy = computed(() => apps.value.some((a) => a.state === 'installing' || a.state === 'removing'))

const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}

const stateColour = (state: string) => {
  if (state === 'running') return 'green'
  if (state === 'installing' || state === 'removing') return 'orange'
  return 'gray'
}

async function refresh() {
  try {
    apps.value = await listApps()
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
  } finally {
    loading.value = false
  }
}

// A files app is served by another app; installing it needs a decision, not a
// click: what it needs must exist, and its page is plain HTTP on a port.
const dialog = ref<{ open: boolean; app: AppView | null }>({ open: false, app: null })

function askInstall(app: AppView) {
  dialog.value = { open: true, app }
}

async function confirmInstall() {
  const app = dialog.value.app
  dialog.value = { open: false, app: null }
  if (app) await run('install', app.id)
}

const capabilityText: Record<string, string> = {
  'web-server': 'Web 服务器（Nginx）',
  php83_fpm: 'PHP-FPM 8.3',
  mysql: 'MySQL / MariaDB',
}

async function run(action: string, id: string) {
  busy.value = id
  try {
    apps.value = await act(action, id)
    error.value = ''
  } catch (e) {
    error.value = e instanceof AppError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

onMounted(() => {
  refresh()
  // A poll, not a stream: an install is a handful of steps and the card only
  // needs to look alive. The interval stops when nothing is in flight.
  timer = window.setInterval(() => {
    if (anyBusy.value || apps.value.length === 0) refresh()
  }, 1500)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})
</script>

<template>
  <ListPage
    title="应用商店"
    description="静态包、面板托管配置；不调用系统包管理器。"
    :columns="columns"
    :data="apps"
    :loading="loading"
    :error="error"
    row-key="id"
  >
    <template #name="{ record }">
      <div class="app">
        <strong>{{ record.name }}</strong>
        <span class="summary">{{ record.summary }}</span>
      </div>
    </template>

    <template #version="{ record }">
      <span>{{ record.version }}-{{ record.build }}</span>
    </template>

    <template #state="{ record }">
      <UiTag :color="stateColour(record.state)" size="small">{{ stateText[record.state] ?? record.state }}</UiTag>
      <UiProgress
        v-if="record.progress"
        :percent="record.progress.percent / 100"
        :show-text="false"
        size="small"
      />
      <span v-if="record.message" class="summary">{{ record.message }}</span>
    </template>

    <template #ports="{ record }">
      <span>{{ record.ports.join(' / ') || '—' }}</span>
    </template>

    <template #actions="{ record }">
      <UiButton
        v-if="record.state === 'not_installed'"
        type="primary"
        size="small"
        :loading="busy === record.id"
        @click="askInstall(record)"
      >
        安装
      </UiButton>
      <template v-else-if="record.state === 'installing'">
        <UiButton size="small" status="danger" @click="run('cancel', record.id)">取消</UiButton>
      </template>
      <template v-else-if="record.kind === 'files'">
        <UiButton size="small" status="danger" :loading="busy === record.id" @click="run('uninstall', record.id)">
          卸载
        </UiButton>
      </template>
      <template v-else>
        <UiButton size="small" :loading="busy === record.id" @click="run('stop', record.id)">停止</UiButton>
        <UiButton size="small" :loading="busy === record.id" @click="run('start', record.id)">启动</UiButton>
        <UiButton size="small" status="danger" :loading="busy === record.id" @click="run('uninstall', record.id)">
          卸载
        </UiButton>
      </template>
    </template>
  </ListPage>

  <UiModal
    v-model:visible="dialog.open"
    :title="dialog.app ? `安装 ${dialog.app.name}` : '安装'"
    :on-before-ok="confirmInstall"
    @cancel="dialog = { open: false, app: null }"
  >
    <template v-if="dialog.app">
      <p>安装前请确认：</p>
      <ul class="checks">
        <li v-for="need in dialog.app.requires" :key="need">
          {{ capabilityText[need] ?? need }} —— 未安装时安装会失败并列出缺少项
        </li>
      </ul>
      <p v-if="dialog.app.ports.length">
        安装后由 Nginx 提供：<code>http://&lt;本机地址&gt;:{{ dialog.app.ports.join(' / ') }}/</code>
      </p>
      <p class="warn">它是纯 HTTP 页面，公开可访问会被人扫；只在内网或配合防火墙使用。</p>
    </template>
  </UiModal>
</template>

<style scoped>
.app {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.summary {
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.checks {
  margin: 0 0 var(--sp-8);
  padding-left: 1.2em;
}

.warn {
  color: var(--color-text-2);
}
</style>
