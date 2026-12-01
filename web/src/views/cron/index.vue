<script setup lang="ts">
// 计划任务: one row per task, a type-aware form, run-now, and the history of
// what ran. The list uses ListPage so the page keeps the panel's header/table
// rhythm; the dialog is split into common fields and per-type params.

import { onMounted, ref } from 'vue'
import {
  ListPage,
  UiButton,
  UiModal,
  UiSwitch,
  UiTag,
  UiTypedConfirm,
  toast,
} from '../../components/ui'
import {
  deleteTask,
  describeCronError,
  listTasks,
  runTask,
  toggleTask,
  type CronBackends,
  type CronJob,
  type CronPresets,
  type CronTask,
} from '../../api/cron'
import {
  columns,
  durationText,
  nextWhen,
  statusColor,
  statusText,
  taskSummary,
  typeLabel,
  typeTone,
  when,
} from './format'
import CronTaskModal from './CronTaskModal.vue'
import CronHistoryModal from './CronHistoryModal.vue'
import RootGateModal from './RootGateModal.vue'

const tasks = ref<CronTask[]>([])
const backends = ref<CronBackends>({ internal: true, system: false })
const presets = ref<CronPresets>({ web_root: '', logs: '', backups: '', database_backups: '' })
const error = ref('')
const loading = ref(true)
const busy = ref('')

const editing = ref(false)
const editingTask = ref<Partial<CronTask> | null>(null)
const historyTask = ref<CronTask | null>(null)
const moreTask = ref<CronTask | null>(null)
const removeTarget = ref<CronTask | null>(null)
const removeOpen = ref(false)
const removeError = ref('')
const removeBusy = ref(false)

// A root run, and re-enabling a disabled root task, are separate destructive
// acts: each needs its own approval and its own typed name, even though the
// schedule was approved when the task was saved.
const rootGate = ref<{ task: CronTask; action: 'save' | 'run' } | null>(null)

async function refresh() {
  try {
    const res = await listTasks()
    tasks.value = res.tasks
    backends.value = res.backends
    presets.value = res.presets ?? presets.value
    error.value = ''
  } catch (e) {
    error.value = describeCronError(e)
  } finally {
    loading.value = false
  }
}

function startCreate() {
  editingTask.value = null
  editing.value = true
}

function startEdit(task: CronTask) {
  editingTask.value = task
  editing.value = true
}

async function onSaved() {
  await refresh()
}

async function toggle(task: CronTask, enabled: boolean) {
  if (enabled && task.run_as === 'root') {
    rootGate.value = { task, action: 'save' }
    return
  }
  await doToggle(task, enabled)
}

async function doToggle(
  task: CronTask,
  enabled: boolean,
  gate?: { confirm: string; approval: string },
) {
  busy.value = task.id
  try {
    await toggleTask(task.id, enabled, gate)
    await refresh()
  } catch (e) {
    error.value = describeCronError(e)
  } finally {
    busy.value = ''
  }
}

function openMore(task: CronTask) {
  moreTask.value = task
}

function editFromMore() {
  const task = moreTask.value
  moreTask.value = null
  if (task) startEdit(task)
}

function askRemove(task: CronTask) {
  moreTask.value = null
  removeTarget.value = task
  removeError.value = ''
  removeOpen.value = true
}

async function remove(typed: string) {
  const task = removeTarget.value
  if (!task || typed !== (task.name || task.id)) return
  removeBusy.value = true
  removeError.value = ''
  try {
    await deleteTask(task.id)
    removeOpen.value = false
    removeTarget.value = null
    await refresh()
    toast.success('已删除')
  } catch (e) {
    removeError.value = describeCronError(e)
  } finally {
    removeBusy.value = false
  }
}

async function runNow(task: CronTask) {
  if (task.run_as === 'root') {
    rootGate.value = { task, action: 'run' }
    return
  }
  await doRun(task)
}

async function doRun(task: CronTask, gate?: { confirm: string; approval: string }) {
  busy.value = task.id
  try {
    const job: CronJob = await runTask(task.id, gate)
    toast.success(`已提交 ${job.id}`)
    await refresh()
  } catch (e) {
    error.value = describeCronError(e)
  } finally {
    busy.value = ''
  }
}

async function onRootConfirmed(gate: { confirm: string; approval: string }, task: CronTask) {
  const action = rootGate.value?.action
  rootGate.value = null
  if (action === 'run') await doRun(task, gate)
  else await doToggle(task, true, gate)
}

function closeRootGate(visible: boolean) {
  if (!visible) rootGate.value = null
}

onMounted(refresh)
</script>

<template>
  <ListPage
    title="计划任务"
    description="Shell、目录备份、URL 检查与日志清理；内置调度不依赖 crond。表达式为五段标准 cron。"
    :columns="columns"
    :data="tasks"
    :loading="loading"
    :error="error"
    row-key="id"
    :scroll-x="1116"
  >
    <template #toolbar>
      <UiButton type="primary" @click="startCreate">新建任务</UiButton>
    </template>

    <template #name="{ record }">
      <div class="task">
        <strong>{{ record.name || record.id }}</strong>
        <code class="cmd" :title="taskSummary(record)">{{ taskSummary(record) }}</code>
      </div>
    </template>

    <template #type="{ record }">
      <UiTag size="small" :color="typeTone(record.type)">
        {{ typeLabel(record.type) }}
      </UiTag>
      <UiTag v-if="record.run_as === 'root'" size="small" color="red">root</UiTag>
    </template>

    <template #expr="{ record }">
      <code>{{ record.expr }}</code>
    </template>

    <template #last="{ record }">
      <div class="result">
        <UiTag v-if="record.last_status" size="small" :color="statusColor(record.last_status)">
          {{ statusText[record.last_status] ?? record.last_status }}
        </UiTag>
        <span v-else>—</span>
        <span v-if="record.last_duration_ms" class="duration">{{ durationText(record.last_duration_ms) }}</span>
        <span v-if="record.last_error" class="error-text" :title="record.last_error">{{ record.last_error }}</span>
      </div>
    </template>

    <template #next="{ record }">
      <span :title="record.next_run ? when(record.next_run) : undefined">
        {{ record.enabled ? nextWhen(record.next_run) : '已停用' }}
      </span>
    </template>

    <template #enabled="{ record }">
      <UiSwitch
        :model-value="record.enabled"
        :loading="busy === record.id"
        size="small"
        @change="(v: boolean) => toggle(record, v)"
      />
    </template>

    <template #actions="{ record }">
      <div class="actions">
        <UiButton size="mini" :loading="busy === record.id" @click="runNow(record)">运行一次</UiButton>
        <UiButton size="mini" @click="historyTask = record">历史</UiButton>
        <UiButton size="mini" @click="openMore(record)">更多</UiButton>
      </div>
    </template>
  </ListPage>

  <CronTaskModal
    v-model:visible="editing"
    :task="editingTask"
    :backends="backends"
    :presets="presets"
    @saved="onSaved"
  />

  <CronHistoryModal :task="historyTask" @close="historyTask = null" />

  <UiModal
    :visible="!!moreTask"
    :title="moreTask ? `任务操作 · ${moreTask.name || moreTask.id}` : '任务操作'"
    :width="520"
    :footer="false"
    @cancel="moreTask = null"
  >
    <div v-if="moreTask" class="task-sheet">
      <p class="hint">
        编辑会修改当前调度和任务参数；删除后计划不再触发，已有运行历史会保留。
      </p>
      <UiButton long @click="editFromMore">编辑任务</UiButton>
      <UiButton long status="danger" @click="askRemove(moreTask)">删除任务</UiButton>
    </div>
  </UiModal>

  <UiTypedConfirm
    v-model:visible="removeOpen"
    title="删除计划任务"
    :expected="removeTarget?.name || removeTarget?.id || ''"
    :description="`删除后 ${removeTarget?.name || removeTarget?.id || '该任务'} 不再按计划触发；正在运行的一次不会被中断，历史记录仍保留。`"
    confirm-label="删除任务"
    :busy="removeBusy"
    :error="removeError"
    danger
    @confirm="remove"
  />

  <RootGateModal
    :visible="!!rootGate"
    :task="rootGate?.task ?? null"
    :action="rootGate?.action ?? 'run'"
    @update:visible="closeRootGate"
    @confirmed="onRootConfirmed"
  />
</template>

<style scoped>
.task {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.cmd {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.result {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.duration {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error-text {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.root-form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.root-form p {
  margin: 0;
}

.task-sheet {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}
</style>
