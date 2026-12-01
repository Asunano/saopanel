<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  describeSystemError,
  killProcess,
  listProcesses,
  type SystemProcess,
} from '../../../api/system'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiInput,
  UiSelect,
  UiTable,
  UiTag,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'
import { bytesKB, percent } from '../../monitor/format'

const props = defineProps<{ refreshKey: number }>()

const processes = ref<SystemProcess[]>([])
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const query = ref('')
const sort = ref<'rss' | 'cpu' | 'pid'>('rss')
const total = ref(0)
const truncated = ref(false)
const busy = ref(false)
const killOpen = ref(false)
const killError = ref('')
const target = ref<SystemProcess | null>(null)
let loadSeq = 0

const sortOptions = [
  { label: '按内存排序', value: 'rss' },
  { label: '按 CPU 排序', value: 'cpu' },
  { label: '按 PID 排序', value: 'pid' },
]
const columns = [
  { title: 'PID', dataIndex: 'pid', width: 80 },
  { title: '用户', dataIndex: 'user', slotName: 'user', width: 110 },
  { title: '状态', dataIndex: 'state', width: 80 },
  { title: 'CPU', dataIndex: 'cpu_pct', slotName: 'cpu_pct', width: 90 },
  { title: '内存', dataIndex: 'rss_kb', slotName: 'rss_kb', width: 110 },
  { title: '命令行', dataIndex: 'cmdline', slotName: 'cmdline' },
  { title: '操作', slotName: 'actions', width: 100 },
]

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return processes.value
  return processes.value.filter(
    (proc) =>
      proc.cmdline.toLowerCase().includes(q) ||
      proc.user.toLowerCase().includes(q) ||
      String(proc.pid).includes(q),
  )
})

function protectedProcess(proc: SystemProcess): boolean {
  return (
    proc.kernel_thread === true ||
    proc.cmdline.toLowerCase().includes('saopanel') ||
    proc.pid === 1
  )
}

function stateColour(state: string): string {
  if (state === 'R') return 'green'
  if (state === 'D' || state === 'Z') return 'red'
  return 'gray'
}

async function load() {
  const seq = ++loadSeq
  refreshing.value = true
  try {
    const result = await listProcesses(sort.value, '', 500)
    if (seq !== loadSeq) return
    processes.value = result.processes
    total.value = result.total
    truncated.value = result.truncated
    error.value = ''
  } catch (e) {
    if (seq !== loadSeq) return
    error.value = describeSystemError(e)
    processes.value = []
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      refreshing.value = false
    }
  }
}

function openKill(proc: SystemProcess) {
  target.value = proc
  killError.value = ''
  killOpen.value = true
}

async function submitKill(typed: string) {
  if (!target.value) return
  busy.value = true
  try {
    const result = await killProcess(target.value.pid, typed)
    toast.success(
      result.terminated
        ? `PID ${result.pid} 已结束`
        : `PID ${result.pid} 已收到 ${result.signal}，仍在退出中`,
    )
    killOpen.value = false
    await load()
  } catch (e) {
    killError.value = describeSystemError(e)
  } finally {
    busy.value = false
  }
}

onMounted(load)
watch(() => props.refreshKey, load)
watch(sort, load)
</script>

<template>
  <UiCard :bordered="false" title="宿主机进程">
    <div class="toolbar">
      <div class="search">
        <UiInput v-model="query" placeholder="按 PID、用户或命令行过滤" />
      </div>
      <div class="filter">
        <UiSelect v-model="sort" :options="sortOptions" />
      </div>
      <UiButton :loading="refreshing" @click="load">刷新</UiButton>
      <span class="hint">
        显示 {{ filtered.length }} / {{ total }} 个进程
        <template v-if="truncated">· 超过 500，已截断</template>
      </span>
    </div>

    <UiAlert v-if="error" type="error" title="进程列表读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div class="table-wrap">
      <UiTable
        :data="filtered"
        :columns="columns"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 980 }"
        row-key="pid"
        :loading="loading"
      >
        <template #state="{ record }">
          <UiTag :color="stateColour(record.state)" size="small">{{ record.state }}</UiTag>
        </template>
        <template #user="{ record }">
          <span class="user mono">{{ record.user }}</span>
        </template>
        <template #cpu_pct="{ record }">
          <span class="mono">{{ record.sampled ? percent(record.cpu_pct) : '—' }}</span>
        </template>
        <template #rss_kb="{ record }">
          <span class="mono">{{ bytesKB(record.rss_kb) }}</span>
        </template>
        <template #cmdline="{ record }">
          <code class="cmdline">{{ record.cmdline }}</code>
        </template>
        <template #actions="{ record }">
          <UiButton
            size="small"
            status="danger"
            :disabled="protectedProcess(record)"
            @click="openKill(record)"
          >
            结束
          </UiButton>
        </template>
      </UiTable>
    </div>

    <UiEmpty v-if="!loading && filtered.length === 0 && !error" description="没有匹配的进程" />
  </UiCard>

  <UiTypedConfirm
    v-model:visible="killOpen"
    title="结束进程"
    :expected="String(target?.pid ?? '')"
    :description="`即将向 PID ${target?.pid ?? ''} 发送 SIGTERM。请确认命令行：${target?.cmdline ?? ''}`"
    confirm-label="发送 SIGTERM"
    :busy="busy"
    :error="killError"
    danger
    @confirm="submitKill"
  />
</template>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.search {
  flex: 1 1 300px;
  min-width: 0;
}

.filter {
  width: 150px;
  max-width: 100%;
}

.table-wrap {
  min-width: 0;
  overflow-x: auto;
}

.cmdline {
  display: block;
  max-width: 520px;
  overflow: hidden;
  color: var(--color-text-2);
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.user {
  white-space: nowrap;
}

.mono {
  font-family: var(--font-family-code);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .search,
  .filter {
    flex: 1 1 100%;
    width: 100%;
  }
}
</style>
