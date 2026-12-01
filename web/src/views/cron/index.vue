<script setup lang="ts">
import {
  EmptyState,
  ListPage,
  StatusTag,
  UiButton,
  UiSwitch,
  UiTypedConfirm,
} from '../../components/ui'
import {
  columns,
  durationText,
  nextWhen,
  statusText,
  statusTone,
  taskSummary,
  typeLabel,
  typeTone,
  when,
} from './format'
import { useCronPage } from './useCronPage'
import CronFilters from './CronFilters.vue'
import CronHistoryModal from './CronHistoryModal.vue'
import CronMoreModal from './CronMoreModal.vue'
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
  moreTask,
  removeTarget,
  removeOpen,
  removeError,
  removeBusy,
  rootGate,
  filteredTasks,
  pagedTasks,
  refresh,
  startCreate,
  onSaved,
  toggle,
  openMore,
  historyFromMore,
  editFromMore,
  askRemove,
  remove,
  runNow,
  onRootConfirmed,
  closeRootGate,
  emptyAction,
} = useCronPage()

function removeFromMore() {
  if (moreTask.value) askRemove(moreTask.value)
}
</script>

<template>
  <ListPage
    title="计划任务"
    description="Shell、目录备份、URL 检查与日志清理；内置调度不依赖 crond。"
    :columns="columns"
    :data="pagedTasks"
    :loading="loading"
    :error="error"
    row-key="id"
    :scroll-x="1116"
    :total="filteredTasks.length"
    :page="page"
    :page-size="pageSize"
    @page-change="page = $event"
    @page-size-change="pageSize = $event; page = 1"
  >
    <template #toolbar-start>
      <UiButton type="primary" @click="startCreate">新建任务</UiButton>
    </template>

    <template #toolbar-end>
      <CronFilters
        v-model:type-filter="typeFilter"
        v-model:search="search"
        :refreshing="refreshing"
        @refresh="refresh"
      />
    </template>

    <template #name="{ record }">
      <div class="task">
        <strong>{{ record.name || record.id }}</strong>
        <code class="cmd" :title="taskSummary(record)">{{ taskSummary(record) }}</code>
      </div>
    </template>

    <template #type="{ record }">
      <div class="type-cell">
        <StatusTag :tone="typeTone(record.type)" :text="typeLabel(record.type)" />
        <StatusTag v-if="record.run_as === 'root'" tone="danger" text="root" />
      </div>
    </template>

    <template #expr="{ record }">
      <code>{{ record.expr }}</code>
    </template>

    <template #last="{ record }">
      <div class="result">
        <StatusTag
          v-if="record.last_status"
          :tone="statusTone(record.last_status)"
          :text="statusText[record.last_status] ?? record.last_status"
          dot
        />
        <span v-else>—</span>
        <span v-if="record.last_duration_ms" class="duration">
          {{ durationText(record.last_duration_ms) }}
        </span>
        <span v-if="record.last_error" class="error-text" :title="record.last_error">
          {{ record.last_error }}
        </span>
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
        <UiButton size="mini" :loading="busy === record.id" @click="runNow(record)">
          运行
        </UiButton>
        <UiButton size="mini" @click="openMore(record)">更多</UiButton>
      </div>
    </template>

    <template #empty>
      <EmptyState
        :kind="tasks.length ? 'filtered' : 'empty'"
        :title="tasks.length ? '没有匹配的任务' : '还没有计划任务'"
        :reason="tasks.length ? '当前类型或搜索词没有匹配记录。' : '创建第一条任务后，调度状态会显示在这里。'"
        :next="tasks.length ? '清除筛选后查看全部任务。' : '任务可以运行 Shell、备份、URL 检查或日志清理。'"
        :cta="tasks.length ? '清除筛选' : '新建任务'"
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

  <CronMoreModal
    :task="moreTask"
    @close="moreTask = null"
    @history="historyFromMore"
    @edit="editFromMore"
    @remove="removeFromMore"
  />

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
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.cmd {
  max-width: 320px;
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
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

.error-text {
  max-width: 100%;
  overflow: hidden;
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
  padding-left: var(--sp-8);
}
</style>
