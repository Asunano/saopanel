<script setup lang="ts">
// One compact instance picker owns the page. The selected server, its tabs and
// the active data surface share one work surface, so the table starts right
// below the toolbar instead of under a second card and a second header.
import { computed, onMounted, ref } from 'vue'
import {
  EmptyState,
  StatusTag,
  Toolbar,
  UiAlert,
  UiButton,
  UiSelect,
  UiSkeleton,
} from '../../../components/ui'
import { describeApiError } from '../../../errors'
import {
  listDatabaseServers,
  type DatabaseServer,
} from '../../../api/database'
import ServerAdoptDialog from './ServerAdoptDialog.vue'
import ServerBackupsPanel from './ServerBackupsPanel.vue'
import ServerConnectionPanel from './ServerConnectionPanel.vue'
import ServerDatabasePanel from './ServerDatabasePanel.vue'
import ServerUnregisterDialog from './ServerUnregisterDialog.vue'
import ServerUsersPanel from './ServerUsersPanel.vue'

const servers = ref<DatabaseServer[]>([])
const loading = ref(true)
const error = ref('')
const selectedId = ref('')
const tab = ref('databases')
const adoptOpen = ref(false)
const unregisterOpen = ref(false)
const unregisterTarget = ref<DatabaseServer | null>(null)

const engineLabel: Record<string, string> = {
  mysql: 'MariaDB / MySQL',
  postgres: 'PostgreSQL',
}

const modeLabel: Record<string, string> = {
  managed: '面板托管',
  adopted: '宿主接管',
  readonly: '只读',
}

const detailTabs = [
  { key: 'databases', title: '数据库' },
  { key: 'users', title: '账号' },
  { key: 'backups', title: '备份' },
  { key: 'connection', title: '连接信息' },
]

const selected = computed(() => servers.value.find((server) => server.id === selectedId.value) ?? null)
const serverOptions = computed(() =>
  servers.value.map((server) => ({
    label: `${engineLabel[server.engine] ?? server.engine} · ${server.listen || server.id}`,
    value: server.id,
  })),
)

function stateTone(state: string): 'success' | 'warning' | 'neutral' {
  if (state === 'running') return 'success'
  if (state === 'degraded') return 'warning'
  return 'neutral'
}

function stateLabel(state: string): string {
  if (state === 'running') return '运行中'
  if (state === 'degraded') return '连接异常'
  return '未知'
}

function authLabel(server: DatabaseServer): string {
  if (server.auth_mode === 'socket') return '本机 socket 认证'
  return server.has_admin_secret ? '管理凭据已就绪' : '缺少管理凭据'
}

function engineName(server: DatabaseServer): string {
  return engineLabel[server.engine] ?? server.engine
}

async function refresh() {
  loading.value = true
  try {
    const res = await listDatabaseServers()
    servers.value = res.servers
    if (!servers.value.some((server) => server.id === selectedId.value)) {
      selectedId.value = servers.value[0]?.id ?? ''
    }
    error.value = ''
  } catch (e) {
    error.value = describeApiError(e)
  } finally {
    loading.value = false
  }
}

async function onAdopted(server: DatabaseServer) {
  adoptOpen.value = false
  await refresh()
  selectedId.value = server.id
  tab.value = 'databases'
}

function openUnregister(server: DatabaseServer) {
  unregisterTarget.value = server
  unregisterOpen.value = true
}

async function onUnregistered() {
  unregisterTarget.value = null
  await refresh()
}

function onTabKeydown(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  const buttons = Array.from(
    (event.currentTarget as HTMLElement | null)?.querySelectorAll<HTMLButtonElement>(
      '[role="tab"]',
    ) ?? [],
  )
  if (!buttons.length) return
  event.preventDefault()
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let next = current
  if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else if (event.key === 'ArrowLeft') next = current <= 0 ? buttons.length - 1 : current - 1
  else next = current < 0 || current >= buttons.length - 1 ? 0 : current + 1
  const target = buttons[next]
  if (!target?.dataset.tab) return
  tab.value = target.dataset.tab
  target.focus()
}

onMounted(refresh)
</script>

<template>
  <section class="server-surface" aria-label="数据库服务器工作区">
    <Toolbar aria-label="数据库服务器工具栏">
      <template #start>
        <UiButton type="primary" @click="adoptOpen = true">纳管已有服务器</UiButton>
        <label class="instance-field">
          <span class="hint">实例</span>
          <span class="select-wrap">
            <UiSelect
              v-model="selectedId"
              :options="serverOptions"
              :loading="loading"
              placeholder="选择数据库实例"
            />
          </span>
        </label>
      </template>
      <template #end>
        <span class="hint">已发现 {{ servers.length }} 台服务器</span>
        <UiButton :loading="loading" @click="refresh">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="error && servers.length" type="error">{{ error }}</UiAlert>
    <UiSkeleton v-if="loading && !servers.length" :animation="true" />

    <EmptyState
      v-else-if="error"
      class="surface-empty"
      kind="error"
      title="读取数据库服务器失败"
      :reason="error"
      next="确认节点在线、当前账号是管理员，然后重试。"
    >
      <template #actions>
        <UiButton type="primary" :loading="loading" @click="refresh">重试</UiButton>
      </template>
    </EmptyState>

    <EmptyState
      v-else-if="!servers.length"
      class="surface-empty"
      kind="empty"
      title="还没有可管理的数据库服务器"
      reason="应用商店安装 MariaDB / PostgreSQL 后会自动登记；外部服务器也可以纳管。"
      next="纳管后在这里创建数据库、账号并查看备份。"
    />

    <template v-else-if="selected">
      <header class="instance-line">
        <div class="identity">
          <strong>{{ engineName(selected) }}</strong>
          <StatusTag
            :tone="stateTone(selected.state)"
            :text="stateLabel(selected.state)"
            dot
          />
        </div>
        <div class="instance-meta">
          <span>{{ modeLabel[selected.management_mode] ?? selected.management_mode }}</span>
          <span>{{ authLabel(selected) }}</span>
          <span v-if="selected.version">v{{ selected.version }}</span>
          <span class="mono">{{ selected.listen || '未报告监听地址' }}</span>
          <span v-if="selected.node_id">节点 {{ selected.node_id }}</span>
        </div>
        <UiButton
          v-if="selected.management_mode !== 'managed'"
          size="small"
          status="danger"
          @click="openUnregister(selected)"
        >
          解除纳管
        </UiButton>
      </header>

      <nav
        class="sub-tabs"
        role="tablist"
        aria-label="服务器管理分类"
        @keydown="onTabKeydown"
      >
        <button
          v-for="item in detailTabs"
          :key="item.key"
          type="button"
          role="tab"
          class="sub-tab"
          :class="{ 'is-active': item.key === tab }"
          :data-tab="item.key"
          :aria-selected="item.key === tab"
          :tabindex="item.key === tab ? 0 : -1"
          @click="tab = item.key"
        >
          {{ item.title }}
        </button>
      </nav>

      <div class="tab-body">
        <ServerDatabasePanel v-if="tab === 'databases'" :server="selected" />
        <ServerUsersPanel v-else-if="tab === 'users'" :server="selected" />
        <ServerBackupsPanel v-else-if="tab === 'backups'" :server="selected" />
        <ServerConnectionPanel v-else :server="selected" />
      </div>
    </template>

    <EmptyState
      v-else
      class="surface-empty"
      kind="empty"
      title="选择一台服务器"
      reason="上方实例列表选择一个实例后，这里会显示它的数据库与账号。"
      next="纳管外部实例后也可以在这里查看只读目录。"
    />
  </section>

  <ServerAdoptDialog v-model:visible="adoptOpen" @adopted="onAdopted" />

  <ServerUnregisterDialog
    v-model:visible="unregisterOpen"
    :server="unregisterTarget"
    @unregistered="onUnregistered"
  />
</template>

<style scoped src="./DatabaseServers.css"></style>
