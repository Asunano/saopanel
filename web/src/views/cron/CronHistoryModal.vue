<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  EmptyState,
  TableFooter,
  UiAlert,
  UiButton,
  UiModal,
  UiSkeleton,
  UiTable,
  UiTag,
  statusColor,
} from '../../components/ui'
import { describeCronError, taskHistory, type CronJob, type CronTask } from '../../api/cron'
import { durationText, statusText, statusTone, when } from './format'
import { useNarrow } from '../../composables/useNarrow'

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

const desktopColumns = [
  { title: '状态', dataIndex: 'status', slotName: 'status', width: 110 },
  { title: '开始', dataIndex: 'started_at', slotName: 'started', width: 170 },
  { title: '结束', dataIndex: 'finished_at', slotName: 'finished', width: 170 },
  { title: '耗时', dataIndex: 'id', slotName: 'took', width: 90 },
  { title: '输出摘要', dataIndex: 'message', slotName: 'message', width: 280 },
]
const narrow = useNarrow()
// Phone: state, start, duration and the output summary; the finish timestamp
// is implied by start + duration.
const mobileColumns = [
  { title: '状态', dataIndex: 'status', slotName: 'status', width: 72 },
  { title: '开始', dataIndex: 'started_at', slotName: 'started', width: 96 },
  { title: '耗时', dataIndex: 'id', slotName: 'took', width: 64 },
  { title: '输出摘要', dataIndex: 'message', slotName: 'message' },
]
const columns = computed(() => (narrow.value ? mobileColumns : desktopColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 0 : 820 }))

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
    <!-- A bare "读取中…" named nothing: the placeholder is the table's own shape. -->
    <UiSkeleton v-if="loading && jobs.length === 0" :animation="true" />
    <UiAlert v-else-if="error" type="error" title="运行历史读取失败">
      {{ error }}
      <template #action>
        <UiButton size="mini" type="text" @click="retry">重试</UiButton>
      </template>
    </UiAlert>
    <EmptyState
      v-else-if="jobs.length === 0"
      title="还没有运行记录"
      reason="该任务还没有执行过，或历史记录已被清理。"
      next="手动运行一次后，这里会显示结果与输出摘要。"
    />
    <template v-else>
      <UiTable
        :columns="columns"
        :data="pageJobs"
        :loading="loading"
        :pagination="false"
        :scroll="scroll"
        row-key="id"
        size="small"
        stripe
      >
        <template #status="{ record }">
          <UiTag size="small" :color="statusColor(statusTone(record.status))">
            {{ statusText[record.status] ?? record.status }}
          </UiTag>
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
.footer {
  margin-top: var(--sp-12);
}

/* Colour and size come from the global .hint helper; only the paragraph
   margin has to be dropped here. */
.hint {
  margin: 0;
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
</style>
