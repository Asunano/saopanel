<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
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
  approveDatabaseImport,
  approveDatabaseRestore,
  createDatabaseBackup,
  DatabaseError,
  importDatabaseFile,
  listDatabaseBackups,
  restoreDatabaseBackup,
  type DatabaseBackup,
  type DatabaseSource,
} from '../../../api/database'

const props = defineProps<{ source: DatabaseSource }>()

const backups = ref<DatabaseBackup[]>([])
const loading = ref(true)
const busy = ref('')
const error = ref('')
const selected = ref<DatabaseBackup | null>(null)
const confirm = ref('')
const showImport = ref(false)
const importFile = ref<File | null>(null)
const importConfirm = ref('')
const importInput = ref<HTMLInputElement | null>(null)

const target = computed(() => props.source.database || '')
const canImport = computed(
  () => Boolean(importFile.value) && Boolean(target.value) && importConfirm.value.trim() === target.value,
)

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

function openImport() {
  if (!target.value) {
    error.value = 'database_import_invalid: 注册信息里没有目标数据库名'
    return
  }
  importFile.value = null
  importConfirm.value = ''
  showImport.value = true
}

function onImportFile(event: Event) {
  const input = event.target as HTMLInputElement
  importFile.value = input.files?.[0] ?? null
}

function closeImport() {
  showImport.value = false
  if (importInput.value) importInput.value.value = ''
  importFile.value = null
  importConfirm.value = ''
}

async function doImport() {
  const file = importFile.value
  const db = target.value
  if (!file || !db || !canImport.value) return
  busy.value = 'import'
  error.value = ''
  try {
    const nonce = await approveDatabaseImport(props.source.id, file.name, db)
    await importDatabaseFile(props.source.id, file, nonce)
    toast.success('导入任务已提交，失败时会尝试恢复导入前的数据')
    closeImport()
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
          :loading="busy === 'import'"
          @click="openImport"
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
      :visible="showImport"
      title="导入 SQL 文件"
      :width="560"
      :footer="false"
      @cancel="closeImport"
    >
      <UiAlert type="warning">
        导入会覆盖目标数据库中的同名对象。服务端先做安全 dump，失败时尝试还原；导入文件在任务结束后删除。
      </UiAlert>
      <p class="target">目标数据库：{{ target || '—' }}</p>
      <input
        ref="importInput"
        class="file"
        type="file"
        accept=".sql"
        @change="onImportFile"
      />
      <p class="hint">先选择 .sql 文件，再逐字输入目标数据库名确认。</p>
      <UiInput v-model="importConfirm" :placeholder="target" autocomplete="off" />
      <div class="actions">
        <UiButton @click="closeImport">取消</UiButton>
        <UiButton type="primary" :loading="busy === 'import'" :disabled="!canImport" @click="doImport">
          审批并导入
        </UiButton>
      </div>
    </UiModal>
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

.file {
  display: block;
  margin: var(--sp-8) 0;
  color: var(--color-text-2);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
