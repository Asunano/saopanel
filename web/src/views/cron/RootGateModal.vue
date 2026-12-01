<script setup lang="ts">
// One dialog for every root-task act: save (which also covers re-enabling a
// disabled root task) and run-now. Both mint a one-shot approval nonce behind
// the typed task name, so the page never grows a second confirmation flow.
import { ref, watch } from 'vue'
import { UiInput, UiModal } from '../../components/ui'
import { describeCronError, rootApproval, type CronTask } from '../../api/cron'

const props = defineProps<{
  visible: boolean
  task: CronTask | null
  action: 'save' | 'run'
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'confirmed', gate: { confirm: string; approval: string }, task: CronTask): void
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
    const gate = await rootApproval(
      props.action,
      props.action === 'run' ? { id: task.id } : task,
      typed.value,
    )
    emit('confirmed', { confirm: typed.value, approval: gate.nonce }, task)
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
    :confirm-loading="busy"
    @before-ok="ok"
    @cancel="close"
  >
    <div class="root-form">
      <p>
        任务 <strong>{{ task?.name || task?.id }}</strong>
        {{ action === 'run' ? '以 root 运行。' : '将恢复 root 调度。' }}
        请输入任务名确认：
      </p>
      <UiInput v-model="typed" placeholder="输入任务名" />
      <p v-if="error" class="error-text">{{ error }}</p>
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
