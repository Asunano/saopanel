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
  getDatabaseJob,
  importServerDatabase,
  type DatabaseServer,
  type ManagedDatabase,
} from '../../../api/database'
import { uploadFile } from '../../../api/file'
import { saveTask } from '../../../api/cron'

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
const uploadPercent = ref(0)
const importJobId = ref('')
const importProgress = ref(0)
const importStatus = ref('')
const scheduleOpen = ref(false)
const scheduleExpr = ref('0 3 * * *')
const scheduleKeep = ref(7)
const scheduling = ref(false)
let importTimer: number | undefined

const importValid = computed(
  () => !!importFile.value && importConfirm.value.trim() === props.database.name,
)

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
  importFile.value = null
  importConfirm.value = ''
  uploadPercent.value = 0
  importOpen.value = true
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
  if (!file || !importValid.value) return
  importing.value = true
  uploadPercent.value = 0
  try {
    const dir = await databaseImportDir()
    const path = importPath(dir, file)
    const uploaded = await uploadFile(path, file, (percent) => {
      uploadPercent.value = percent
    })
    const out = await importServerDatabase(
      props.database.id,
      uploaded.path,
      importConfirm.value.trim(),
    )
    importJobId.value = out.job_id
    importProgress.value = 0
    importStatus.value = 'queued'
    importOpen.value = false
    toast.success(`导入任务已提交：${out.job_id}`)
    emit('changed')
    pollImport()
  } catch (e) {
    reportError(e)
  } finally {
    importing.value = false
  }
}

// pollImport follows the queued database_import job. A terminal status stops the
// timer and refreshes the catalogue; a failure keeps its message visible.
function pollImport() {
  stopImportPoll()
  importTimer = window.setInterval(async () => {
    if (!importJobId.value) return stopImportPoll()
    try {
      const job = await getDatabaseJob(importJobId.value)
      importProgress.value = job.progress
      importStatus.value = job.status
      if (['succeeded', 'failed', 'canceled', 'timeout'].includes(job.status)) {
        stopImportPoll()
        emit('changed')
        if (job.status === 'succeeded') toast.success('数据库导入完成')
        else toast.error(`数据库导入结束：${job.status}${job.message ? ` · ${job.message}` : ''}`)
      }
    } catch {
      stopImportPoll()
    }
  }, 1200)
}

function stopImportPoll() {
  if (importTimer !== undefined) {
    window.clearInterval(importTimer)
    importTimer = undefined
  }
}

function openSchedule() {
  scheduleExpr.value = '0 3 * * *'
  scheduleKeep.value = 7
  scheduleOpen.value = true
}

async function submitSchedule() {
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

onBeforeUnmount(stopImportPoll)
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
      :footer="false"
      @cancel="importOpen = false"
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
          <span class="hint">上传 {{ uploadPercent }}%</span>
        </div>
        <UiInput v-model="importConfirm" :placeholder="database.name" autocomplete="off" />
        <span class="hint">输入数据库名确认导入。文件先上传到节点的导入目录，再由任务删除。</span>
      </div>
      <div class="modal-actions">
        <UiButton :disabled="importing" @click="importOpen = false">取消</UiButton>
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
    </UiModal>

    <UiModal
      :visible="scheduleOpen"
      title="定时备份数据库"
      :width="540"
      :footer="false"
      @cancel="scheduleOpen = false"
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
      <div class="modal-actions">
        <UiButton :disabled="scheduling" @click="scheduleOpen = false">取消</UiButton>
        <UiButton type="primary" :loading="scheduling" @click="submitSchedule">创建任务</UiButton>
      </div>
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
