<script setup lang="ts">
// One compact instance picker owns the page. The selected server, its tabs and
// the active data surface share one work surface, so the table starts right
// below the toolbar instead of under a second card and a second header.
import { computed, onMounted, ref, watch } from 'vue'
import {
  EmptyState,
  Toolbar,
  UiAlert,
  UiButton,
  UiPageTabs,
  UiSelect,
  UiSkeleton,
  UiTag,
  statusColor,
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

const props = withDefaults(
  defineProps<{
    /** The server the program card asked to manage; selected after a refresh. */
    initialServerId?: string
    /** The work surface does not offer adoption; only the external modal does. */
    showAdopt?: boolean
    /**
     * When set, only these registry rows are listed. The primary surface passes
     * the server linked to the installed database program, so an adopted
     * instance cannot become the page's default model.
     */
    filterIds?: string[]
    /** When set, only rows whose management_mode is in this list are listed. */
    filterModes?: string[]
    /** The external-connections modal owns the primary connect button. */
    hideAdoptAction?: boolean
    /** Embedded in the page work card: its own toolbar and instance header are hidden. */
    embedded?: boolean
  }>(),
  {
    initialServerId: '',
    showAdopt: false,
    filterIds: undefined,
    filterModes: undefined,
    hideAdoptAction: false,
  },
)

const emit = defineEmits<{ (e: 'changed'): void }>()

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
  sqlite: 'SQLite',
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
const visibleServers = computed(() => {
  let rows = servers.value
  const ids = props.filterIds
  if (ids) {
    const allowed = new Set(ids)
    rows = rows.filter((server) => allowed.has(server.id))
  }
  const modes = props.filterModes
  if (modes) {
    const allowed = new Set(modes)
    rows = rows.filter((server) => allowed.has(server.management_mode))
  }
  return rows
})
const selected = computed(
  () => visibleServers.value.find((server) => server.id === selectedId.value) ?? null,
)
const serverOptions = computed(() =>
  visibleServers.value.map((server) => ({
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
  // The v1 row is a registry entry, not a probe result: an empty state means
  // the server is registered, not that its health is unknown.
  if (!state) return '已登记'
  if (state === 'running') return '运行中'
  if (state === 'degraded') return '连接异常'
  return '未知'
}

function authLabel(server: DatabaseServer): string {
  // SQLite is a file, not a listener: it has no socket account or secret.
  if (server.engine === 'sqlite') return '本地文件'
  if (server.auth_mode === 'socket') return '本机 socket 认证'
  return server.has_admin_secret ? '管理凭据已就绪' : '缺少管理凭据'
}

function engineName(server: DatabaseServer): string {
  return engineLabel[server.engine] ?? server.engine
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const res = await listDatabaseServers()
    servers.value = res.servers
    const wanted = props.initialServerId
    if (wanted && visibleServers.value.some((server) => server.id === wanted)) {
      selectedId.value = wanted
    }
    if (!visibleServers.value.some((server) => server.id === selectedId.value)) {
      selectedId.value = visibleServers.value[0]?.id ?? ''
    }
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
  emit('changed')
}

function openUnregister(server: DatabaseServer) {
  unregisterTarget.value = server
  unregisterOpen.value = true
}

async function onUnregistered() {
  unregisterTarget.value = null
  await refresh()
  emit('changed')
}

function selectServer(id: string) {
  if (!id) return
  selectedId.value = id
  tab.value = 'databases'
}

defineExpose({ refresh, selectServer, openAdopt: () => { adoptOpen.value = true } })

watch(
  () => props.initialServerId,
  (id) => {
    if (id) selectServer(id)
  },
)

// The program list arrives after this component mounts, so the visible subset
// can change without a server refresh: re-pick when the current row drops out.
watch(
  () => [props.filterIds, props.filterModes],
  () => {
    if (!visibleServers.value.some((server) => server.id === selectedId.value)) {
      selectedId.value = visibleServers.value[0]?.id ?? ''
    }
  },
)

onMounted(refresh)
</script>

<template>
  <section
    class="server-surface"
    :class="{ 'is-embedded': embedded }"
    aria-label="数据库服务器工作区"
  >
    <Toolbar v-if="!embedded" aria-label="数据库服务器工具栏">
      <template #start>
        <UiButton v-if="showAdopt && !hideAdoptAction" type="primary" @click="adoptOpen = true">
          纳管已有服务器
        </UiButton>
        <label v-if="visibleServers.length > 1" class="instance-field">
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
        <span v-if="visibleServers.length > 1" class="hint">共 {{ visibleServers.length }} 个连接</span>
        <span v-else-if="visibleServers.length === 1" class="hint">单实例</span>
        <UiButton :loading="loading" @click="refresh">刷新</UiButton>
      </template>
    </Toolbar>

    <UiAlert v-if="error && visibleServers.length" type="error">{{ error }}</UiAlert>
    <UiSkeleton v-if="loading && !visibleServers.length" :animation="true" />

    <EmptyState
      v-else-if="error && !visibleServers.length"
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
      v-else-if="!visibleServers.length"
      class="surface-empty"
      kind="empty"
      title="还没有可管理的数据库服务器"
      reason="应用商店安装 MariaDB / PostgreSQL 后会自动登记；外部服务器也可以纳管。"
      next="纳管后在这里创建数据库、账号并查看备份。"
    />

    <template v-else-if="selected">
      <header v-if="!embedded" class="instance-line">
        <div class="identity">
          <strong>{{ selected.name || engineName(selected) }}</strong>
          <UiTag size="small" :color="statusColor(stateTone(selected.state))">
            {{ stateLabel(selected.state) }}
          </UiTag>
        </div>
        <div class="instance-meta">
          <span v-if="selected.name">{{ engineName(selected) }}</span>
          <span>{{ modeLabel[selected.management_mode] ?? selected.management_mode }}</span>
          <span>{{ authLabel(selected) }}</span>
          <span v-if="selected.version">v{{ selected.version }}</span>
          <span class="mono">{{ selected.listen || '未报告监听地址' }}</span>
        </div>
        <UiButton
          v-if="selected.management_mode !== 'managed'"
          size="small"
          status="danger"
          @click="openUnregister(selected)"
        >
          断开连接
        </UiButton>
      </header>

      <UiPageTabs
        v-model:active-key="tab"
        class="server-tabs"
        :items="detailTabs"
        aria-label="服务器管理分类"
        :panels="false"
      />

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
