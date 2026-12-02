<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { DockerContainer } from '../../../api/docker'
import { EmptyState, StatusTag, UiButton, UiTable } from '../../../components/ui'
import {
  composeName,
  containerState,
  healthLabel,
  healthTone,
  portsText,
  shortID,
  stateTone,
} from '../format'

defineProps<{
  containers: DockerContainer[]
  loading: boolean
  busyId: string
  filtered?: boolean
}>()
const emit = defineEmits<{
  (e: 'inspect', container: DockerContainer): void
  (e: 'logs', container: DockerContainer): void
  (e: 'more', container: DockerContainer): void
  (e: 'lifecycle', container: DockerContainer, action: 'start' | 'stop'): void
  (e: 'reset'): void
}>()

const desktopColumns = [
  { title: '容器', slotName: 'name', width: 260 },
  { title: '镜像', slotName: 'image', width: 210 },
  { title: '状态', slotName: 'state', width: 160 },
  { title: '端口', slotName: 'ports', width: 220 },
  { title: 'Compose', slotName: 'compose', width: 160 },
  { title: '操作', slotName: 'actions', width: 200, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '容器', slotName: 'name', width: 144 },
  { title: '状态', slotName: 'state', width: 88 },
  { title: '操作', slotName: 'actions', width: 84, fixed: 'right' as const },
]

const compact = ref(false)
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 316 : 1220))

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
</script>

<template>
  <UiTable
    :columns="columns"
    :data="containers"
    :loading="loading"
    :pagination="false"
    :bordered="false"
    :scroll="{ x: '100%', minWidth: scrollX }"
    row-key="id"
    stripe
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
      <button type="button" class="name" @click="emit('inspect', record)">
        <span class="mono">{{ record.name || shortID(record.id) }}</span>
        <span v-if="compact" class="id mono" :title="record.image">{{ record.image || '—' }}</span>
        <span v-else class="id mono">{{ shortID(record.id) }}</span>
      </button>
      <StatusTag v-if="record.managed && !compact" tone="info" :text="`应用 ${record.app_id || '托管'}`" class="origin" />
    </template>

    <template #image="{ record }">
      <span class="mono image" :title="record.image">{{ record.image || '—' }}</span>
    </template>

    <template #state="{ record }">
      <div class="state">
        <StatusTag
          :tone="stateTone(record.state)"
          :text="containerState(record.state).label"
          dot
        />
        <StatusTag
          v-if="record.health && !compact"
          :tone="healthTone(record.health)"
          :text="healthLabel(record.health)"
        />
        <span v-if="record.restart_count && !compact" class="hint">
          重启 {{ record.restart_count }} 次
        </span>
      </div>
    </template>

    <template #ports="{ record }">
      <div v-if="portsText(record.ports).length" class="ports">
        <code v-for="port in portsText(record.ports)" :key="port" class="mono">{{ port }}</code>
      </div>
      <span v-else class="hint">未发布端口</span>
    </template>

    <template #compose="{ record }">
      <span v-if="record.compose_project" class="hint">{{ composeName(record) }}</span>
      <span v-else class="hint">—</span>
    </template>

    <template #actions="{ record }">
      <UiButton
        v-if="compact"
        size="small"
        @click="emit('more', record)"
      >
        管理
      </UiButton>
      <div v-else class="actions">
        <UiButton
          v-if="isRunning(record)"
          size="small"
          :loading="busyId === record.id"
          @click="emit('lifecycle', record, 'stop')"
        >
          停止
        </UiButton>
        <UiButton
          v-else
          size="small"
          type="primary"
          :loading="busyId === record.id"
          @click="emit('lifecycle', record, 'start')"
        >
          启动
        </UiButton>
        <UiButton size="small" @click="emit('logs', record)">日志</UiButton>
        <UiButton size="small" @click="emit('more', record)">更多</UiButton>
      </div>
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
.image,
.hint {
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
.ports,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.ports {
  flex-direction: column;
  align-items: flex-start;
}

.actions {
  gap: var(--sp-4);
  flex-wrap: nowrap;
}

.mono {
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
}

</style>
