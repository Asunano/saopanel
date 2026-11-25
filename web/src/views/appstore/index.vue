<script setup lang="ts">
// The store: one row per app, with the install/uninstall action and the live
// progress of whichever operation is running. The frame is ListPage, so the
// page inherits the same header, table and spacing as every other list.

import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  ListPage,
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiProgress,
  UiTag,
} from '../../components/ui'
import {
  act,
  AppError,
  installApp,
  listApps,
  type AppView,
  type WebAppCredential,
} from '../../api/appstore'

const apps = ref<AppView[]>([])
const error = ref('')
const loading = ref(true)
const busy = ref('')
let timer: number | undefined

// The Web App installer asks for the only two things the store cannot guess:
// the site's DNS name and where MySQL listens. No database password is asked
// for, stored or sent.
const installTarget = ref<AppView | null>(null)
const form = ref({ domain: '', dbHost: '127.0.0.1', dbPort: 3306 })
const installing = ref(false)
const credential = ref<WebAppCredential | null>(null)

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

function openInstall(app: AppView) {
  if (app.kind === 'webapp') {
    installTarget.value = app
    form.value = { domain: '', dbHost: '127.0.0.1', dbPort: 3306 }
    return
  }
  run('install', app.id)
}

async function confirmInstall() {
  const app = installTarget.value
  if (!app) return
  installing.value = true
  try {
    const res = await installApp(app.id, {
      domain: form.value.domain.trim(),
      db_host: form.value.dbHost.trim(),
      db_port: Number(form.value.dbPort),
    })
    apps.value = res.apps
    credential.value = res.webapp ?? null
    installTarget.value = null
    error.value = ''
  } catch (e) {
    error.value = e instanceof AppError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    installing.value = false
  }
}

function kindText(app: AppView) {
  return app.kind === 'webapp' ? 'PHP 应用' : '服务'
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
        <span class="summary">{{ kindText(record) }}<template v-if="record.web_root"> · {{ record.web_root }}</template></span>
        <span v-if="record.auth_user" class="summary">登录用户：{{ record.auth_user }}</span>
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
        @click="openInstall(record)"
      >
        安装
      </UiButton>
      <template v-else-if="record.state === 'installing'">
        <UiButton size="small" status="danger" @click="run('cancel', record.id)">取消</UiButton>
      </template>
      <template v-else-if="record.kind === 'webapp'">
        <a v-if="record.webapp_url" class="link" :href="record.webapp_url" target="_blank" rel="noreferrer">
          打开
        </a>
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

  <UiAlert v-if="credential" type="success" closable @close="credential = null">
    <div class="credential">
      <strong>phpMyAdmin 已安装</strong>
      <span>地址：<a class="link" :href="credential.webapp_url" target="_blank" rel="noreferrer">{{ credential.webapp_url }}</a></span>
      <span>Basic Auth 用户名：{{ credential.auth_user }}</span>
      <span>Basic Auth 密码：<code>{{ credential.auth_password }}</code></span>
      <span class="summary">密码只显示这一次；数据库账号请在 phpMyAdmin 登录页自行输入，面板不保存数据库密码。</span>
    </div>
  </UiAlert>

  <UiModal
    :visible="installTarget !== null"
    title="安装 Web App"
    :width="520"
    @cancel="installTarget = null"
  >
    <UiForm :model="form" layout="vertical">
      <UiFormItem label="站点域名" required>
        <UiInput v-model="form.domain" placeholder="例如 pma.example.com" />
      </UiFormItem>
      <UiFormItem label="MySQL / MariaDB 主机">
        <UiInput v-model="form.dbHost" placeholder="127.0.0.1" />
      </UiFormItem>
      <UiFormItem label="端口">
        <UiInput v-model="form.dbPort" type="number" placeholder="3306" />
      </UiFormItem>
      <p class="summary">
        面板会为该域名签发证书并强制 HTTPS；未配置 security.acme.email 时安装会失败并回滚。
        数据库用户名和密码不会写入面板。
      </p>
    </UiForm>
    <template #footer>
      <UiButton @click="installTarget = null">取消</UiButton>
      <UiButton type="primary" :loading="installing" @click="confirmInstall">安装</UiButton>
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

.link {
  color: rgb(var(--primary-6));
  text-decoration: none;
}

.credential {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

code {
  font-family: var(--font-mono);
}
</style>
