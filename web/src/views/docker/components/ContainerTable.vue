<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { DockerContainer } from '../../../api/docker'
import {
  EmptyState,
  RowActions,
  UiTable,
  UiTag,
  statusColor,
  type RowActionItem,
} from '../../../components/ui'
import {
  composeName,
  containerState,
  healthLabel,
  healthTone,
  portsText,
  shortID,
  stateTone,
} from '../format'

const props = defineProps<{
  containers: DockerContainer[]
  loading: boolean
  busyId: string
  busyName?: string
  actionsLocked?: boolean
  filtered?: boolean
  selectedKeys?: (string | number)[]
}>()
const emit = defineEmits<{
  (e: 'update:selectedKeys', keys: (string | number)[]): void
  (e: 'action', container: DockerContainer, key: string): void
  (e: 'reset'): void
}>()

const selected = computed({
  get: () => props.selectedKeys ?? [],
  set: (keys: (string | number)[]) => emit('update:selectedKeys', keys),
})
// Selection is per-container id; the checkbox column stays outside the fixed
// action column so it cannot be clipped by the horizontal scroll.
const rowSelection = {
  type: 'checkbox' as const,
  showCheckedAll: true,
  onlyCurrent: false,
}

const desktopColumns = [
  { title: '容器', slotName: 'name', width: 260 },
  { title: '镜像', slotName: 'image', width: 210 },
  { title: '状态', slotName: 'state', width: 160 },
  { title: '端口', slotName: 'ports', width: 220 },
  { title: 'Compose', slotName: 'compose', width: 160 },
  { title: '操作', slotName: 'actions', width: 112, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '容器', slotName: 'name', width: 144 },
  { title: '状态', slotName: 'state', width: 88 },
  { title: '操作', slotName: 'actions', width: 112, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 344 : 1140))

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

function isRunning(container: DockerContainer): boolean {
  return (
    container.state === 'running' ||
    container.state === 'restarting' ||
    container.state === 'paused'
  )
}

function actionItems(container: DockerContainer): RowActionItem[] {
  const running = isRunning(container)
  const locked = props.actionsLocked === true
  const hint = locked
    ? props.busyId === container.id
      ? '正在操作该容器，请等待完成'
      : `正在操作 ${props.busyName || '其他容器'}，请等待完成`
    : undefined
  const item = (key: string, label: string): RowActionItem => ({
    key,
    label,
    disabled: locked,
    title: hint,
  })
  return [
    item('inspect', '查看详情'),
    item('logs', '查看日志'),
    item('stats', '资源占用'),
    // Export stops the container it packs, so it sits after the read-only
    // actions and before the lifecycle pair it briefly shares.
    item('backup', '备份容器'),
    item(running ? 'stop' : 'start', running ? '停止' : '启动'),
    item('restart', '重启'),
    item('rename', '重命名'),
    {
      key: 'terminal',
      label: '容器终端',
      disabled: locked || container.state !== 'running',
      title: container.state !== 'running' ? '容器未运行，无法打开终端' : hint,
    },
    {
      key: 'remove',
      label: '删除',
      danger: true,
      dividerBefore: true,
      disabled: locked,
      title: hint,
    },
  ]
}

function onAction(container: DockerContainer, key: string) {
  emit('action', container, key)
}
</script>

<template>
  <UiTable
    :columns="columns"
    :data="containers"
    :loading="loading"
    :pagination="false"
    :scroll="{ x: '100%', minWidth: scrollX }"
    row-key="id"
    stripe
    size="small"
    v-model:selected-keys="selected"
    :row-selection="rowSelection"
  >
    <template #empty>
      <EmptyState
        :kind="filtered ? 'filtered' : 'empty'"
        :title="filtered ? '没有匹配的容器' : '还没有容器'"
        :reason="filtered ? '当前搜索或状态筛选下没有容器。' : 'Docker daemon 可用，但本机还没有容器。'"
        :next="filtered ? '清除筛选后重新加载。' : '启动容器后刷新列表。'"
        :cta="filtered ? '清除筛选' : '刷新'"
        @action="emit('reset')"
      />
    </template>

    <template #name="{ record }">
      <button type="button" class="name" @click="onAction(record, 'inspect')">
        <span class="mono">{{ record.name || shortID(record.id) }}</span>
        <span v-if="compact" class="id mono" :title="record.image">{{ record.image || '—' }}</span>
        <span v-else class="id mono">{{ shortID(record.id) }}</span>
      </button>
      <UiTag v-if="record.managed && !compact" size="small" color="arcoblue" class="origin">
        {{ `应用 ${record.app_id || '托管'}` }}
      </UiTag>
    </template>

    <template #image="{ record }">
      <span class="mono image" :title="record.image">{{ record.image || '—' }}</span>
    </template>

    <template #state="{ record }">
      <div class="state">
        <UiTag size="small" :color="statusColor(stateTone(record.state))">
          {{ containerState(record.state).label }}
        </UiTag>
        <UiTag v-if="record.health && !compact" size="small" :color="statusColor(healthTone(record.health))">
          {{ healthLabel(record.health) }}
        </UiTag>
        <span v-if="record.restart_count && !compact" class="hint">
          重启 {{ record.restart_count }} 次
        </span>
      </div>
    </template>

    <template #ports="{ record }">
      <div v-if="portsText(record.ports).length" class="ports">
        <span v-for="port in portsText(record.ports)" :key="port" class="port-pill mono" :title="port">
          {{ port }}
        </span>
      </div>
      <span v-else class="hint">未发布端口</span>
    </template>

    <template #compose="{ record }">
      <span v-if="record.compose_project" class="hint">{{ composeName(record) }}</span>
      <span v-else class="hint">—</span>
    </template>

    <template #actions="{ record }">
      <RowActions
        :actions="actionItems(record)"
        :max-visible="0"
        trigger-text="操作"
        menu-label="容器操作"
        @action="onAction(record, $event)"
      />
    </template>
  </UiTable>
</template>

<style scoped>
.name {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: 0;
  border: 0;
  background: none;
  color: rgb(var(--primary-6));
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.name:hover .mono:first-child {
  text-decoration: underline;
}

.id,
.image {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.id {
  max-width: 190px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.origin {
  margin-top: var(--sp-4);
}

.image {
  display: inline-block;
  max-width: 190px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.state,
.ports {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.ports {
  flex-wrap: wrap;
  align-items: flex-start;
}

.port-pill {
  display: inline-flex;
  max-width: 100%;
  padding: 0 var(--sp-8);
  border: 1px solid rgba(var(--primary-6), 0.24);
  border-radius: var(--border-radius-medium);
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
  line-height: 1.6;
  overflow-wrap: anywhere;
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
}

</style>
