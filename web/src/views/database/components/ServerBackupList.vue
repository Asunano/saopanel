<script setup lang="ts">
// Backups of one server-first database. The human administrator acts directly:
// no AI approval nonce. Restore asks for the database name, delete for the
// backup name, and both are checked again on the server.
import { computed, ref, watch } from 'vue'
import {
  EmptyState,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiTable,
  UiTag,
  reportError,
  statusColor,
  toast,
} from '../../../components/ui'
import {
  createServerDatabaseBackup,
  deleteServerDatabaseBackup,
  listServerDatabaseBackups,
  restoreServerDatabaseBackup,
  serverDatabaseBackupDownloadURL,
  type DatabaseServer,
  type ManagedDatabase,
  type ServerDatabaseBackup,
} from '../../../api/database'
import DatabaseTransferPanel from './DatabaseTransferPanel.vue'
import {
  backupRowKey,
  backupStateLabel,
  backupStateTone,
  size,
  timeLabel,
} from './databaseFormat'

const props = withDefaults(
  defineProps<{
    server: DatabaseServer
    database: ManagedDatabase
    closable?: boolean
  }>(),
  { closable: true },
)
const emit = defineEmits<{ close: [] }>()

const backups = ref<ServerDatabaseBackup[]>([])
const loading = ref(false)
const busy = ref('')
const error = ref('')
const restoreTarget = ref<ServerDatabaseBackup | null>(null)
const restoreConfirm = ref('')
const deleteTarget = ref<ServerDatabaseBackup | null>(null)
const deleteConfirm = ref('')

// The catalogue id is the addressable key; a legacy row without one still gets
// a stable key from the backup name. Arco's row-key names a field on the
// record and is read as record[rowKey], so that key is materialised on the row;
// a function would give every row the same key.
const rows = computed(() => backups.value.map((row) => ({ ...row, row_key: backupRowKey(row) })))

const manageable = computed(
  () =>
    props.server.management_mode !== 'readonly' &&
    (props.server.auth_mode === 'socket' || props.server.has_admin_secret),
)
const canWrite = computed(() => manageable.value)
const columns = [
  { title: '备份文件', dataIndex: 'backup_name', slotName: 'name' },
  { title: '状态', slotName: 'state', width: 110 },
  { title: '操作', slotName: 'actions', width: 210, fixed: 'right' as const },
]
const restoreValid = computed(
  () => !!restoreTarget.value && restoreConfirm.value.trim() === props.database.name,
)
const deleteValid = computed(
  () => !!deleteTarget.value && deleteConfirm.value.trim() === deleteTarget.value.backup_name,
)

async function load() {
  loading.value = true
  try {
    // v1 lists the catalogue by schema id; create, delete, restore and download
    // all address the same rows by their v1 ids.
    const res = await listServerDatabaseBackups(props.database.id)
    backups.value = res.backups
    error.value = ''
  } catch (e) {
    error.value = '读取备份列表失败，请稍后重试'
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function create() {
  if (!canWrite.value) return
  busy.value = 'create'
  try {
    // v1 queues the dump against the schema id; the selected row carries it.
    const res = await createServerDatabaseBackup(
      props.server.id,
      props.database.name,
      '',
      props.database,
    )
    toast.success(`备份任务已提交：${res.backup.backup_name}`)
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

// The download endpoint is same-origin and sets Content-Disposition. A plain
// anchor keeps the dump out of JS memory and lets the browser carry the
// HttpOnly session cookie. v1 addresses the archive by its catalogue id.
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

function openRestore(b: ServerDatabaseBackup) {
  restoreTarget.value = b
  restoreConfirm.value = ''
}

async function doRestore() {
  const b = restoreTarget.value
  if (!b || !restoreValid.value) return
  busy.value = 'restore'
  try {
    // v1 queues a database_import job (202) addressed by the backup id; the
    // typed database name stays the page's own guard and is not a wire field.
    const { job } = await restoreServerDatabaseBackup(
      props.server.id,
      props.database.name,
      b.backup_name,
      restoreConfirm.value.trim(),
      props.database,
      b,
    )
    toast.success(`恢复任务已提交：${job.id}；失败时任务会尝试用安全 dump 回滚`)
    restoreTarget.value = null
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

function openDelete(b: ServerDatabaseBackup) {
  deleteTarget.value = b
  deleteConfirm.value = ''
}

async function doDelete() {
  const b = deleteTarget.value
  if (!b || !deleteValid.value) return
  busy.value = 'delete'
  try {
    // The backup row's id is both the v1 path target and its confirm value.
    await deleteServerDatabaseBackup(
      props.server.id,
      props.database.name,
      b.backup_name,
      deleteConfirm.value.trim(),
      props.database,
      b,
    )
    toast.success('备份已删除')
    deleteTarget.value = null
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

watch(() => [props.server.id, props.database.id], load, { immediate: true })
</script>

<template>
  <div class="backups">
    <UiAlert v-if="!manageable" type="info">该服务器只读或缺少管理凭据，只能查看备份。</UiAlert>
    <UiAlert v-else type="info">
      managed socket 服务器使用包内工具；adopted/readonly 的凭据能力由服务端校验，不支持时以服务端错误为准。
    </UiAlert>
    <UiAlert type="info">
      备份由异步任务写盘；恢复前任务会先生成安全 dump，导入失败时尝试回滚，但恢复仍会覆盖当前库。
    </UiAlert>

    <div class="tools">
      <UiButton type="primary" :loading="busy === 'create'" :disabled="!canWrite" @click="create">
        创建备份
      </UiButton>
      <DatabaseTransferPanel
        :server="server"
        :database="database"
        :can-write="canWrite"
        @changed="load"
      />
      <UiButton :loading="loading" @click="load">刷新</UiButton>
      <span class="hint">数据库 {{ database.name }} · {{ database.charset || '默认字符集' }}</span>
    </div>

    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="rows"
        :loading="loading"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 640 }"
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
              :disabled="!canWrite || record.state !== 'ready'"
              @click="openRestore(record)"
            >
              恢复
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
            kind="empty"
            title="暂无备份"
            reason="这个数据库还没有面板创建的备份文件。"
            next="创建备份后，可以在这里恢复、下载或删除。"
            :cta="canWrite ? '创建备份' : ''"
            :busy="busy === 'create'"
            @action="create"
          />
        </template>
      </UiTable>
    </div>

    <div v-if="closable" class="actions">
      <UiButton @click="emit('close')">关闭</UiButton>
    </div>

    <UiModal
      :visible="Boolean(restoreTarget)"
      title="恢复数据库备份"
      :width="560"
      :footer="false"
      @cancel="restoreTarget = null"
    >
      <div class="form">
        <UiAlert type="warning">
          恢复会覆盖数据库 <strong>{{ database.name }}</strong>。任务会先做安全 dump 并在失败时尝试回滚；仍建议先手动创建一份备份。
        </UiAlert>
        <p class="target mono">{{ restoreTarget?.backup_name }}</p>
        <UiInput v-model="restoreConfirm" :placeholder="database.name" autocomplete="off" />
        <span class="hint">输入数据库名确认恢复。同一数据库同时只能有一个导出或恢复任务，冲突时服务端返回 database_busy。</span>
      </div>
      <div class="actions">
        <UiButton @click="restoreTarget = null">取消</UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="busy === 'restore'"
          :disabled="!restoreValid"
          @click="doRestore"
        >
          恢复
        </UiButton>
      </div>
    </UiModal>

    <UiModal
      :visible="Boolean(deleteTarget)"
      title="删除数据库备份"
      :width="520"
      :footer="false"
      @cancel="deleteTarget = null"
    >
      <div class="form">
        <UiAlert type="warning">只删除面板保留的备份文件，不影响目标数据库。</UiAlert>
        <p class="target mono">{{ deleteTarget?.backup_name }}</p>
        <UiInput v-model="deleteConfirm" :placeholder="deleteTarget?.backup_name" autocomplete="off" />
        <span class="hint">输入备份名确认删除。</span>
      </div>
      <div class="actions">
        <UiButton @click="deleteTarget = null">取消</UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="busy === 'delete'"
          :disabled="!deleteValid"
          @click="doDelete"
        >
          删除
        </UiButton>
      </div>
    </UiModal>
  </div>
</template>

<style scoped>
.backups,
.form {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.backups {
  flex: 1 1 auto;
}

.tools,
.actions,
.row-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.row-actions {
  gap: var(--sp-4);
}

/* The table owns the frame; this only gives it the remaining height and keeps
   the horizontal scroll inside the panel. */
.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  overscroll-behavior-x: contain;
}

.main {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.mono,
.target {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.hint,
.meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
