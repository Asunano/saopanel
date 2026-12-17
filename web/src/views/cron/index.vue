<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  EmptyState,
  ListPage,
  RowActions,
  Toolbar,
  UiButton,
  UiInput,
  UiSwitch,
  UiTag,
  UiTypedConfirm,
  statusColor,
} from '../../components/ui'
import {
  columns as desktopColumns,
  mobileColumns,
  durationText,
  lastRunWhen,
  nextWhen,
  statusText,
  statusShort,
  statusTone,
  taskSummary,
  typeLabel,
  typeTone,
  when,
} from './format'
import { useCronPage } from './useCronPage'
import CronFilters from './CronFilters.vue'
import CronHistoryModal from './CronHistoryModal.vue'
import CronTaskModal from './CronTaskModal.vue'
import RootGateModal from './RootGateModal.vue'

const {
  tasks,
  backends,
  presets,
  error,
  loading,
  refreshing,
  busy,
  typeFilter,
  search,
  page,
  pageSize,
  editing,
  editingTask,
  historyTask,
  removeTarget,
  removeOpen,
  removeError,
  removeBusy,
  rootGate,
  filteredTasks,
  pagedTasks,
  refresh,
  startCreate,
  startEdit,
  onSaved,
  toggle,
  askRemove,
  remove,
  runNow,
  onRootConfirmed,
  closeRootGate,
  emptyAction,
} = useCronPage()

const compact = ref(false)
let media: MediaQueryList | null = null

const tableColumns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 256 : 1120))
const typeCounts = computed(() => ({
  all: tasks.value.length,
  shell: tasks.value.filter((task) => task.type === 'shell').length,
  backup: tasks.value.filter((task) => task.type === 'backup').length,
  url: tasks.value.filter((task) => task.type === 'url').length,
  log: tasks.value.filter((task) => task.type === 'log').length,
}))

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})

onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

function rowActions(record: (typeof tasks.value)[number]) {
  return [
    { key: 'run', label: busy.value === record.id ? '运行中…' : '运行', disabled: busy.value === record.id },
    { key: 'history', label: '运行历史' },
    { key: 'edit', label: '编辑任务' },
    { key: 'remove', label: '删除任务', danger: true, dividerBefore: true },
  ]
}

function onRowAction(record: (typeof tasks.value)[number], key: string) {
  if (key === 'run') runNow(record)
  else if (key === 'history') historyTask.value = record
  else if (key === 'edit') startEdit(record)
  else if (key === 'remove') askRemove(record)
}
</script>

<template>
  <ListPage
    id="cron-tasks"
    role="tabpanel"
    aria-label="计划任务列表"
    title="计划任务"
    description="Shell、目录备份、URL 检查与日志清理；内置调度不依赖 crond。"
    :columns="tableColumns"
    :data="pagedTasks"
    :loading="loading"
    :error="error"
    row-key="id"
    :scroll-x="scrollX"
    :total="filteredTasks.length"
    :page="page"
    :page-size="pageSize"
    @page-change="page = $event"
    @page-size-change="pageSize = $event; page = 1"
  >
    <template #toolbar>
      <Toolbar aria-label="计划任务工具栏">
        <template #start>
          <UiButton type="primary" @click="startCreate">新建任务</UiButton>
          <CronFilters v-model:type-filter="typeFilter" :counts="typeCounts" panel-id="cron-tasks" />
        </template>
        <template #context>
          <span class="hint cron-count">
            {{ filteredTasks.length }} / {{ tasks.length }} 条任务
            <template v-if="typeFilter !== 'all'"> · {{ typeLabel(typeFilter) }}</template>
          </span>
        </template>
        <template #end>
          <UiInput
            v-model="search"
            class="search"
            allow-clear
            placeholder="搜索任务名或命令"
            aria-label="搜索计划任务"
          />
          <UiButton :loading="refreshing" @click="refresh">刷新</UiButton>
        </template>
      </Toolbar>
    </template>

    <template #name="{ record }">
      <div class="task">
        <strong>{{ record.name || record.id }}</strong>
        <div v-if="compact" class="mobile-tags">
          <UiTag size="small" :color="statusColor(typeTone(record.type))">
            {{ typeLabel(record.type) }}
          </UiTag>
          <UiTag v-if="record.run_as === 'root'" size="small" color="red">root</UiTag>
        </div>
        <code class="cmd" :title="taskSummary(record)">{{ taskSummary(record) }}</code>
      </div>
    </template>

    <template #type="{ record }">
      <div class="type-cell">
        <UiTag size="small" :color="statusColor(typeTone(record.type))">
          {{ typeLabel(record.type) }}
        </UiTag>
        <UiTag v-if="record.run_as === 'root'" size="small" color="red">root</UiTag>
      </div>
    </template>

    <template #expr="{ record }">
      <code>{{ record.expr }}</code>
    </template>

    <template #last="{ record }">
      <div class="result">
        <UiTag v-if="record.last_status" size="small" :color="statusColor(statusTone(record.last_status))">
          {{ compact ? statusShort(record.last_status) : statusText[record.last_status] ?? record.last_status }}
        </UiTag>
        <span v-else>—</span>
        <span v-if="record.last_duration_ms && !compact" class="duration">
          {{ durationText(record.last_duration_ms) }}
        </span>
        <UiButton
          v-if="record.last_error"
          class="error-link"
          size="mini"
          type="text"
          status="danger"
          :title="record.last_error"
          @click="historyTask = record"
        >
          错误详情
        </UiButton>
      </div>
    </template>

    <template #next="{ record }">
      <span :title="record.next_run ? when(record.next_run) : undefined">
        {{ record.enabled ? nextWhen(record.next_run) : '已停用' }}
      </span>
    </template>

    <template #lastRun="{ record }">
      <span :title="record.last_run_at ? lastRunWhen(record.last_run_at) : undefined">
        {{ lastRunWhen(record.last_run_at) }}
      </span>
    </template>

    <template #enabled="{ record }">
      <UiSwitch
        :model-value="record.enabled"
        :loading="busy === record.id"
        size="small"
        :aria-label="`切换任务 ${record.name || record.id} 启用状态`"
        @change="(v) => toggle(record, Boolean(v))"
      />
    </template>

    <template #actions="{ record }">
      <div class="actions">
        <RowActions
          :actions="rowActions(record)"
          :max-visible="1"
          @action="onRowAction(record, $event)"
        />
      </div>
    </template>

    <template #empty>
      <EmptyState
        :kind="tasks.length ? 'filtered' : 'empty'"
        :title="tasks.length ? '没有匹配的任务' : '还没有计划任务'"
        :reason="tasks.length ? '当前类型或搜索词没有匹配记录。' : '创建第一条任务后，调度状态会显示在这里。'"
        :next="tasks.length ? '清除筛选后查看全部任务。' : '任务可以运行 Shell、备份、URL 检查或日志清理。'"
        :cta="tasks.length ? '清除筛选' : ''"
        @action="emptyAction"
      />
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
    :confirm="onRootConfirmed"
    @update:visible="closeRootGate"
  />
</template>

<style scoped>
.task {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.cmd {
  display: -webkit-box;
  max-width: 100%;
  overflow: hidden;
  overflow-wrap: anywhere;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  white-space: normal;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 1;
}

.type-cell {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.result {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.duration {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

/* The link sits in a column, so it opts out of the row's stretch. */
.error-link {
  align-self: flex-start;
}

.actions {
  display: flex;
  align-items: center;
  gap: var(--sp-4);
  padding-left: var(--sp-8);
}

.mobile-tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.search {
  width: var(--size-220);
}

@media (max-width: 720px) {
  .cron-count {
    display: none;
  }

  .search {
    min-width: 0;
    width: auto;
    flex: 1 1 var(--size-160);
  }
}
</style>
