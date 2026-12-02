<script setup lang="ts">
// Server-first workspace: the server list chooses the instance, the right side
// owns that instance's databases and accounts. On a narrow screen the list
// becomes a Select so the pane keeps its full width.
import { computed, onMounted, ref } from 'vue'
import {
  EmptyState,
  StatusTag,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiPageTabs,
  UiSelect,
  UiSkeleton,
  reportError,
} from '../../../components/ui'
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

function canManage(server: DatabaseServer): boolean {
  return (
    server.management_mode !== 'readonly' &&
    (server.auth_mode === 'socket' || server.has_admin_secret)
  )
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
    error.value = '读取数据库服务器失败；已安装的 MariaDB/PostgreSQL 会在刷新后自动登记。'
    reportError(e)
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

onMounted(refresh)
</script>

<template>
  <UiCard :bordered="false">
    <Toolbar aria-label="数据库服务器工具栏">
      <template #start>
        <UiButton type="primary" @click="adoptOpen = true">纳管已有服务器</UiButton>
      </template>
      <template #context>
        <span v-if="selected" class="hint">
          {{ engineLabel[selected.engine] ?? selected.engine }} · {{ selected.id }}
        </span>
      </template>
      <template #end>
        <span class="hint">已发现 {{ servers.length }} 台服务器</span>
        <UiButton :loading="loading" @click="refresh">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
    <UiSkeleton v-if="loading && !servers.length" :animation="true" />

    <EmptyState
      v-else-if="!servers.length"
      kind="empty"
      title="还没有可管理的数据库服务器"
      reason="应用商店安装 MariaDB / PostgreSQL 后会自动登记；外部服务器也可以纳管。"
      next="纳管后在这里创建数据库、账号并查看备份。"
      cta="纳管已有服务器"
      @action="adoptOpen = true"
    />

    <template v-else>
      <div class="server-select">
        <UiSelect v-model="selectedId" :options="serverOptions" />
      </div>

      <div class="workspace">
        <nav class="server-list" aria-label="数据库服务器列表">
          <button
            v-for="server in servers"
            :key="server.id"
            type="button"
            class="server-item"
            :class="{ 'is-active': server.id === selectedId }"
            :aria-current="server.id === selectedId ? 'true' : undefined"
            @click="(selectedId = server.id), (tab = 'databases')"
          >
            <span class="server-name">{{ engineLabel[server.engine] ?? server.engine }}</span>
            <span class="mono server-listen">{{ server.version || server.listen || server.id }}</span>
            <span class="server-meta">
              <StatusTag :tone="stateTone(server.state)" :text="stateLabel(server.state)" dot />
              <span class="hint">{{ modeLabel[server.management_mode] ?? server.management_mode }}</span>
            </span>
          </button>
        </nav>

        <section v-if="selected" class="server-pane">
          <header class="pane-head">
            <div class="pane-title">
              <strong>{{ engineLabel[selected.engine] ?? selected.engine }}</strong>
              <StatusTag :tone="stateTone(selected.state)" :text="stateLabel(selected.state)" dot />
              <span class="hint">{{ modeLabel[selected.management_mode] ?? selected.management_mode }}</span>
            </div>
            <div class="pane-meta">
              <span class="mono">{{ selected.listen || '未报告监听地址' }}</span>
              <span>{{ authLabel(selected) }}</span>
              <span v-if="selected.version">{{ selected.version }}</span>
              <span v-if="selected.node_id">节点 {{ selected.node_id }}</span>
            </div>
            <div class="pane-actions">
              <span v-if="!canManage(selected)" class="hint">只读或缺少管理凭据，只能查看。</span>
              <UiButton
                v-if="selected.management_mode !== 'managed'"
                size="small"
                status="danger"
                @click="openUnregister(selected)"
              >
                解除纳管
              </UiButton>
            </div>
          </header>

          <UiPageTabs v-model:active-key="tab" :items="detailTabs" aria-label="服务器管理分类">
            <template #tab-databases>
              <ServerDatabasePanel :server="selected" />
            </template>
            <template #tab-users>
              <ServerUsersPanel :server="selected" />
            </template>
            <template #tab-backups>
              <ServerBackupsPanel :server="selected" />
            </template>
            <template #tab-connection>
              <ServerConnectionPanel :server="selected" />
            </template>
          </UiPageTabs>
        </section>

        <EmptyState
          v-else
          kind="empty"
          title="选择一台服务器"
          reason="左侧列表选择一个实例后，这里会显示它的数据库与账号。"
          next="窄屏时使用上方的服务器下拉框切换。"
        />
      </div>
    </template>
  </UiCard>

  <ServerAdoptDialog v-model:visible="adoptOpen" @adopted="onAdopted" />

  <ServerUnregisterDialog
    v-model:visible="unregisterOpen"
    :server="unregisterTarget"
    @unregistered="onUnregistered"
  />
</template>

<style scoped>
.server-select {
  display: none;
  margin-bottom: var(--sp-12);
}

.workspace {
  display: grid;
  grid-template-columns: 240px minmax(0, 1fr);
  gap: var(--sp-16);
  align-items: start;
}

.server-list {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding-right: var(--sp-8);
  border-right: 1px solid var(--color-border-2);
}

.server-item {
  display: flex;
  min-width: 0;
  min-height: var(--row-height);
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid transparent;
  border-radius: var(--border-radius-medium);
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.server-item:hover {
  background: var(--color-fill-1);
}

.server-item.is-active {
  border-color: rgba(var(--primary-6), 0.28);
  background: rgba(var(--primary-6), 0.08);
}

.server-name {
  overflow: hidden;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.server-listen {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.server-meta,
.pane-title,
.pane-meta,
.pane-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.server-pane {
  min-width: 0;
}

.pane-head {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-bottom: var(--sp-12);
  padding-bottom: var(--sp-12);
  border-bottom: 1px solid var(--color-border-2);
}

.pane-meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.pane-actions {
  justify-content: flex-end;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

@media (max-width: 1199px) {
  .workspace {
    grid-template-columns: minmax(0, 1fr);
  }

  .server-list {
    display: none;
  }

  .server-select {
    display: block;
  }
}
</style>
