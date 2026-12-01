<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  EmptyState,
  StatusTag,
  TableFooter,
  UiAlert,
  UiModal,
  UiTable,
} from '../../components/ui'
import { describeCronError, taskHistory, type CronJob, type CronTask } from '../../api/cron'
import { durationText, statusText, statusTone, when } from './format'

const props = defineProps<{ task: CronTask | null }>()
const emit = defineEmits<{ close: [] }>()

const jobs = ref<CronJob[]>([])
const error = ref('')
const loading = ref(false)
const page = ref(1)
const pageSize = ref(10)
let requestSeq = 0

const pageJobs = computed(() =>
  jobs.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value),
)

const columns = [
  { title: '状态', dataIndex: 'status', slotName: 'status', width: 110 },
  { title: '开始', dataIndex: 'started_at', slotName: 'started', width: 170 },
  { title: '结束', dataIndex: 'finished_at', slotName: 'finished', width: 170 },
  { title: '耗时', dataIndex: 'id', slotName: 'took', width: 90 },
  { title: '输出摘要', dataIndex: 'message', slotName: 'message', width: 280 },
]

function took(job: CronJob): string {
  if (!job.started_at || !job.finished_at) return '—'
  return (
    durationText(new Date(job.finished_at).getTime() - new Date(job.started_at).getTime()) || '—'
  )
}

async function load(task: CronTask): Promise<void> {
  const seq = ++requestSeq
  error.value = ''
  page.value = 1
  loading.value = true
  try {
    const rows = await taskHistory(task.id)
    if (seq === requestSeq) jobs.value = rows
  } catch (e) {
    if (seq === requestSeq) error.value = describeCronError(e)
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

watch(
  () => props.task,
  (task) => {
    jobs.value = []
    error.value = ''
    if (task) void load(task)
  },
)

function retry() {
  if (props.task) void load(props.task)
}

function changeSize(size: number) {
  pageSize.value = size
  page.value = 1
}
</script>

<template>
  <UiModal
    :visible="!!task"
    :title="`运行历史 · ${task?.name || task?.id || ''}`"
    :width="900"
    :footer="false"
    @cancel="emit('close')"
  >
    <p v-if="loading && jobs.length === 0" class="hint">读取中…</p>
    <UiAlert v-else-if="error" type="error" title="运行历史读取失败">
      {{ error }}
      <template #action>
        <button type="button" class="link" @click="retry">重试</button>
      </template>
    </UiAlert>
    <EmptyState
      v-else-if="jobs.length === 0"
      title="还没有运行记录"
      reason="该任务还没有执行过，或历史记录已被清理。"
      next="手动运行一次后，这里会显示结果与输出摘要。"
    />
    <template v-else>
      <div class="scroll">
        <UiTable
          :columns="columns"
          :data="pageJobs"
          :pagination="false"
          :scroll="{ x: '100%', minWidth: 820 }"
          :bordered="false"
          row-key="id"
          stripe
        >
          <template #status="{ record }">
            <StatusTag
              :tone="statusTone(record.status)"
              :text="statusText[record.status] ?? record.status"
              dot
            />
          </template>
          <template #started="{ record }">
            <span class="time">{{ when(record.started_at ?? record.created_at) }}</span>
          </template>
          <template #finished="{ record }">
            <span class="time">{{ when(record.finished_at) }}</span>
          </template>
          <template #took="{ record }">{{ took(record) }}</template>
          <template #message="{ record }">
            <span class="message" :title="record.message">{{ record.message || '—' }}</span>
          </template>
        </UiTable>
      </div>
      <div class="footer">
        <TableFooter
          :total="jobs.length"
          :shown="pageJobs.length"
          :page="page"
          :page-size="pageSize"
          :page-sizes="[10, 20, 50]"
          @page-change="page = $event"
          @page-size-change="changeSize"
        />
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.scroll {
  overflow-x: auto;
}

.footer {
  margin-top: var(--sp-12);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.time {
  color: var(--color-text-2);
  font-variant-numeric: tabular-nums;
}

.message {
  display: block;
  overflow: hidden;
  color: var(--color-text-2);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.link {
  padding: 0;
  border: 0;
  background: transparent;
  color: rgb(var(--primary-6));
  cursor: pointer;
  font: inherit;
}
</style>
