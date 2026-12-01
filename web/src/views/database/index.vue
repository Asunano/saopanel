<script setup lang="ts">
// The page is server-first: DatabaseServers above owns discovery and direct
// database creation. The table below is the retained read-only source registry
// for external databases; one row per source, split by engine.
import { computed, onMounted, ref, watch } from 'vue'
import {
  ListPage,
  UiButton,
  UiInput,
  UiPopconfirm,
  UiTag,
  reportError,
  toast,
} from '../../components/ui'
import { listApps } from '../../api/appstore'
import { listDatabases, unregisterDatabase, type DatabaseSource } from '../../api/database'
import DatabaseServers from './components/DatabaseServers.vue'
import RegisterDialog from './components/RegisterDialog.vue'
import SourceDetail from './components/SourceDetail.vue'
import TrashDialog from './components/TrashDialog.vue'

const sources = ref<DatabaseSource[]>([])
const sqliteEnabled = ref(false)
const allowDirs = ref<string[]>([])
const loading = ref(true)
const error = ref('')
const selected = ref<DatabaseSource | null>(null)
const registerOpen = ref(false)
const trashOpen = ref(false)
const search = ref('')
const engineTab = ref('all')
const page = ref(1)
const pageSize = 10
// The selection is a promise about rows the operator can still see, so it is
// keyed by id and pruned whenever the list shrinks underneath it.
const selectedKeys = ref<(string | number)[]>([])

watch([search, engineTab], () => {
  selectedKeys.value = []
})

const engineLabel: Record<string, string> = {
  mysql: 'MySQL',
  postgres: 'PostgreSQL',
  sqlite: 'SQLite',
}

const engineChips = computed(() => {
  const count = (engine: string) =>
    engine === 'all' ? sources.value.length : sources.value.filter((s) => s.engine === engine).length
  return [
    { key: 'all', label: '全部', count: count('all') },
    { key: 'mysql', label: 'MySQL / MariaDB', count: count('mysql') },
    { key: 'postgres', label: 'PostgreSQL', count: count('postgres') },
    { key: 'sqlite', label: 'SQLite', count: count('sqlite') },
  ]
})

const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return sources.value.filter((s) => {
    if (engineTab.value !== 'all' && s.engine !== engineTab.value) return false
    if (!needle) return true
    return [s.id, s.display_name, s.engine].some((v) => (v ?? '').toLowerCase().includes(needle))
  })
})

const paged = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize))

const columns = [
  { title: '数据库', dataIndex: 'display_name', slotName: 'name' },
  { title: '引擎', dataIndex: 'engine', slotName: 'engine' },
  { title: '查询', dataIndex: 'query_enabled', slotName: 'query' },
  { title: '只读', dataIndex: 'read_only', slotName: 'readonly' },
  { title: '最近状态', dataIndex: 'last_error_code', slotName: 'probe' },
  { title: '操作', dataIndex: 'id', slotName: 'actions' },
]

async function refresh() {
  loading.value = true
  void loadPhpMyAdminStatus()
  try {
    const res = await listDatabases()
    sources.value = res.sources
    selectedKeys.value = selectedKeys.value.filter((k) => res.sources.some((s) => s.id === k))
    sqliteEnabled.value = res.sqlite_enabled
    allowDirs.value = res.allow_dirs ?? []
    error.value = ''
    if (selected.value) {
      selected.value = res.sources.find((s) => s.id === selected.value?.id) ?? null
    }
    if ((page.value - 1) * pageSize >= filtered.value.length) page.value = 1
  } catch (e) {
    error.value = '读取数据库列表失败，稍后重试'
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function unregister(id: string) {
  try {
    await unregisterDatabase(id)
    toast.success(`已移入回收站 ${id}，30 天内可恢复`)
    if (selected.value?.id === id) selected.value = null
    await refresh()
  } catch (e) {
    reportError(e)
  }
}

// The bulk action is the row action in a loop, not a new endpoint: one refused
// id must not hide the ones that did land, so each failure names itself and the
// successes are reported by count.
async function batchUnregister() {
  const keys = selectedKeys.value
  if (!keys.length) return
  let done = 0
  for (const key of keys) {
    try {
      await unregisterDatabase(String(key))
      done += 1
    } catch (e) {
      reportError(e, `移入回收站失败 ${key}`)
    }
  }
  if (done) toast.success(`已移入回收站 ${done} 个数据库，30 天内可恢复`)
  selectedKeys.value = []
  await refresh()
}

function open(id: string) {
  selected.value = sources.value.find((s) => s.id === id) ?? null
}

function onCreated(src: DatabaseSource) {
  selected.value = src
  refresh()
}

function onUpdated(src: DatabaseSource) {
  selected.value = src
  const i = sources.value.findIndex((s) => s.id === src.id)
  if (i >= 0) sources.value[i] = src
}

function onUnregistered() {
  selected.value = null
  refresh()
}

// The phpMyAdmin package still listens on loopback only. The panel exposes it
// below /phpmyadmin/ after checking the panel session, so the browser never
// needs the raw 8081 vhost or a second public hostname.
const phpMyAdminInstalled = ref(false)

async function loadPhpMyAdminStatus() {
  try {
    const apps = await listApps()
    const app = apps.find(
      (a) => a.capabilities.includes('phpmyadmin') && (a.state === 'running' || a.state === 'stopped'),
    )
    phpMyAdminInstalled.value = Boolean(app)
  } catch {
    phpMyAdminInstalled.value = false
  }
}

function openPhpMyAdmin() {
  window.open('/phpmyadmin/', '_blank', 'noopener,noreferrer')
}

onMounted(() => {
  refresh()
})
</script>

<template>
  <SourceDetail
    v-if="selected"
    :source="selected"
    @back="selected = null"
    @updated="onUpdated"
    @unregistered="onUnregistered"
  />

  <ListPage
    v-else
    title="数据库"
    description="服务器优先：自动登记面板安装的 MariaDB / PostgreSQL，再直接创建数据库。只读纳管保留给外部库和排障。"
    :columns="columns"
    :data="paged"
    :loading="loading"
    :error="error"
    :total="filtered.length"
    :page="page"
    :page-size="pageSize"
    row-key="id"
    selectable
    v-model:selected-keys="selectedKeys"
    @page-change="(p) => (page = p)"
  >
    <template #before>
      <DatabaseServers />
    </template>

    <template #extra>
      <div class="pma-entry">
        <template v-if="phpMyAdminInstalled">
          <UiButton type="primary" size="small" @click="openPhpMyAdmin">
            打开 phpMyAdmin
          </UiButton>
          <span class="hint">受面板登录保护；数据库账号仍由 phpMyAdmin 单独验证</span>
        </template>
        <template v-else>
          <span class="hint">
            未检测到 phpMyAdmin。在应用商店安装 phpMyAdmin（依赖 nginx、PHP-FPM 和 MariaDB）后，可从这里通过面板安全打开。
          </span>
          <UiButton size="small" type="text" @click="loadPhpMyAdminStatus">重新检测</UiButton>
        </template>
      </div>
    </template>

    <template #toolbar>
      <div class="chips">
        <UiButton
          v-for="chip in engineChips"
          :key="chip.key"
          size="small"
          :type="engineTab === chip.key ? 'primary' : 'secondary'"
          @click="(engineTab = chip.key), (page = 1)"
        >
          {{ chip.label }} ({{ chip.count }})
        </UiButton>
      </div>
      <div class="toolbar-row">
        <span class="hint">只读纳管（外部库）</span>
        <UiButton @click="registerOpen = true">注册只读数据库</UiButton>
        <UiButton @click="trashOpen = true">回收站</UiButton>
        <UiPopconfirm
          v-if="selectedKeys.length"
          content="批量移入回收站只影响面板记录，30 天内可恢复；目标数据库不受影响。"
          @ok="batchUnregister"
        >
          <UiButton status="danger">批量移入回收站 ({{ selectedKeys.length }})</UiButton>
        </UiPopconfirm>
        <UiInput v-model="search" placeholder="搜索名称或 ID" allow-clear class="search" />
        <UiButton @click="refresh">刷新</UiButton>
        <span v-if="!sqliteEnabled" class="hint warn">SQLite 注册未启用；MySQL/Postgres 不受影响。</span>
        <span v-else class="hint">SQLite 允许目录：{{ allowDirs.join('、') }}</span>
      </div>
    </template>

    <template #name="{ record }">
      <div class="name">
        <strong>{{ record.display_name || record.id }}</strong>
        <span class="id">{{ record.id }}</span>
      </div>
    </template>

    <template #engine="{ record }">
      <UiTag size="small">{{ engineLabel[record.engine] ?? record.engine }}</UiTag>
    </template>

    <template #query="{ record }">
      <UiTag size="small" :color="record.query_enabled ? 'green' : 'gray'">
        {{ record.query_enabled ? '已开启' : '已关闭' }}
      </UiTag>
    </template>

    <template #readonly="{ record }">
      <UiTag size="small" :color="record.read_only ? 'green' : 'red'">
        {{ record.read_only ? '只读' : '可写' }}
      </UiTag>
    </template>

    <template #probe="{ record }">
      <UiTag v-if="record.last_error_code" size="small" color="red">{{ record.last_error_code }}</UiTag>
      <span v-else class="hint">{{ record.last_ok_at || '尚未探测' }}</span>
    </template>

    <template #actions="{ record }">
      <div class="actions">
        <UiButton size="mini" type="text" @click="open(record.id)">管理</UiButton>
        <UiPopconfirm
          content="移入回收站只影响面板记录，30 天内可恢复；目标数据库不受影响。"
          @ok="unregister(record.id)"
        >
          <UiButton size="mini" type="text" status="danger">移入回收站</UiButton>
        </UiPopconfirm>
      </div>
    </template>

    <template #empty>
      <div class="empty">
        <p>还没有注册只读数据库。</p>
        <p class="hint">
          托管服务器在上方直接创建；外部库没有管理凭据时，才在这里注册只读账号。
        </p>
      </div>
    </template>

  </ListPage>

  <RegisterDialog
    v-model:visible="registerOpen"
    :sqlite-enabled="sqliteEnabled"
    :allow-dirs="allowDirs"
    @created="onCreated"
  />

  <TrashDialog v-if="trashOpen" v-model:visible="trashOpen" @changed="refresh" />
</template>

<style scoped>
.chips {
  display: flex;
  gap: var(--sp-4);
  flex-wrap: wrap;
}

.toolbar-row {
  display: flex;
  gap: var(--sp-8);
  align-items: center;
  flex-wrap: wrap;
}

.search {
  width: 220px;
}

.name {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.id {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  gap: var(--sp-4);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.pma-entry {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.warn {
  color: var(--color-danger-6);
}

.empty {
  padding: var(--sp-16) 0;
  text-align: center;
}
</style>
