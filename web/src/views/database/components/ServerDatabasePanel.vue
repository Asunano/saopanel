<script setup lang="ts">
// One server's databases: catalog, create and destructive drop. The parent
// closes this panel before opening a new server, so a load always belongs to
// the server in the props.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  EmptyState,
  RowActions,
  StatusTag,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiTable,
  reportError,
  toast,
  type RowActionItem,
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

const desktopColumns = [
  { title: '数据库', dataIndex: 'name', slotName: 'name', width: 240 },
  { title: '状态', dataIndex: 'state', slotName: 'state', width: 110 },
  { title: '字符集', dataIndex: 'charset', slotName: 'charset', width: 120 },
  { title: '大小', dataIndex: 'size_bytes', slotName: 'size', width: 120 },
  { title: '操作', slotName: 'actions', width: 132, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '数据库', dataIndex: 'name', slotName: 'name', width: 140 },
  { title: '状态', dataIndex: 'state', slotName: 'state', width: 78 },
  { title: '操作', slotName: 'actions', width: 100, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 318 : 720))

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
const databases = computed(() => details.value?.databases ?? [])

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

function rowActions(db: ManagedDatabase): RowActionItem[] {
  return [
    { key: 'backup', label: '备份/恢复' },
    {
      key: 'delete',
      label: '删除数据库',
      danger: true,
      disabled: !manageable.value,
      dividerBefore: true,
    },
  ]
}

function onRowAction(key: string, db: ManagedDatabase) {
  if (key === 'backup') openBackups(db)
  else if (key === 'delete') openDelete(db)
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

function stateLabel(state: string): string {
  if (state === 'ready' || state === 'online' || state === 'running') return '可用'
  if (state === 'stale') return '目录过期'
  return state || '未知'
}

function stateTone(state: string): 'success' | 'warning' | 'neutral' {
  if (state === 'ready' || state === 'online' || state === 'running') return 'success'
  if (state === 'stale') return 'warning'
  return 'neutral'
}

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

function size(bytes: number): string {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GiB`
}

watch(() => props.server.id, load, { immediate: true })
onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))
</script>

<template>
  <div class="panel">
    <UiAlert v-if="!manageable" type="info">该服务器只读或缺少管理凭据，只能查看目录。</UiAlert>
    <Toolbar aria-label="数据库工具栏">
      <template #start>
        <UiButton type="primary" :disabled="!manageable" @click="openCreate">创建数据库</UiButton>
        <UiButton :loading="loading" @click="load">刷新</UiButton>
      </template>
      <template #end>
        <span class="hint">
          字符集 {{ charsetFor(server) }} · {{ databases.length }} 个数据库
        </span>
      </template>
    </Toolbar>

    <UiAlert v-if="details?.stale" type="warning">
      无法连接服务器，下面显示面板上次记录的目录：{{ details.warning }}
    </UiAlert>
    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="databases"
        :loading="loading"
        :pagination="false"
        :bordered="false"
        :scroll="{ x: '100%', minWidth: scrollX }"
        row-key="id"
        stripe
      >
        <template #name="{ record }">
          <strong class="mono">{{ record.name }}</strong>
        </template>
        <template #state="{ record }">
          <StatusTag :tone="stateTone(record.state)" :text="stateLabel(record.state)" dot />
        </template>
        <template #charset="{ record }">{{ record.charset || charsetFor(server) }}</template>
        <template #size="{ record }">{{ size(record.size_bytes) }}</template>
        <template #actions="{ record }">
          <RowActions
            :actions="rowActions(record)"
            :max-visible="1"
            @action="onRowAction($event, record)"
          />
        </template>
        <template #empty>
          <EmptyState
            kind="empty"
            title="服务器上还没有业务数据库"
            reason="当前实例可管理，但目录里没有数据库。"
            next="创建数据库后，可在这里备份/恢复或删除。"
            :cta="manageable ? '创建数据库' : ''"
            @action="openCreate"
          />
        </template>
      </UiTable>
    </div>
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
.panel {
  display: flex;
  flex: 1 1 auto;
  height: 100%;
  flex-direction: column;
  gap: var(--sp-12);
  min-width: 0;
  min-height: 0;
}

.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  overscroll-behavior-x: contain;
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.hint,
.target {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
