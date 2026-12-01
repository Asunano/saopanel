<script setup lang="ts">
import type { DockerContainer } from '../../../api/docker'
import { UiButton, UiEmpty, UiTable, UiTag } from '../../../components/ui'
import {
  composeName,
  containerState,
  healthLabel,
  portsText,
  shortID,
} from '../format'

defineProps<{
  containers: DockerContainer[]
  loading: boolean
  busyId: string
}>()
const emit = defineEmits<{
  (e: 'inspect', container: DockerContainer): void
  (e: 'logs', container: DockerContainer): void
  (e: 'more', container: DockerContainer): void
  (e: 'lifecycle', container: DockerContainer, action: 'start' | 'stop'): void
}>()

const columns = [
  { title: '容器', slotName: 'name', width: 260 },
  { title: '镜像', slotName: 'image', width: 210 },
  { title: '状态', slotName: 'state', width: 160 },
  { title: '端口', slotName: 'ports', width: 230 },
  { title: 'Compose', slotName: 'compose', width: 180 },
  { title: '操作', slotName: 'actions', width: 200, fixed: 'right' as const },
]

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
    :scroll="{ x: '100%', minWidth: 1240 }"
    row-key="id"
    stripe
  >
    <template #empty>
      <UiEmpty description="没有符合条件的容器">
        <p class="hint">
          清空搜索或状态筛选后再试；也可以在宿主机启动容器后点击刷新。
        </p>
      </UiEmpty>
    </template>

    <template #name="{ record }">
      <button type="button" class="name" @click="emit('inspect', record)">
        <span class="mono">{{ record.name || shortID(record.id) }}</span>
        <span class="id mono">{{ shortID(record.id) }}</span>
      </button>
      <UiTag v-if="record.managed" color="arcoblue" size="small" class="origin">
        应用 {{ record.app_id || '托管' }}
      </UiTag>
    </template>

    <template #image="{ record }">
      <span class="mono image" :title="record.image">{{ record.image || '—' }}</span>
    </template>

    <template #state="{ record }">
      <div class="state">
        <UiTag :color="containerState(record.state).color" size="small">
          {{ containerState(record.state).label }}
        </UiTag>
        <span v-if="record.health" class="hint">{{ healthLabel(record.health) }}</span>
        <span v-if="record.restart_count" class="hint">重启 {{ record.restart_count }} 次</span>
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
      <div class="actions">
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
