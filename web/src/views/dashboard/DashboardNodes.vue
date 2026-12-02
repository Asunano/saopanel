<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { NodeView } from '../../api'
import {
  EmptyState,
  TableFooter,
  Toolbar,
  UiButton,
  UiCard,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiTable,
  StatusTag,
} from '../../components/ui'
import { ago, pct, uptime } from './format'

const props = withDefaults(
  defineProps<{ nodes: NodeView[]; loading?: boolean; selectedId?: string }>(),
  { loading: false },
)
const emit = defineEmits<{ (e: 'select', id: string): void }>()

const query = ref('')
const status = ref<string>('all')
const page = ref(1)
const pageSize = ref(10)
const statusOptions = [
  { label: '全部状态', value: 'all' },
  { label: '在线', value: 'online' },
  { label: '离线', value: 'offline' },
]

const columns = [
  { title: '节点', slotName: 'name', width: 250 },
  { title: '状态', slotName: 'status', width: 100 },
  { title: 'CPU', slotName: 'cpu', width: 100 },
  { title: '内存', slotName: 'mem', width: 100 },
  { title: '运行', slotName: 'uptime', width: 150 },
  { title: '心跳', slotName: 'seen', width: 110, align: 'right' },
]

const filtered = computed(() => {
  const needle = query.value.trim().toLowerCase()
  return props.nodes.filter((node) => {
    if (status.value !== 'all' && node.status !== status.value) return false
    if (!needle) return true
    return [node.name, node.os, node.arch, node.agent_version, node.snapshot?.hostname]
      .filter(Boolean)
      .some((value) => String(value).toLowerCase().includes(needle))
  })
})
const paged = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return filtered.value.slice(start, start + pageSize.value)
})

function changeSize(size: number) {
  pageSize.value = size
  page.value = 1
}

function onRowClick(record: NodeView) {
  emit('select', record.id)
}

function rowClass(record: NodeView) {
  return record.id === props.selectedId ? 'node-row-active' : ''
}

watch(query, () => {
  page.value = 1
})
watch(status, () => {
  page.value = 1
})
</script>

<template>
  <UiCard :bordered="false">
    <Toolbar aria-label="节点工具栏">
      <template #start>
        <UiButton disabled title="v1.x 开放：v1 不提供跨节点批量扇出">
          批量操作
        </UiButton>
      </template>
      <template #context>
        <span class="hint">
          {{ loading ? '正在刷新…' : `${filtered.length} / ${nodes.length} 个节点` }}
        </span>
      </template>
      <template #end>
        <UiInput v-model="query" class="node-search" placeholder="按节点名、系统或主机名筛选" allow-clear />
        <UiSelect v-model="status" class="node-status" :options="statusOptions" />
      </template>
    </Toolbar>

    <UiSkeleton v-if="loading && nodes.length === 0" :animation="true" />
    <div v-else class="node-table-scroll">
      <UiTable
        :columns="columns"
        :data="paged"
        :loading="loading"
        :pagination="false"
        :bordered="false"
        :scroll="{ x: 760 }"
        :row-class="rowClass"
        row-key="id"
        stripe
        @row-click="onRowClick"
      >
        <template #empty>
          <EmptyState
            :kind="nodes.length ? 'filtered' : 'empty'"
            :title="nodes.length ? '没有匹配的节点' : '还没有节点接入'"
            :reason="nodes.length ? '当前搜索或状态筛选下没有节点。' : '在受管机器上启动 agent，它会主动连到面板并出现在这里。'"
            :next="nodes.length ? '调整搜索词或状态筛选后再试。' : 'saopanel-agent --server wss://<面板地址>/agent'"
          />
        </template>
        <template #name="{ record }">
          <button type="button" class="node-select" @click.stop="emit('select', record.id)">
            <span class="node-name">
              {{ record.name || record.snapshot?.hostname || '未命名节点' }}
            </span>
            <StatusTag v-if="record.id === selectedId" tone="info" text="当前" />
          </button>
          <div class="hint">
            {{ record.os }}/{{ record.arch }} · agent {{ record.agent_version || '—' }}
          </div>
        </template>
        <template #status="{ record }">
          <StatusTag
            :tone="record.status === 'online' ? 'success' : 'neutral'"
            :text="record.status === 'online' ? '在线' : '离线'"
            dot
          />
        </template>
        <template #cpu="{ record }">
          {{ record.snapshot?.cpu.warming_up ? '—' : pct(record.snapshot?.cpu.usage_pct) }}
        </template>
        <template #mem="{ record }">{{ pct(record.snapshot?.mem.used_pct) }}</template>
        <template #uptime="{ record }">{{ uptime(record.snapshot?.uptime_sec) }}</template>
        <template #seen="{ record }">
          <span class="hint">{{ ago(record.last_seen_sec) }}</span>
        </template>
      </UiTable>
    </div>
    <TableFooter
      :total="filtered.length"
      :shown="paged.length"
      :page="page"
      :page-size="pageSize"
      :page-sizes="[10, 20, 50]"
      @page-change="page = $event"
      @page-size-change="changeSize"
    />
  </UiCard>
</template>

<style scoped>
.node-search {
  width: var(--size-280);
}

.node-status {
  width: var(--size-140);
}

.node-table-scroll {
  margin-top: var(--sp-12);
  min-width: 0;
  overflow-x: auto;
  overscroll-behavior-x: contain;
}

.node-name {
  overflow: hidden;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-select {
  display: inline-flex;
  max-width: 100%;
  align-items: center;
  gap: var(--sp-8);
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}

.node-select:hover .node-name {
  color: rgb(var(--primary-6));
}

/* Arco paints a row's background on each cell, not on the tr, and its only
   hook is the class name already passed through :row-class. A scoped block
   cannot paint a cell the table component renders, so this piercing stays. */
:deep(.node-row-active > td) {
  background: var(--color-fill-1);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .node-search,
  .node-status {
    width: 100%;
  }
}
</style>
