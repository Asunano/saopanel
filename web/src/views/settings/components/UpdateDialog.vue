<script setup lang="ts">
// Panel update entry. The server only checks a signed feed; it never installs.
// This dialog shows the cached/checked result and copies the upgrade command so
// the operator keeps control of the host.
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { applyUpdate, checkUpdate, getUpdateSettings, type UpdateStatus } from '../../../api/settings'
import { listInstallTasks, type InstallTask } from '../../../api/tasks'
import {
  UiAlert,
  UiButton,
  UiModal,
  UiSpin,
  UiTag,
  statusColor,
  toast,
} from '../../../components/ui'
import UpdateProgress from './UpdateProgress.vue'
import { readableUpdateStatus, updateMessageOf } from './updateDialogModel'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'checked', status: UpdateStatus): void
}>()

const router = useRouter()
const status = ref<UpdateStatus | null>(null)
const loading = ref(false)
const checking = ref(false)
const applying = ref(false)
const started = ref(false)
const activeTask = ref('')
const taskVersion = ref('')
const taskFrom = ref('')
const doneTask = ref<InstallTask | null>(null)
const error = ref('')

const available = computed(() => !!status.value?.available)
const notes = computed(() => status.value?.notes?.trim() ?? '')
const command = computed(() => status.value?.upgrade_command || 'sudo sp update')
const tone = computed(() => {
  if (checking.value || loading.value) return 'neutral'
  if (error.value || status.value?.error) return 'danger'
  return available.value ? 'warning' : 'success'
})
const stateText = computed(() => {
  if (checking.value || loading.value) return '检查中'
  if (error.value || status.value?.error) return '检查失败'
  return available.value ? '可更新' : '已是最新'
})
const checkedAt = computed(() => {
  const raw = status.value?.checked_at
  if (!raw) return '尚未检查'
  const date = new Date(raw)
  return Number.isNaN(date.getTime()) ? raw : date.toLocaleString()
})

const remoteError = computed(() => readableUpdateStatus(status.value?.error || ''))

async function load() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    status.value = await getUpdateSettings()
    emit('checked', status.value)
    // A first visit has no cached check yet; run one so the entry is useful.
    if (!status.value.checked_at) await runCheck()
  } catch (e) {
    error.value = updateMessageOf(e)
  } finally {
    loading.value = false
  }
}

function notifyCheck(next: UpdateStatus) {
  if (next.available) toast.success(`发现新版本 ${next.latest}`)
  else if (next.error) toast.error('检查完成，但发布源返回错误')
  else toast.success('已是最新版本')
}

async function runCheck() {
  if (checking.value) return
  checking.value = true
  error.value = ''
  try {
    status.value = await checkUpdate()
    emit('checked', status.value)
    notifyCheck(status.value)
  } catch (e) {
    const message = updateMessageOf(e)
    if (!status.value) error.value = message
    toast.error(message)
  } finally {
    checking.value = false
  }
}

async function copyCommand() {
  try {
    await navigator.clipboard.writeText(command.value)
    toast.success('升级命令已复制')
  } catch {
    toast.error('浏览器拒绝写入剪贴板，请手动选择命令')
  }
}

function openRelease() {
  // status.url is the signed feed (versions.json), not a human page.
  window.open('https://github.com/Asunano/saopanel/releases/latest', '_blank', 'noopener')
}

async function installNow() {
  if (!status.value?.latest || applying.value) return
  applying.value = true
  error.value = ''
  try {
    const res = await applyUpdate(status.value.latest)
    taskFrom.value = status.value.current
    taskVersion.value = res.version || status.value.latest
    activeTask.value = res.task_id || ''
    started.value = true
    if (!res.task_id) toast.info('更新已开始，请稍后刷新页面')
    window.dispatchEvent(new Event('saopanel:tasks-refresh'))
  } catch (e) {
    toast.error(updateMessageOf(e))
  } finally {
    applying.value = false
  }
}

function onTaskDone(task: InstallTask) {
  doneTask.value = task
  window.dispatchEvent(new Event('saopanel:tasks-refresh'))
}

function retryUpdate() {
  activeTask.value = ''
  taskFrom.value = ''
  taskVersion.value = ''
  doneTask.value = null
  started.value = false
  error.value = ''
  void runCheck()
}

function runningUpdateTask(tasks: InstallTask[]): InstallTask | null {
  const target = (status.value?.latest || '').replace(/^v/, '')
  return (
    tasks.find((task) => {
      if (task.kind !== 'panel_update') return false
      if (task.status !== 'queued' && task.status !== 'running') return false
      if (task.status === 'running') return true
      return !target || (task.target || '').replace(/^v/, '') === target
    }) ?? null
  )
}

async function restoreRunningTask() {
  if (!props.open || activeTask.value) return
  try {
    const running = runningUpdateTask(await listInstallTasks(10))
    if (!running || !props.open || activeTask.value) return
    activeTask.value = running.id
    taskVersion.value = running.target || status.value?.latest || ''
    taskFrom.value = running.from_version || status.value?.current || ''
    started.value = true
  } catch {
    // Restoring the live view is best-effort; the normal status still renders.
  }
}

function reloadPage() {
  window.location.reload()
}

function goSettings() {
  close()
  void router.push({ path: '/settings', query: { tab: 'update' } })
}

function close() {
  if (checking.value || applying.value) return
  emit('update:open', false)
}

watch(
  () => props.open,
  (open) => {
    if (open) {
      void load().then(() => restoreRunningTask())
      return
    }
    activeTask.value = ''
    taskFrom.value = ''
    taskVersion.value = ''
    doneTask.value = null
    started.value = false
  },
)
</script>

<template>
  <UiModal :visible="open" title="面板更新" :width="960" :footer="false" :busy="checking || applying" @cancel="close">
    <div class="update">
      <div v-if="!activeTask" class="head">
        <div class="current">
          <span class="label">当前版本</span>
          <strong>v{{ status?.current || '—' }}</strong>
        </div>
        <UiTag v-if="status" size="small" :color="statusColor(tone)">{{ stateText }}</UiTag>
      </div>

      <UpdateProgress
        v-if="activeTask"
        :task-id="activeTask"
        :version="taskVersion"
        :from-version="taskFrom"
        @done="onTaskDone"
        @reload="reloadPage"
        @close="close"
        @retry="retryUpdate"
      />
      <template v-else>
        <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
        <!-- The sentence names what is being read, so it stays as the tip of Arco's spin. -->
        <UiSpin v-else-if="loading" tip="正在读取更新状态…" />
        <template v-else-if="status">
        <UiAlert v-if="!status.enabled" type="info" title="自动检查已关闭">
          本次为手动检查；如需每日后台检查，请到「设置 → 更新」打开「自动检查」并保存。
        </UiAlert>
        <UiAlert v-if="remoteError" type="warning" title="发布源检查失败">
          {{ remoteError }}
        </UiAlert>
        <UiAlert v-else-if="available" type="warning" title="发现新版本">
          当前 v{{ status.current }} → 最新 v{{ status.latest }}（{{ status.channel }}）。
        </UiAlert>
        <UiAlert v-else type="success" title="已是最新版本">
          v{{ status.current }} 是 {{ status.channel }} 通道的当前版本。
        </UiAlert>

        <p class="meta">
          检查时间 {{ checkedAt }} · 架构 {{ status.arch }} · 通道 {{ status.channel }}
        </p>

        <pre v-if="notes" class="notes">{{ notes }}</pre>

        <div v-if="available" class="command">
          <code>{{ command }}</code>
          <UiButton size="mini" @click="copyCommand">复制</UiButton>
        </div>

        <div class="actions">
          <UiButton :loading="checking" :disabled="applying || started" @click="runCheck">检查更新</UiButton>
          <UiButton v-if="available && !started" type="primary" :loading="applying" @click="installNow">
            立即更新
          </UiButton>
          <UiButton v-if="started" type="primary" @click="reloadPage">刷新页面</UiButton>
          <UiButton v-if="available && !started" @click="copyCommand">复制命令</UiButton>
          <UiButton v-if="available && !started" @click="openRelease">打开 Release</UiButton>
          <UiButton v-if="!started" @click="goSettings">更新设置</UiButton>
        </div>

        <p class="hint">
          点击「立即更新」会请求本机 root updater 执行签名安装，面板会短暂重启；也可以复制命令手动执行
          <code>sudo sp update</code>。Docker 部署请拉取新镜像。
        </p>
        </template>
        <!-- Same state, reached when no check has ever answered: the tip keeps the sentence. -->
        <UiSpin v-else tip="正在读取更新状态…" />
      </template>
    </div>
  </UiModal>
</template>

<style scoped>
.update {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-12);
}

.current {
  display: flex;
  align-items: baseline;
  gap: var(--sp-8);
}

.label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.current strong {
  font-size: var(--fs-section);
  font-variant-numeric: tabular-nums;
}

.meta {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.notes {
  max-height: var(--size-200);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  color: var(--color-text-2);
  font-family: inherit;
  font-size: var(--fs-hint);
  line-height: 1.6;
  white-space: pre-wrap;
}

.command {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.command code {
  min-width: 0;
  flex: 1;
  overflow: auto;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.hint code {
  font-family: var(--font-mono);
}
</style>
