<script setup lang="ts">
// Backups of one server-first database. The human administrator acts directly:
// no AI approval nonce. Restore asks for the database name, delete for the
// backup name, and both are checked again on the server.
import { computed, ref, watch } from 'vue'
import {
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  reportError,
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

const manageable = computed(
  () =>
    props.server.management_mode !== 'readonly' &&
    (props.server.auth_mode === 'socket' || props.server.has_admin_secret),
)
const canWrite = computed(() => manageable.value)
const restoreValid = computed(
  () => !!restoreTarget.value && restoreConfirm.value.trim() === props.database.name,
)
const deleteValid = computed(
  () => !!deleteTarget.value && deleteConfirm.value.trim() === deleteTarget.value.backup_name,
)

async function load() {
  loading.value = true
  try {
    const res = await listServerDatabaseBackups(props.server.id, props.database.name)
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
    const res = await createServerDatabaseBackup(props.server.id, props.database.name)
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
// HttpOnly session cookie.
function download(b: ServerDatabaseBackup) {
  if (b.state !== 'ready') return
  const link = document.createElement('a')
  link.href = serverDatabaseBackupDownloadURL(
    props.server.id,
    props.database.name,
    b.backup_name,
  )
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
    await restoreServerDatabaseBackup(
      props.server.id,
      props.database.name,
      b.backup_name,
      restoreConfirm.value.trim(),
    )
    toast.success('恢复任务已提交；失败时任务会尝试用安全 dump 回滚')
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
    await deleteServerDatabaseBackup(
      props.server.id,
      props.database.name,
      b.backup_name,
      deleteConfirm.value.trim(),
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

const stateLabels: Record<string, string> = {
  queued: '排队中',
  running: '执行中',
  ready: '可用',
  failed: '失败',
  canceled: '已取消',
  missing: '文件缺失',
}

function stateLabel(state: string): string {
  return stateLabels[state] ?? state
}

function stateTone(state: string): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  if (state === 'ready') return 'success'
  if (state === 'running') return 'info'
  if (state === 'queued') return 'warning'
  if (state === 'failed' || state === 'missing') return 'danger'
  return 'neutral'
}

function size(bytes: number): string {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
}

function when(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

watch(() => [props.server.id, props.database.name], load, { immediate: true })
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
      <UiButton :loading="loading" @click="load">刷新</UiButton>
      <span class="hint">数据库 {{ database.name }} · {{ database.charset || '默认字符集' }}</span>
    </div>

    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
    <div v-if="loading" class="hint">正在读取备份…</div>
    <EmptyState
      v-else-if="!backups.length"
      kind="empty"
      title="暂无备份"
      reason="这个数据库还没有面板创建的备份文件。"
      next="创建备份后，可以在这里恢复、下载或删除。"
      :cta="canWrite ? '创建备份' : ''"
      :busy="busy === 'create'"
      @action="create"
    />
    <div v-else class="list">
      <div v-for="b in backups" :key="b.backup_name" class="item">
        <div class="main">
          <strong class="mono">{{ b.backup_name }}</strong>
          <span class="meta">
            {{ when(b.created_at) }} · {{ size(b.size_bytes) }}
            <template v-if="b.error_code"> · {{ b.error_code }}</template>
          </span>
        </div>
        <StatusTag :tone="stateTone(b.state)" :text="stateLabel(b.state)" />
        <UiButton v-if="b.state === 'ready'" size="small" @click="download(b)">
          下载
        </UiButton>
        <UiButton
          size="small"
          :disabled="!canWrite || b.state !== 'ready'"
          @click="openRestore(b)"
        >
          恢复
        </UiButton>
        <UiButton
          size="small"
          status="danger"
          :disabled="b.state === 'queued' || b.state === 'running'"
          @click="openDelete(b)"
        >
          删除
        </UiButton>
      </div>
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
        <span class="hint">输入数据库名确认恢复。</span>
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
.item {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.list {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  overflow: auto;
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
}

.item {
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.item:last-child {
  border-bottom: none;
}

.main {
  display: flex;
  flex: 1;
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
