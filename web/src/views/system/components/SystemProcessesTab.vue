<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  describeSystemError,
  killProcess,
  listProcesses,
  type SystemProcess,
} from '../../../api/system'
import {
  EmptyState,
  RowActions,
  StatusTag,
  TableFooter,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiTable,
  UiTypedConfirm,
  toast,
  type RowActionItem,
  type StatusTone,
} from '../../../components/ui'
import { bytesKB, percent } from '../../monitor/format'
import { sortOptions, wideProcessColumns } from './processFormat'

const props = defineProps<{ refreshKey: number }>()

const processes = ref<SystemProcess[]>([])
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const query = ref('')
const appliedQuery = ref('')
const sort = ref<'rss' | 'cpu' | 'pid'>('rss')
const total = ref(0)
const truncated = ref(false)
const busy = ref(false)
const killOpen = ref(false)
const killError = ref('')
const target = ref<SystemProcess | null>(null)
const narrow = ref(false)
let media: MediaQueryList | null = null
let loadSeq = 0

const visibleColumns = computed(() =>
  narrow.value
    ? [
        { title: '进程', slotName: 'mobileProc' },
        { title: '状态', slotName: 'state', width: 108 },
        { title: '操作', slotName: 'actions', width: 84, fixed: 'right' },
      ]
    : wideProcessColumns,
)
const tableScroll = computed(() =>
  narrow.value
    ? { x: '100%', minWidth: 0 }
    : { x: '100%', minWidth: 980 },
)

const hasFilter = computed(() => appliedQuery.value.trim() !== '')
const showInitialError = computed(() => !!error.value && processes.value.length === 0)

function protectedProcess(proc: SystemProcess): boolean {
  return (
    proc.kernel_thread === true ||
    proc.cmdline.toLowerCase().includes('saopanel') ||
    proc.pid === 1
  )
}

function stateTone(state: string): StatusTone {
  if (state === 'R') return 'success'
  if (state === 'D') return 'warning'
  if (state === 'Z') return 'danger'
  return 'neutral'
}

function rowActions(proc: SystemProcess): RowActionItem[] {
  const reason = protectedProcess(proc)
    ? 'PID 1、内核线程、面板与 agent 进程受保护，不能结束'
    : `结束 PID ${proc.pid}`
  return [{ key: 'kill', label: '结束', danger: true, disabled: protectedProcess(proc), title: reason }]
}

async function load() {
  const seq = ++loadSeq
  refreshing.value = true
  try {
    const result = await listProcesses(sort.value, appliedQuery.value, 500)
    if (seq !== loadSeq) return
    processes.value = result.processes
    total.value = result.total
    truncated.value = result.truncated
    error.value = ''
  } catch (e) {
    if (seq !== loadSeq) return
    error.value = describeSystemError(e)
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      refreshing.value = false
    }
  }
}

function submitSearch() {
  if (refreshing.value) return
  appliedQuery.value = query.value.trim()
  void load()
}

function clearSearch() {
  query.value = ''
  appliedQuery.value = ''
  void load()
}

function openKill(proc: SystemProcess) {
  if (protectedProcess(proc)) return
  target.value = proc
  killError.value = ''
  killOpen.value = true
}

function onRowAction(proc: SystemProcess, key: string) {
  if (key === 'kill') openKill(proc)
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
onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  narrow.value = media.matches
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => {
  media?.removeEventListener('change', syncNarrow)
})
watch(() => props.refreshKey, load)
watch(sort, load)

function syncNarrow() {
  narrow.value = media?.matches ?? false
}
</script>

<template>
  <UiCard :bordered="false" class="system-surface" flush fill>
    <div class="system-body" :aria-busy="loading || refreshing">
    <Toolbar aria-label="进程工具栏">
      <template #start>
        <span class="hint">PID 1、内核线程、面板与 agent 进程受保护。</span>
      </template>
      <template #end>
        <div class="toolbar-filters">
          <UiInput
            v-model="query"
            class="process-search"
            allow-clear
            placeholder="按 PID、用户或命令行搜索"
            aria-label="搜索进程"
            @keyup.enter="submitSearch"
            @clear="clearSearch"
          />
          <div class="process-sort">
            <UiSelect v-model="sort" :options="sortOptions" aria-label="进程排序" />
          </div>
          <UiButton :loading="refreshing" @click="submitSearch">查询</UiButton>
        </div>
      </template>
    </Toolbar>

    <UiAlert v-if="error && processes.length" type="error" title="进程列表刷新失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiAlert v-else-if="truncated" type="info">
      结果超过 500 条，只展示前 {{ processes.length }} 个进程。请缩小搜索范围。
    </UiAlert>

    <div v-if="loading && !processes.length && !error" class="system-state">
      <UiSkeleton :animation="true" />
    </div>
    <EmptyState
      v-else-if="showInitialError"
      class="system-state"
      kind="error"
      title="进程列表读取失败"
      :reason="error"
      next="确认节点 agent 在线后重试；已有数据不会被清空。"
      cta="重试"
      @action="load"
    />
    <template v-else>
      <div class="table-wrap system-table-wrap">
        <UiTable
          :data="processes"
          :columns="visibleColumns"
          :pagination="false"
          :scroll="tableScroll"
          :loading="loading"
          row-key="pid"
          table-layout-fixed
          stripe
        >
          <template #state="{ record }">
            <div class="state-cell">
              <StatusTag :tone="stateTone(record.state)" :text="record.state || '?'" />
              <StatusTag
                v-if="protectedProcess(record)"
                tone="warning"
                text="受保护"
                title="PID 1、内核线程、面板与 agent 进程不允许结束"
              />
            </div>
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
            <code class="cmdline" :title="record.cmdline">{{ record.cmdline }}</code>
          </template>
          <template #mobileProc="{ record }">
            <div class="mobile-proc">
              <span class="mono mobile-pid">#{{ record.pid }} · {{ record.user }}</span>
              <code class="cmdline" :title="record.cmdline">{{ record.cmdline }}</code>
            </div>
          </template>
          <template #actions="{ record }">
            <RowActions
              :actions="rowActions(record)"
              :max-visible="1"
              @action="onRowAction(record, $event)"
            />
          </template>
          <template #empty>
            <EmptyState
              :kind="hasFilter ? 'filtered' : 'empty'"
              :title="hasFilter ? '没有匹配的进程' : '没有读取到进程'"
              :reason="
                hasFilter
                  ? `搜索“${appliedQuery}”没有匹配 PID、用户或命令行。`
                  : '节点 agent 没有返回 /proc 中的进程。'
              "
              :next="hasFilter ? '调整搜索词或排序后重新查询。' : '确认 agent 有权限读取 /proc，然后重试。'"
              :cta="hasFilter ? '清除搜索' : '重新加载'"
              @action="hasFilter ? clearSearch() : load()"
            />
          </template>
        </UiTable>
      </div>
      <TableFooter :total="total" :shown="processes.length" displayed-only>
        <template #summary>
          <span>共 {{ total }} 个进程</span>
          <span v-if="truncated">· 已截断，请缩小搜索</span>
        </template>
      </TableFooter>
    </template>
    </div>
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
.process-search {
  width: var(--size-260);
  flex: 0 0 260px;
}

.process-sort {
  display: flex;
  min-width: 0;
  width: var(--size-150);
  flex: 0 0 150px;
}

.toolbar-filters {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.table-wrap {
  flex: 1 1 auto;
  min-height: 0;
  min-width: 0;
  overflow-x: auto;
  overscroll-behavior-x: contain;
}

.state-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.mobile-proc {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.mobile-pid {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

.cmdline {
  display: block;
  max-width: 100%;
  overflow: hidden;
  color: var(--color-text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.user {
  white-space: nowrap;
}

.mono {
  font-family: var(--font-mono);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .toolbar-filters {
    width: 100%;
    justify-content: flex-start;
  }

  .process-search,
  .process-sort {
    width: 100%;
    flex: 1 1 100%;
  }
}
</style>

<style scoped src="./SystemWorkSurface.css"></style>
