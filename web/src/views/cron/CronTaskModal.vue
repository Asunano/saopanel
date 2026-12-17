<script setup lang="ts">
// Create/edit dialog. The common fields live here; each type's questions live
// in TaskParamsFields so adding a type does not grow this file.

import { computed, ref, watch } from 'vue'
import { UiAlert, UiInput, UiModal, UiSelect, UiSwitch, toast } from '../../components/ui'
import {
  describeCronError,
  saveTask,
  type Backend,
  type CronBackends,
  type CronParams,
  type CronPresets,
  type CronTask,
  type TaskType,
} from '../../api/cron'
import TaskParamsFields from './TaskParamsFields.vue'

const props = defineProps<{
  visible: boolean
  task: Partial<CronTask> | null
  backends: CronBackends
  presets: CronPresets
}>()
const emit = defineEmits<{ 'update:visible': [value: boolean]; saved: [] }>()

const open = computed({
  get: () => props.visible,
  set: (value: boolean) => emit('update:visible', value),
})
const form = ref<Partial<CronTask>>({})
const rootConfirm = ref('')
const formError = ref('')
const isEdit = computed(() => !!props.task)
const title = computed(() => (isEdit.value ? '编辑计划任务' : '新建计划任务'))
const paramsModel = computed<CronParams>({
  get: () => form.value.params ?? {},
  set: (value: CronParams) => {
    form.value.params = value
  },
})

function defaults(): Partial<CronTask> {
  return {
    expr: '* * * * *',
    type: 'shell',
    params: {},
    backend: 'internal',
    overlap: 'skip',
    timeout_sec: 300,
    enabled: true,
    run_as: 'saopanel',
  }
}

watch(
  () => [props.visible, props.task] as const,
  ([visible]) => {
    if (!visible) return
    form.value = { ...defaults(), ...(props.task ?? {}) }
    form.value.params = { ...(props.task?.params ?? {}) }
    form.value.type = (props.task?.type ?? 'shell') as TaskType
    if (form.value.type === 'url') form.value.timeout_sec = form.value.timeout_sec || 30
    rootConfirm.value = ''
    formError.value = ''
  },
  { immediate: true },
)

const typeOptions = [
  { label: 'Shell 命令', value: 'shell' },
  { label: '目录备份', value: 'backup' },
  { label: 'URL 检查', value: 'url' },
  { label: '日志清理', value: 'log' },
  { label: '数据库备份', value: 'database_backup' },
]

const backendOptions = computed(() => [
  { label: '内置调度（不依赖 crond）', value: 'internal' },
  {
    label: props.backends.system ? '系统 crond（实验性）' : '系统 crond（未发布）',
    value: 'system',
    disabled: !props.backends.system,
  },
])

function chooseType(value: string | number) {
  const type = String(value) as TaskType
  form.value.type = type
  form.value.params = {}
  if (type === 'url') form.value.timeout_sec = 30
  else if (!form.value.timeout_sec || form.value.timeout_sec < 30 || form.value.timeout_sec === 30) {
    form.value.timeout_sec = 300
  }
}

function chooseBackend(value: string | number) {
  form.value.backend = String(value) as Backend
}

function payload(): Partial<CronTask> {
  const task: Partial<CronTask> = { ...form.value }
  const params: CronParams = { ...(form.value.params ?? {}) }
  task.params = params
  task.timeout_sec = Number(task.timeout_sec) || (task.type === 'url' ? 30 : 300)
  if (task.type === 'url') params.expect_status = Number(params.expect_status) || 200
  if (task.type === 'backup') params.keep = Number(params.keep) || 0
  if (task.type === 'log') params.older_than_days = Number(params.older_than_days) || 0
  if (task.type !== 'shell') task.command = ''
  return task
}

async function submit(): Promise<boolean> {
  formError.value = ''
  const task = payload()
  try {
    if (task.run_as === 'root') {
      if (!task.name) {
        formError.value = 'root 任务必须有名称，名称就是确认词'
        return false
      }
      if (rootConfirm.value.trim() !== task.name.trim()) {
        formError.value = '请按提示输入任务名以确认'
        return false
      }
      await saveTask({ ...task, confirm: rootConfirm.value })
    } else {
      await saveTask(task)
    }
    toast.success('已保存')
    open.value = false
    emit('saved')
    return true
  } catch (error) {
    formError.value = describeCronError(error)
    return false
  }
}
</script>

<template>
  <UiModal v-model:visible="open" :title="title" :width="680" @before-ok="submit">
    <div class="form">
      <label class="field">
        <span>标识</span>
        <UiInput v-model="form.id" :disabled="isEdit" placeholder="nightly-backup" />
      </label>
      <label class="field">
        <span>名称</span>
        <UiInput v-model="form.name" placeholder="夜间备份" />
      </label>

      <div class="field" role="group" aria-labelledby="cron-task-type-label">
        <span id="cron-task-type-label">类型</span>
        <UiSelect :model-value="form.type" :options="typeOptions" aria-label="任务类型" @update:model-value="(v) => chooseType(String(v))" />
      </div>
      <div class="field" role="group" aria-labelledby="cron-task-backend-label">
        <span id="cron-task-backend-label">后端</span>
        <UiSelect :model-value="form.backend" :options="backendOptions" aria-label="调度后端" @update:model-value="(v) => chooseBackend(String(v))" />
      </div>

      <label class="field wide">
        <span>表达式</span>
        <UiInput v-model="form.expr" placeholder="*/5 * * * *" />
        <span class="hint">五段（分 时 日 月 周）或 @daily / @hourly / @weekly / @monthly / @reboot / @every 90m</span>
      </label>

      <label v-if="form.type === 'shell'" class="field wide">
        <span>命令</span>
        <UiInput v-model="form.command" placeholder="/usr/bin/uptime" />
        <span class="hint">不经过 shell：不能使用管道、重定向与通配符。</span>
      </label>

      <div class="wide">
        <TaskParamsFields
          v-model:params="paramsModel"
          :type="form.type ?? 'shell'"
          :presets="presets"
        />
      </div>

      <div class="field" role="group" aria-labelledby="cron-task-run-as-label">
        <span id="cron-task-run-as-label">运行用户</span>
        <UiSelect
          v-model="form.run_as"
          aria-label="运行用户"
          :options="[
            { label: 'saopanel（默认，无 root 权限）', value: 'saopanel' },
            { label: 'root（高危：需确认任务名）', value: 'root' },
          ]"
        />
      </div>
      <div class="field" role="group" aria-labelledby="cron-task-overlap-label">
        <span id="cron-task-overlap-label">并发</span>
        <UiSelect
          v-model="form.overlap"
          aria-label="并发策略"
          :options="[
            { label: '上次未结束则跳过', value: 'skip' },
            { label: '允许并行', value: 'allow' },
          ]"
        />
      </div>

      <label class="field">
        <span>超时（秒）</span>
        <UiInput
          v-model="form.timeout_sec"
          type="number"
          :input-attrs="{ min: 1, max: form.type === 'url' ? 300 : 7200 }"
        />
      </label>
      <div class="row">
        <UiSwitch v-model="form.catch_up" size="small" aria-label="错过窗口后补跑（默认跳过）" />
        <span>错过窗口后补跑（默认跳过）</span>
      </div>

      <UiAlert v-if="form.run_as === 'root'" class="wide" type="warning" title="以 root 运行">
        <div class="root-field">
          <p>此任务以 root 运行。请输入任务名 <code>{{ form.name || '（先填名称）' }}</code> 确认：</p>
          <UiInput v-model="rootConfirm" placeholder="输入任务名" aria-label="输入任务名确认" />
          <span class="hint">保存时会校验任务名；root 任务只能由人工在面板中修改。</span>
        </div>
      </UiAlert>

      <UiAlert v-if="formError" class="wide" type="error" title="保存失败" role="alert">{{ formError }}</UiAlert>
    </div>
  </UiModal>
</template>

<style scoped>
.form {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-12);
}

.wide {
  grid-column: 1 / -1;
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  font-size: var(--fs-hint);
  color: var(--color-text-2);
  min-width: 0;
}

.row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  font-size: var(--fs-hint);
  color: var(--color-text-2);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

/* The warning box is Arco's alert; only its inner stack is ours. */
.root-field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.root-field p {
  margin: 0;
}

@media (max-width: 640px) {
  .form {
    grid-template-columns: 1fr;
  }
}
</style>
