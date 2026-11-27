<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ListPage, UiButton, UiTag } from '../../components/ui'
import { listApps } from '../../api/appstore'
import {
  DatabaseError,
  listDatabases,
  type DatabaseSource,
} from '../../api/database'
import RegisterDialog from './components/RegisterDialog.vue'
import SourceDetail from './components/SourceDetail.vue'

const sources = ref<DatabaseSource[]>([])
const sqliteEnabled = ref(false)
const allowDirs = ref<string[]>([])
const loading = ref(true)
const error = ref('')
const selected = ref<DatabaseSource | null>(null)
const registerOpen = ref(false)

const columns = [
  { title: '数据库', dataIndex: 'display_name', slotName: 'name' },
  { title: '引擎', dataIndex: 'engine' },
  { title: '查询', dataIndex: 'query_enabled', slotName: 'query' },
  { title: '只读', dataIndex: 'read_only', slotName: 'readonly' },
  { title: '最近状态', dataIndex: 'last_error_code', slotName: 'probe' },
  { title: '操作', dataIndex: 'id', slotName: 'actions' },
]

async function refresh() {
  loading.value = true
  try {
    const res = await listDatabases()
    sources.value = res.sources
    sqliteEnabled.value = res.sqlite_enabled
    allowDirs.value = res.allow_dirs ?? []
    error.value = ''
    if (selected.value) {
      selected.value = res.sources.find((s) => s.id === selected.value?.id) ?? null
    }
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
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

// phpMyAdmin is an app, not a feature of this page: it is linked here when it is
// installed, and the link is the only thing this page knows about it.
const webAppPort = ref(0)
const webAppURL = computed(() =>
  webAppPort.value ? `http://${window.location.hostname}:${webAppPort.value}/` : '',
)

function openWebApp() {
  window.open(webAppURL.value, '_blank', 'noopener')
}

async function loadWebApp() {
  try {
    const apps = await listApps()
    const app = apps.find(
      (a) => a.capabilities.includes('phpmyadmin') && (a.state === 'running' || a.state === 'stopped'),
    )
    webAppPort.value = app?.ports[0] ?? 0
  } catch {
    // The store is optional here: a panel without it still lists databases.
    webAppPort.value = 0
  }
}

onMounted(() => {
  refresh()
  loadWebApp()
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
    description="只读纳管已有 SQLite / MySQL / Postgres：显式注册、只读 schema、bounded 脱敏预览与查询。面板不会写入目标数据库。"
    :columns="columns"
    :data="sources"
    :loading="loading"
    :error="error"
    row-key="id"
  >
    <template #extra>
      <UiButton v-if="webAppURL" @click="openWebApp">打开 phpMyAdmin</UiButton>
    </template>

    <template #toolbar>
      <UiButton type="primary" @click="registerOpen = true">注册数据库</UiButton>
      <span v-if="!sqliteEnabled" class="hint warn">
        SQLite 注册未启用；MySQL/Postgres 仍可注册。
      </span>
      <span v-else class="hint">
        允许目录：{{ allowDirs.join('、') }}
      </span>
    </template>

    <template #name="{ record }">
      <div class="name">
        <strong>{{ record.display_name || record.id }}</strong>
        <span class="id">{{ record.id }}</span>
      </div>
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
      <UiTag v-if="record.last_error_code" size="small" color="red">
        {{ record.last_error_code }}
      </UiTag>
      <span v-else class="hint">{{ record.last_ok_at || '尚未探测' }}</span>
    </template>

    <template #actions="{ record }">
      <UiButton size="small" type="primary" @click="selected = record">打开</UiButton>
    </template>
  </ListPage>

  <RegisterDialog
    v-model:visible="registerOpen"
    :sqlite-enabled="sqliteEnabled"
    :allow-dirs="allowDirs"
    @created="onCreated"
  />
</template>

<style scoped>
.name {
  display: flex;
  flex-direction: column;
}

.id {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint.warn {
  color: rgb(var(--warning-6));
}
</style>
