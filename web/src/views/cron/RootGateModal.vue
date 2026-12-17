<script setup lang="ts">
// One dialog for every root-task act: save (which also covers re-enabling a
// disabled root task) and run-now. Both repeat the task name as the second
// factor. The parent owns the request and resolves its callback only after it
// succeeds, so the dialog stays open with the failure shown inline.
import { ref, watch } from 'vue'
import { UiInput, UiModal } from '../../components/ui'
import { describeCronError, type CronTask } from '../../api/cron'

interface RootGate {
  confirm: string
}

const props = defineProps<{
  visible: boolean
  task: CronTask | null
  action: 'save' | 'run'
  confirm: (gate: RootGate, task: CronTask) => Promise<boolean>
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
}>()

const typed = ref('')
const error = ref('')
const busy = ref(false)

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    typed.value = ''
    error.value = ''
  },
)

function close() {
  if (!busy.value) emit('update:visible', false)
}

async function ok(): Promise<boolean> {
  const task = props.task
  if (!task) return true
  error.value = ''
  if (typed.value.trim() !== (task.name || '').trim()) {
    error.value = '请按提示输入任务名以确认'
    return false
  }
  busy.value = true
  try {
    const done = await props.confirm({ confirm: typed.value.trim() }, task)
    if (!done) {
      if (!error.value) error.value = '操作未完成，请重试'
      return false
    }
    emit('update:visible', false)
    return true
  } catch (e) {
    error.value = describeCronError(e)
    return false
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="action === 'run' ? '以 root 立即运行' : '重新启用 root 任务'"
    :width="460"
    :busy="busy"
    @before-ok="ok"
    @cancel="close"
  >
    <div class="root-form">
      <p>
        任务 <strong>{{ task?.name || task?.id }}</strong>
        {{ action === 'run' ? '以 root 运行。' : '将恢复 root 调度。' }}
        请输入任务名确认：
      </p>
      <UiInput
        v-model="typed"
        placeholder="输入任务名"
        aria-label="输入任务名确认"
        :disabled="busy"
        autocomplete="off"
      />
      <p v-if="error" class="error-text" role="alert">{{ error }}</p>
    </div>
  </UiModal>
</template>

<style scoped>
.root-form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.root-form p {
  margin: 0;
}

.error-text {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}
</style>
