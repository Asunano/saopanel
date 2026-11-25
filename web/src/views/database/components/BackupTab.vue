<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'
import {
  approveDatabaseClone,
  approveDatabaseRestore,
  cloneDatabaseBackup,
  createDatabaseBackup,
  DatabaseError,
  deleteDatabaseBackup,
  listDatabaseBackups,
  restoreDatabaseBackup,
  type DatabaseBackup,
  type DatabaseSource,
} from '../../../api/database'
import BackupImportDialog from './BackupImportDialog.vue'

const props = defineProps<{ source: DatabaseSource }>()

const backups = ref<DatabaseBackup[]>([])
const loading = ref(true)
const busy = ref('')
const error = ref('')
const selected = ref<DatabaseBackup | null>(null)
const confirm = ref('')
const importDialog = ref<InstanceType<typeof BackupImportDialog> | null>(null)
const cloneItem = ref<DatabaseBackup | null>(null)
const cloneTarget = ref('')
const cloneConfirm = ref('')
const deleteItem = ref<DatabaseBackup | null>(null)
const deleteConfirm = ref('')

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const res = await listDatabaseBackups(props.source.id)
    backups.value = res.backups
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
}

async function create(kind: string) {
  if (!props.source.management_enabled) return
  busy.value = kind
  error.value = ''
  try {
    await createDatabaseBackup(props.source.id, kind)
    toast.success('备份任务已提交，稍后刷新列表')
    await refresh()
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

function restore(b: DatabaseBackup) {
  selected.value = b
  confirm.value = ''
}

function openClone(b: DatabaseBackup) {
  cloneItem.value = b
  cloneTarget.value = ''
  cloneConfirm.value = ''
}

async function doClone() {
  const b = cloneItem.value
  const target = cloneTarget.value.trim()
  if (!b || !target || cloneConfirm.value.trim() !== target) return
  busy.value = 'clone'
  error.value = ''
  try {
    const nonce = await approveDatabaseClone(props.source.id, b.name, target, cloneConfirm.value.trim())
    await cloneDatabaseBackup(props.source.id, b.name, target, nonce)
    toast.success(`克隆任务已提交到 ${target}`)
    cloneItem.value = null
    await refresh()
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

function openDelete(b: DatabaseBackup) {
  deleteItem.value = b
  deleteConfirm.value = ''
}

async function doDelete() {
  const b = deleteItem.value
  if (!b || deleteConfirm.value.trim() !== b.name) return
  busy.value = 'delete'
  error.value = ''
  try {
    await deleteDatabaseBackup(props.source.id, b.name, deleteConfirm.value.trim())
    toast.success('备份已删除')
    deleteItem.value = null
    await refresh()
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

async function doRestore() {
  const b = selected.value
  if (!b || confirm.value.trim() !== b.name) return
  busy.value = 'restore'
  error.value = ''
  try {
    const nonce = await approveDatabaseRestore(props.source.id, b.name, confirm.value.trim())
    await restoreDatabaseBackup(props.source.id, b.name, nonce)
    toast.success('恢复任务已提交')
    selected.value = null
    await refresh()
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

onMounted(refresh)
</script>

<template>
  <div class="backups">
    <UiAlert v-if="!source.management_enabled" type="warning">
      管理未开启。开启管理后才能创建备份或恢复。
    </UiAlert>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiAlert type="info">
      备份写入独立目录，最多保留 7 份；先写临时文件再替换。恢复会先做安全 dump，失败时尝试还原。
    </UiAlert>

    <UiCard :bordered="false" title="数据库备份">
      <div class="tools">
        <UiButton type="primary" :disabled="!source.management_enabled" :loading="busy === 'backup'" @click="create('backup')">
          创建备份
        </UiButton>
        <UiButton :disabled="!source.management_enabled" :loading="busy === 'dump'" @click="create('dump')">
          SQL dump
        </UiButton>
        <UiButton :disabled="!source.management_enabled" :loading="busy === 'export'" @click="create('export')">
          导出
        </UiButton>
        <UiButton
          v-if="source.engine !== 'sqlite'"
          :disabled="!source.management_enabled"
          @click="importDialog?.open()"
        >
          导入 SQL
        </UiButton>
        <UiButton :loading="loading" @click="refresh">刷新</UiButton>
      </div>

      <div v-if="!loading && !backups.length" class="empty">暂无备份</div>
      <div v-else class="list">
        <div v-for="b in backups" :key="b.name" class="item">
          <div class="main">
            <strong>{{ b.name }}</strong>
            <span class="meta">{{ b.kind }} · {{ b.size }} bytes · {{ b.created_at }}</span>
          </div>
          <UiTag size="small">{{ b.kind }}</UiTag>
          <UiButton size="small" :disabled="!source.management_enabled" @click="restore(b)">
            恢复
          </UiButton>
          <UiButton
            v-if="source.engine !== 'sqlite'"
            size="small"
            :disabled="!source.management_enabled"
            @click="openClone(b)"
          >
            克隆
          </UiButton>
          <UiButton
            size="small"
            status="danger"
            :disabled="!source.management_enabled"
            @click="openDelete(b)"
          >
            删除
          </UiButton>
        </div>
      </div>
    </UiCard>

    <UiAlert v-if="source.engine === 'sqlite'" type="info">
      SQLite 暂不支持导入；请使用备份列表里的“恢复”。
    </UiAlert>

    <UiModal
      :visible="Boolean(selected)"
      title="恢复数据库备份"
      :width="520"
      :footer="false"
      @cancel="selected = null"
    >
      <UiAlert type="warning">
        恢复会覆盖目标数据库。请逐字输入备份文件名；服务端会先创建审批，再提交恢复任务。
      </UiAlert>
      <p class="target">{{ selected?.name }}</p>
      <UiInput v-model="confirm" :placeholder="selected?.name" autocomplete="off" />
      <div class="actions">
        <UiButton @click="selected = null">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy === 'restore'"
          :disabled="confirm.trim() !== selected?.name"
          @click="doRestore"
        >
          审批并恢复
        </UiButton>
      </div>
    </UiModal>

    <UiModal
      :visible="Boolean(cloneItem)"
      title="克隆数据库备份"
      :width="520"
      :footer="false"
      @cancel="cloneItem = null"
    >
      <UiAlert type="warning">
        克隆会新建目标数据库并导入该备份；失败时任务会删除新建的目标库。源库不会被修改。
      </UiAlert>
      <p class="target">备份：{{ cloneItem?.name }}</p>
      <UiInput v-model="cloneTarget" placeholder="新数据库名" autocomplete="off" />
      <p class="hint">再次输入新数据库名确认。</p>
      <UiInput v-model="cloneConfirm" :placeholder="cloneTarget" autocomplete="off" />
      <div class="actions">
        <UiButton @click="cloneItem = null">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy === 'clone'"
          :disabled="!cloneTarget.trim() || cloneConfirm.trim() !== cloneTarget.trim()"
          @click="doClone"
        >审批并克隆</UiButton>
      </div>
    </UiModal>

    <UiModal
      :visible="Boolean(deleteItem)"
      title="删除数据库备份"
      :width="480"
      :footer="false"
      @cancel="deleteItem = null"
    >
      <UiAlert type="warning">只删除面板保留的备份文件，不删除目标数据库。输入备份文件名确认。</UiAlert>
      <p class="target">{{ deleteItem?.name }}</p>
      <UiInput v-model="deleteConfirm" :placeholder="deleteItem?.name" autocomplete="off" />
      <div class="actions">
        <UiButton @click="deleteItem = null">取消</UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="busy === 'delete'"
          :disabled="deleteConfirm.trim() !== deleteItem?.name"
          @click="doDelete"
        >删除</UiButton>
      </div>
    </UiModal>

    <BackupImportDialog ref="importDialog" :source="source" @done="refresh" />
  </div>
</template>

<style scoped>
.backups {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.tools,
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.item {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.main {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.meta,
.empty {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.empty {
  padding: var(--sp-16) 0;
}

.target {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
