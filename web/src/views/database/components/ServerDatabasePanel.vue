<script setup lang="ts">
// One server's databases: catalog, create and destructive drop. The parent
// closes this panel before opening a new server, so a load always belongs to
// the server in the props.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  reportError,
  toast,
} from '../../../components/ui'
import {
  createServerDatabase,
  deleteServerDatabase,
  listServerDatabases,
  type DatabaseServer,
  type ManagedDatabase,
  type ServerDatabaseList,
} from '../../../api/database'
import ServerDatabaseBackups from './ServerDatabaseBackups.vue'

const props = defineProps<{ server: DatabaseServer }>()

const details = ref<ServerDatabaseList | null>(null)
const loading = ref(false)
const error = ref('')
const createOpen = ref(false)
const newName = ref('')
const newConfirm = ref('')
const creating = ref(false)
const deleteOpen = ref(false)
const deleteTarget = ref<ManagedDatabase | null>(null)
const deleteConfirm = ref('')
const deleting = ref(false)
const backupTarget = ref<ManagedDatabase | null>(null)

const manageable = computed(
  () =>
    props.server.management_mode !== 'readonly' &&
    (props.server.auth_mode === 'socket' || props.server.has_admin_secret),
)
const createValid = computed(
  () => !!newName.value.trim() && newConfirm.value.trim() === newName.value.trim(),
)
const deleteValid = computed(
  () => !!deleteTarget.value && deleteConfirm.value.trim() === deleteTarget.value.name,
)

async function load() {
  loading.value = true
  try {
    details.value = await listServerDatabases(props.server.id)
    error.value = ''
  } catch (e) {
    error.value = '读取服务器数据库失败，请稍后重试'
    reportError(e)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  newName.value = ''
  newConfirm.value = ''
  createOpen.value = true
}

async function saveCreate() {
  const name = newName.value.trim()
  if (!createValid.value) return
  creating.value = true
  try {
    await createServerDatabase(props.server.id, name, newConfirm.value.trim())
    toast.success(`已创建数据库 ${name}`)
    createOpen.value = false
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    creating.value = false
  }
}

function openDelete(db: ManagedDatabase) {
  deleteTarget.value = db
  deleteConfirm.value = ''
  deleteOpen.value = true
}

function openBackups(db: ManagedDatabase) {
  backupTarget.value = db
}

async function saveDelete() {
  const db = deleteTarget.value
  if (!db || !deleteValid.value) return
  deleting.value = true
  try {
    await deleteServerDatabase(props.server.id, db.name, deleteConfirm.value.trim())
    toast.success(`已删除数据库 ${db.name}`)
    deleteOpen.value = false
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    deleting.value = false
  }
}

function charsetFor(server: DatabaseServer): string {
  return server.engine === 'postgres' ? 'UTF8' : 'utf8mb4'
}

function size(bytes: number): string {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
}

function summary(databases: ManagedDatabase[]): string {
  if (!databases.length) return '暂无数据库'
  return `${databases.length} 个数据库 · ${databases.map((d) => d.name).join('、')}`
}

watch(() => props.server.id, load, { immediate: true })
</script>

<template>
  <div class="panel">
    <UiAlert v-if="!manageable" type="info">该服务器只读或缺少管理凭据，只能查看目录。</UiAlert>
    <div class="panel-tools">
      <span class="hint">字符集 {{ charsetFor(server) }} · 删除数据库必须输入名称确认，并先生成安全备份。</span>
      <div class="row">
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
        <UiButton type="primary" size="small" :disabled="!manageable" @click="openCreate">
          创建数据库
        </UiButton>
      </div>
    </div>

    <div v-if="loading" class="hint">正在读取服务器目录…</div>
    <UiAlert v-else-if="error" type="warning">{{ error }}</UiAlert>
    <template v-else-if="details">
      <UiAlert v-if="details.stale" type="warning">
        无法连接服务器，下面显示面板上次记录的目录：{{ details.warning }}
      </UiAlert>
      <div class="summary">{{ summary(details.databases) }}</div>
      <div v-if="details.databases.length" class="list">
        <div v-for="db in details.databases" :key="db.id" class="row-item">
          <span class="name">{{ db.name }}</span>
          <span class="hint">{{ db.charset || charsetFor(server) }}</span>
          <span class="hint">{{ size(db.size_bytes) }}</span>
          <UiButton size="mini" type="text" @click="openBackups(db)">备份/恢复</UiButton>
          <UiButton
            v-if="manageable"
            size="mini"
            type="text"
            status="danger"
            @click="openDelete(db)"
          >
            删除
          </UiButton>
        </div>
      </div>
      <div v-else class="empty">服务器上还没有业务数据库。</div>
    </template>
  </div>

  <UiModal :visible="createOpen" title="创建数据库" :width="500" :footer="false" @cancel="createOpen = false">
    <div class="form">
      <div class="target">
        字符集 {{ charsetFor(server) }}
        <span class="hint">MariaDB 使用 utf8mb4，PostgreSQL 使用 UTF8。</span>
      </div>
      <UiInput v-model="newName" placeholder="数据库名" autocomplete="off" />
      <UiInput v-model="newConfirm" placeholder="再次输入数据库名" autocomplete="off" />
      <UiAlert type="info">
        创建会直接提交给数据库服务器，不经过 AI 审批；请输入两次名称确认。
      </UiAlert>
    </div>
    <div class="actions">
      <UiButton @click="createOpen = false">取消</UiButton>
      <UiButton type="primary" :loading="creating" :disabled="!createValid" @click="saveCreate">
        创建数据库
      </UiButton>
    </div>
  </UiModal>

  <UiModal
    :visible="deleteOpen"
    title="删除数据库"
    :width="500"
    :footer="false"
    @cancel="deleteOpen = false"
  >
    <div v-if="deleteTarget" class="form">
      <UiAlert type="warning">
        将先生成安全备份 <strong>pre-drop-[UTC 时间戳].sql</strong>，备份成功后才永久删除数据库
        <strong>{{ deleteTarget.name }}</strong> 及其中全部数据，不能撤销。
      </UiAlert>
      <span class="hint">
        备份任务失败、超时、取消或文件为空时会拒绝删除；安全备份保留 7 天。
      </span>
      <UiInput v-model="deleteConfirm" :placeholder="deleteTarget.name" autocomplete="off" />
      <span class="hint">输入数据库名确认删除；面板会等待安全备份任务完成。</span>
    </div>
    <div class="actions">
      <UiButton @click="deleteOpen = false">取消</UiButton>
      <UiButton
        type="primary"
        status="danger"
        :loading="deleting"
        :disabled="!deleteValid"
        @click="saveDelete"
      >
        删除数据库
      </UiButton>
    </div>
  </UiModal>

  <ServerDatabaseBackups
    v-if="backupTarget"
    :server="server"
    :database="backupTarget"
    @close="backupTarget = null"
  />
</template>

<style scoped>
.panel-tools,
.row,
.actions,
.row-item,
.target {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.panel-tools {
  justify-content: space-between;
  margin-bottom: var(--sp-8);
}

.summary {
  margin-bottom: var(--sp-8);
}

.list {
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
}

.row-item {
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.row-item:last-child {
  border-bottom: none;
}

.name {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.hint,
.empty {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.empty {
  padding: var(--sp-12) 0;
}

.form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}
</style>
