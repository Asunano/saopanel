<script setup lang="ts">
import { computed, ref } from 'vue'
import type { NodeView } from '../../api'
import {
  UiButton,
  UiCard,
  UiEmpty,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiTable,
  UiTag,
} from '../../components/ui'
import { ago, pct, uptime } from './format'

const props = withDefaults(
  defineProps<{ nodes: NodeView[]; loading?: boolean; selectedId?: string }>(),
  { loading: false },
)
const emit = defineEmits<{ (e: 'select', id: string): void }>()

const query = ref('')
const status = ref<string>('all')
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

function onRowClick(record: NodeView) {
  emit('select', record.id)
}

function rowClass(record: NodeView) {
  return record.id === props.selectedId ? 'node-row-active' : ''
}
</script>

<template>
  <UiCard :bordered="false">
    <div class="node-toolbar">
      <div class="node-search">
        <UiInput
          v-model="query"
          placeholder="按节点名、系统或主机名筛选"
          allow-clear
        />
      </div>
      <div class="node-status">
        <UiSelect v-model="status" :options="statusOptions" />
      </div>
      <UiButton
        disabled
        title="v1.x 开放：v1 不提供跨节点批量扇出"
      >
        批量操作
      </UiButton>
      <span class="hint">
        {{ loading ? '正在刷新…' : `${filtered.length} / ${nodes.length} 个节点` }}
      </span>
    </div>

    <UiSkeleton v-if="loading && nodes.length === 0" :animation="true" />
    <div v-else class="node-table-scroll">
      <UiTable
        :columns="columns"
        :data="filtered"
        :loading="loading"
        :pagination="filtered.length > 10 ? { pageSize: 10 } : false"
        :bordered="false"
        :scroll="{ x: 760 }"
        :row-class="rowClass"
        row-key="id"
        stripe
        @row-click="onRowClick"
      >
        <template #empty>
          <UiEmpty
            v-if="nodes.length === 0"
            description="还没有节点接入"
          >
            在受管机器上启动 agent，它会主动连到面板并出现在这里：
            <code class="mono">saopanel-agent --server wss://&lt;面板地址&gt;/agent</code>
          </UiEmpty>
          <UiEmpty v-else description="没有匹配的节点">
            调整搜索词或状态筛选后再试。
          </UiEmpty>
        </template>
        <template #name="{ record }">
          <button type="button" class="node-select" @click.stop="emit('select', record.id)">
            <span class="node-name">
              {{ record.name || record.snapshot?.hostname || '未命名节点' }}
            </span>
            <UiTag
              v-if="record.id === selectedId"
              color="arcoblue"
              size="small"
            >
              当前
            </UiTag>
          </button>
          <div class="hint">
            {{ record.os }}/{{ record.arch }} · agent {{ record.agent_version || '—' }}
          </div>
        </template>
        <template #status="{ record }">
          <UiTag :color="record.status === 'online' ? 'green' : 'gray'" size="small">
            {{ record.status === 'online' ? '在线' : '离线' }}
          </UiTag>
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
  </UiCard>
</template>

<style scoped>
.node-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-16);
}

.node-search {
  width: 320px;
}

.node-status {
  width: 140px;
}

.node-table-scroll {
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

:deep(.node-row-active > td) {
  background: var(--color-fill-1);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-family-code);
}

@media (max-width: 720px) {
  .node-search,
  .node-status {
    width: 100%;
  }
}
</style>
