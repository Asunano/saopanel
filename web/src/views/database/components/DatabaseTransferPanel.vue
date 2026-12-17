<script setup lang="ts">
// P9-2 M-4: the export/import/schedule controls of one database. This file is
// the destructive transfer flow (uploaded SQL, queued import, scheduled task)
// kept out of ServerBackupList so both stay inside the file budget.
//
// Import is two steps: the browser streams the file into the agent's import
// directory through the normal file transport, then queues the destructive
// apply with the database name as the typed confirmation. Progress is shown for
// both the upload and the queued job.
import { computed, onBeforeUnmount, ref } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiProgress,
  reportError,
  toast,
} from '../../../components/ui'
import {
  databaseImportDir,
  exportServerDatabase,
  importServerDatabase,
  type DatabaseServer,
  type ManagedDatabase,
} from '../../../api/database'
import { uploadFile } from '../../../api/file'
import { saveTask } from '../../../api/cron'
import { useDatabaseImportJob } from './databaseImportJob'

const props = defineProps<{
  server: DatabaseServer
  database: ManagedDatabase
  canWrite: boolean
}>()
const emit = defineEmits<{ changed: [] }>()

const exporting = ref(false)
const importOpen = ref(false)
const importFile = ref<File | null>(null)
const importConfirm = ref('')
const importing = ref(false)
const uploading = ref(false)
const uploadPercent = ref(0)
let uploadController: AbortController | null = null
let disposed = false
const {
  jobId: importJobId,
  progress: importProgress,
  status: importStatus,
  poll: pollImport,
} = useDatabaseImportJob(() => emit('changed'))
const scheduleOpen = ref(false)
const scheduleExpr = ref('0 3 * * *')
const scheduleKeep = ref(7)
const scheduling = ref(false)

const importValid = computed(() => !!importFile.value && importConfirm.value.trim() === props.database.name)

async function exportSql() {
  if (!props.canWrite) return
  exporting.value = true
  try {
    const out = await exportServerDatabase(props.database.id)
    toast.success(`导出任务已提交：${out.job_id}；完成后可下载 ${out.backup_id}`)
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    exporting.value = false
  }
}

function openImport() {
  if (importing.value) return
  importFile.value = null
  importConfirm.value = ''
  uploadPercent.value = 0
  importOpen.value = true
}

function closeImport() {
  if (importing.value) return
  importOpen.value = false
}

// Aborting the upload tells uploadFile to cancel the agent's staged session;
// the worker never leaves a half-uploaded SQL file behind.
function abortUpload() {
  uploadController?.abort()
}

function pickImportFile(event: Event) {
  const input = event.target as HTMLInputElement
  importFile.value = input.files?.[0] ?? null
}

// importPath builds one unique name inside the agent's import directory. The
// original name is only a hint: the agent reads the content, and a path
// separator in it would be refused before the upload.
function importPath(dir: string, file: File): string {
  const base = file.name.replace(/[^A-Za-z0-9._-]+/g, '-').slice(-80) || 'upload.sql'
  const token = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
  return `${dir}/${token}-${base}`
}

async function submitImport() {
  const file = importFile.value
  if (!file || !importValid.value || importing.value) return
  // Pin the target before any await: a props change during the upload must
  // not send the uploaded file to another database than the typed one.
  const target = props.database
  const confirmName = target.name
  const controller = new AbortController()
  uploadController = controller
  importing.value = true
  uploading.value = true
  uploadPercent.value = 0
  try {
    const dir = await databaseImportDir()
    if (controller.signal.aborted || disposed) return
    const path = importPath(dir, file)
    const uploaded = await uploadFile(
      path,
      file,
      (percent) => {
        uploadPercent.value = percent
      },
      controller.signal,
    )
    uploading.value = false
    if (uploadController === controller) uploadController = null
    if (disposed) return
    const out = await importServerDatabase(target.id, uploaded.path, confirmName)
    importJobId.value = out.job_id
    importProgress.value = 0
    importStatus.value = 'queued'
    importOpen.value = false
    toast.success(`导入任务已提交：${out.job_id}`)
    emit('changed')
    pollImport()
  } catch (e) {
    if (controller.signal.aborted) {
      toast.info('已取消上传')
      return
    }
    reportError(e)
  } finally {
    if (uploadController === controller) uploadController = null
    uploading.value = false
    importing.value = false
  }
}

function openSchedule() {
  scheduleExpr.value = '0 3 * * *'
  scheduleKeep.value = 7
  scheduleOpen.value = true
}

function closeSchedule() {
  if (scheduling.value) return
  scheduleOpen.value = false
}

async function submitSchedule() {
  if (scheduling.value) return
  scheduling.value = true
  try {
    await saveTask({
      name: `${props.database.name} 定时备份`,
      expr: scheduleExpr.value,
      type: 'database_backup',
      params: {
        server_id: props.server.id,
        database_id: props.database.id,
        keep: Number(scheduleKeep.value) || 7,
      },
      run_as: 'saopanel',
      backend: 'internal',
      overlap: 'skip',
      timeout_sec: 1800,
      enabled: true,
    })
    toast.success('定时备份任务已创建')
    scheduleOpen.value = false
  } catch (e) {
    reportError(e)
  } finally {
    scheduling.value = false
  }
}

onBeforeUnmount(() => {
  // Leaving the database page mid-upload must not keep a hidden transfer
  // alive; abort it so the agent deletes the staged session.
  disposed = true
  uploadController?.abort()
  uploadController = null
})
</script>

<template>
  <div class="transfer">
    <div class="actions">
      <UiButton :loading="exporting" :disabled="!canWrite" @click="exportSql">导出 SQL</UiButton>
      <UiButton :disabled="!canWrite" @click="openImport">从文件导入</UiButton>
      <UiButton :disabled="!canWrite" @click="openSchedule">定时备份</UiButton>
    </div>
    <div v-if="importJobId" class="state">
      <!-- Arco's percent is a 0–1 ratio; the job progress is 0–100. -->
      <UiProgress :percent="Math.min(1, Math.max(0, importProgress / 100))" size="small" />
      <span class="hint">
        导入 {{ importJobId }} · {{ importStatus || 'queued' }} · {{ importProgress }}%
      </span>
    </div>

    <UiModal
      :visible="importOpen"
      title="从文件导入数据库"
      :width="580"
      :busy="importing"
      @cancel="closeImport"
    >
      <div class="form">
        <UiAlert type="warning">
          导入会把文件内容应用到数据库 <strong>{{ database.name }}</strong>，覆盖同名对象；
          任务会先做安全 dump，失败时尝试回滚，但仍建议先导出当前数据。
        </UiAlert>
        <label class="field">
          <span>SQL 文件（.sql 或 .sql.gz）</span>
          <input type="file" accept=".sql,.gz,application/gzip,text/plain" @change="pickImportFile" />
        </label>
        <div v-if="importing" class="state">
          <!-- Arco's percent is a 0–1 ratio; uploadPercent is 0–100. -->
          <UiProgress :percent="Math.min(1, Math.max(0, uploadPercent / 100))" size="small" />
          <span class="hint">{{ uploading ? `上传 ${uploadPercent}%` : '上传完成，正在提交导入任务…' }}</span>
        </div>
        <UiInput v-model="importConfirm" :placeholder="database.name" autocomplete="off" :disabled="importing" />
        <span class="hint">
          输入数据库名确认导入。文件先上传到节点的导入目录，再由任务删除。
          上传期间不能关闭弹窗；需要停止时请点击“中止上传”。
        </span>
      </div>
      <template #footer>
        <div class="modal-actions">
          <UiButton v-if="uploading" status="danger" @click="abortUpload">中止上传</UiButton>
          <UiButton :disabled="importing" @click="closeImport">取消</UiButton>
          <UiButton
            type="primary"
            status="danger"
            :loading="importing"
            :disabled="!importValid || importing"
            @click="submitImport"
          >
            上传并导入
          </UiButton>
        </div>
      </template>
    </UiModal>

    <UiModal
      :visible="scheduleOpen"
      title="定时备份数据库"
      :width="540"
      :busy="scheduling"
      @cancel="closeSchedule"
    >
      <div class="form">
        <UiAlert type="info">
          任务由节点内置调度执行，每次创建一份 catalogued SQL 转储；保留策略只清理本任务创建的归档。
        </UiAlert>
        <label class="field">
          <span>Cron 表达式</span>
          <UiInput v-model="scheduleExpr" placeholder="0 3 * * *" />
        </label>
        <label class="field">
          <span>保留份数</span>
          <UiInput
            :model-value="scheduleKeep"
            type="number"
            :input-attrs="{ min: 1, max: 30 }"
            @update:model-value="(v: string) => (scheduleKeep = Number(v) || 0)"
          />
        </label>
        <p class="hint">数据库 {{ database.name }} · 服务器 {{ server.id }}</p>
      </div>
      <template #footer>
        <div class="modal-actions">
          <UiButton :disabled="scheduling" @click="closeSchedule">取消</UiButton>
          <UiButton type="primary" :loading="scheduling" :disabled="scheduling" @click="submitSchedule">创建任务</UiButton>
        </div>
      </template>
    </UiModal>
  </div>
</template>

<style scoped>
.transfer,
.form,
.state {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.transfer {
  min-width: 0;
}

.actions,
.modal-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.modal-actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}
</style>
