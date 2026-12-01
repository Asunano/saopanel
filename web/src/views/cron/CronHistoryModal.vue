<script setup lang="ts">
// One task's run history. The row carries the failure message; the modal does
// not re-derive it from an exit code.

import { ref, watch } from 'vue'
import { UiModal, UiTag } from '../../components/ui'
import { describeCronError, taskHistory, type CronJob, type CronTask } from '../../api/cron'
import { durationText, statusColor, statusText, when } from './format'

const props = defineProps<{ task: CronTask | null }>()
const emit = defineEmits<{ close: [] }>()

const jobs = ref<CronJob[]>([])
const error = ref('')
const loading = ref(false)
let requestSeq = 0

watch(
  () => props.task,
  async (task) => {
    const seq = ++requestSeq
    jobs.value = []
    error.value = ''
    if (!task) return
    loading.value = true
    try {
      const rows = await taskHistory(task.id)
      if (seq === requestSeq) jobs.value = rows
    } catch (e) {
      if (seq === requestSeq) error.value = describeCronError(e)
    } finally {
      if (seq === requestSeq) loading.value = false
    }
  },
)

function took(job: CronJob): string {
  if (!job.started_at || !job.finished_at) return ''
  return durationText(new Date(job.finished_at).getTime() - new Date(job.started_at).getTime())
}
</script>

<template>
  <UiModal
    :visible="!!task"
    :title="`运行历史 · ${task?.name || task?.id || ''}`"
    :width="820"
    @cancel="emit('close')"
    @ok="emit('close')"
  >
    <p v-if="error" class="error">{{ error }}</p>
    <p v-else-if="loading" class="hint">读取中…</p>
    <p v-else-if="jobs.length === 0" class="hint">还没有运行记录。</p>
    <div v-else class="scroll">
      <table class="history">
        <thead>
          <tr>
            <th>状态</th>
            <th>开始</th>
            <th>耗时</th>
            <th>退出码</th>
            <th>消息</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="job in jobs" :key="job.id">
            <td>
              <UiTag size="small" :color="statusColor(job.status)">
                {{ statusText[job.status] ?? job.status }}
              </UiTag>
            </td>
            <td>{{ when(job.started_at ?? job.created_at) }}</td>
            <td>{{ took(job) || '—' }}</td>
            <td>{{ job.exit_code ?? '—' }}</td>
            <td class="message">{{ job.message || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </UiModal>
</template>

<style scoped>
.scroll {
  overflow-x: auto;
}

.history {
  width: 100%;
  min-width: 560px;
  border-collapse: collapse;
  font-size: var(--fs-hint);
}

.history th,
.history td {
  text-align: left;
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
  vertical-align: top;
}

.message {
  color: var(--color-text-2);
  word-break: break-word;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}
</style>
