<script setup lang="ts">
// P9-2 M-4: whole-instance exports of one server. The archive covers every
// schema and is downloaded/deleted through the same backup byte routes as a
// schema dump; its catalogue row is addressable by id.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  EmptyState,
  UiAlert,
  UiButton,
  UiTable,
  UiTag,
  UiTypedConfirm,
  reportError,
  statusColor,
  toast,
} from '../../../components/ui'
import {
  deleteDatabaseBackup,
  exportServerInstance,
  listServerInstanceBackups,
  serverDatabaseBackupDownloadURL,
  type DatabaseServer,
  type ServerDatabaseBackup,
} from '../../../api/database'
import { backupRowKey, backupStateLabel, backupStateTone, size, timeLabel } from './databaseFormat'

const props = defineProps<{ server: DatabaseServer }>()

const backups = ref<ServerDatabaseBackup[]>([])
const loading = ref(false)
const error = ref('')
const exporting = ref(false)
const deleteTarget = ref<ServerDatabaseBackup | null>(null)
const deleting = ref(false)
const deleteVisible = computed({
  get: () => Boolean(deleteTarget.value),
  set: (open: boolean) => {
    if (!open) deleteTarget.value = null
  },
})
const deleteExpected = computed(() =>
  deleteTarget.value?.id ? deleteTarget.value.backup_name : '',
)
let timer: number | undefined
let loadToken = 0

// Arco's row-key names a field on the record and is read as record[rowKey],
// so the id-or-name key has to exist on the row; a function would give every
// row the same key.
const rows = computed(() => backups.value.map((row) => ({ ...row, row_key: backupRowKey(row) })))

const manageable = ref(false)

// Whole-instance archives are listed in the same table surface as a schema's
// backups: one row per archive, its state and the two byte actions.
const columns = [
  { title: '备份文件', dataIndex: 'backup_name', slotName: 'name' },
  { title: '状态', slotName: 'state', width: 110 },
  { title: '操作', slotName: 'actions', width: 150, fixed: 'right' as const },
]

async function load() {
  const token = ++loadToken
  loading.value = true
  error.value = ''
  try {
    const res = await listServerInstanceBackups(props.server.id)
    if (token !== loadToken) return
    backups.value = res.backups
    manageable.value =
      props.server.management_mode !== 'readonly' &&
      (props.server.auth_mode === 'socket' || props.server.has_admin_secret)
    if (backups.value.some((b) => b.state === 'queued' || b.state === 'running')) {
      startPoll()
    } else {
      stopPoll()
    }
  } catch (e) {
    if (token !== loadToken) return
    error.value = '读取整实例备份失败，请稍后重试'
    reportError(e)
  } finally {
    if (token === loadToken) loading.value = false
  }
}

async function exportInstance() {
  exporting.value = true
  try {
    const out = await exportServerInstance(props.server.id)
    toast.success(`整实例导出已提交：${out.job_id}`)
    await load()
    startPoll()
  } catch (e) {
    reportError(e)
  } finally {
    exporting.value = false
  }
}

function startPoll() {
  stopPoll()
  timer = window.setInterval(() => {
    void load()
  }, 1500)
}

function stopPoll() {
  if (timer !== undefined) {
    window.clearInterval(timer)
    timer = undefined
  }
}

function download(b: ServerDatabaseBackup) {
  if (b.state !== 'ready' || !b.id) return
  const link = document.createElement('a')
  link.href = serverDatabaseBackupDownloadURL(b.id)
  link.download = b.backup_name
  link.rel = 'noopener'
  document.body.appendChild(link)
  link.click()
  link.remove()
}

function openDelete(b: ServerDatabaseBackup) {
  deleteTarget.value = b
}

async function doDelete() {
  const b = deleteTarget.value
  if (!b?.id || deleting.value) return
  deleting.value = true
  try {
    // The operator confirms the visible backup name, but the wire request
    // still addresses the catalogue row by its real id in both path and
    // confirm (v1 checks the confirm against the route target).
    await deleteDatabaseBackup(b.id, b.id)
    toast.success('整实例备份已删除')
    deleteTarget.value = null
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    deleting.value = false
  }
}

onBeforeUnmount(stopPoll)
watch(
  () => props.server.id,
  (id, previous) => {
    if (id !== previous) {
      backups.value = []
      deleteTarget.value = null
      error.value = ''
    }
    void load()
  },
  { immediate: true },
)
</script>

<template>
  <section class="instance">
    <div class="head">
      <div>
        <strong>整实例导出</strong>
        <p class="hint">
          MariaDB 使用 <code>mysqldump --all-databases</code>，PostgreSQL 使用
          <code>pg_dumpall</code>；归档包含全部库与全局对象。
        </p>
      </div>
      <div class="tools">
        <UiButton
          type="primary"
          size="small"
          :loading="exporting"
          :disabled="!manageable"
          @click="exportInstance"
        >
          导出整实例
        </UiButton>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      </div>
    </div>

    <UiAlert v-if="!manageable" type="info">
      该服务器只读或缺少管理凭据，只能查看已保留的整实例备份。
    </UiAlert>
    <UiAlert v-if="error && backups.length" type="warning">{{ error }}</UiAlert>

    <UiTable
      :columns="columns"
      :data="rows"
      :loading="loading"
      :pagination="false"
      :scroll="{ x: '100%', minWidth: 560 }"
      row-key="row_key"
      stripe
    >
      <template #name="{ record }">
        <div class="main">
          <strong class="mono">{{ record.backup_name }}</strong>
          <span class="meta">
            {{ timeLabel(record.created_at) }} · {{ size(record.size_bytes) }}
            <template v-if="record.error_code"> · {{ record.error_code }}</template>
          </span>
        </div>
      </template>
      <template #state="{ record }">
        <UiTag size="small" :color="statusColor(backupStateTone(record.state))">
          {{ backupStateLabel(record.state) }}
        </UiTag>
      </template>
      <template #actions="{ record }">
        <div class="row-actions">
          <UiButton v-if="record.state === 'ready'" size="small" @click="download(record)">
            下载
          </UiButton>
          <UiButton
            size="small"
            status="danger"
            :disabled="record.state === 'queued' || record.state === 'running'"
            @click="openDelete(record)"
          >
            删除
          </UiButton>
        </div>
      </template>
      <template #empty>
        <EmptyState
          v-if="error"
          kind="error"
          title="读取整实例备份失败"
          :reason="error"
          next="确认节点在线与当前账号权限后重试。"
        >
          <template #actions>
            <UiButton type="primary" :loading="loading" @click="load">重试</UiButton>
          </template>
        </EmptyState>
        <EmptyState
          v-else
          kind="empty"
          title="暂无整实例备份"
          reason="还没有对这台服务器执行整实例导出。"
          next="导出后可在本列下载或删除；导出任务在后台执行。"
        />
      </template>
    </UiTable>

    <UiTypedConfirm
      v-model:visible="deleteVisible"
      title="删除整实例备份"
      :expected="deleteExpected"
      :description="`只删除保留的归档与目录行，不影响服务器上的数据库。将删除备份「${deleteTarget?.backup_name ?? ''}」。`"
      confirm-label="删除"
      danger
      :busy="deleting"
      @confirm="doDelete"
    />
  </section>
</template>

<style scoped>
.instance {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  margin-top: var(--sp-16);
}

.head,
.tools,
.row-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.head {
  justify-content: space-between;
}

.row-actions {
  gap: var(--sp-4);
}

.main {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.hint,
.meta {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
