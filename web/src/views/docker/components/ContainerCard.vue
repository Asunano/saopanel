<script setup lang="ts">
import type { DockerContainer } from '../../../api/docker'
import { RowActions, UiTag, statusColor, type RowActionItem } from '../../../components/ui'
import {
  composeName,
  containerState,
  formatUnix,
  healthLabel,
  healthTone,
  portsText,
  shortID,
  stateTone,
} from '../format'

const props = defineProps<{
  container: DockerContainer
  busy: boolean
  busyName?: string
  actionsLocked?: boolean
}>()
const emit = defineEmits<{
  (e: 'action', container: DockerContainer, key: string): void
}>()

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
    ? props.busy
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
  <article class="container-card">
    <header class="head">
      <button type="button" class="name" :title="container.name" @click="onAction(container, 'inspect')">
        {{ container.name || shortID(container.id) }}
      </button>
      <UiTag size="small" :color="statusColor(stateTone(container.state))">
        {{ containerState(container.state).label }}
      </UiTag>
    </header>

    <div class="meta">
      <span class="mono">{{ shortID(container.id) }}</span>
      <UiTag v-if="container.managed" size="small" color="arcoblue">
        {{ `应用 ${container.app_id || '托管'}` }}
      </UiTag>
      <UiTag v-if="container.health" size="small" :color="statusColor(healthTone(container.health))">
        {{ healthLabel(container.health) }}
      </UiTag>
    </div>

    <dl class="facts">
      <div class="fact">
        <dt>镜像</dt>
        <dd class="mono" :title="container.image">{{ container.image || '—' }}</dd>
      </div>
      <div class="fact">
        <dt>端口</dt>
        <dd v-if="portsText(container.ports).length" class="ports">
          <code v-for="port in portsText(container.ports)" :key="port" class="mono">
            {{ port }}
          </code>
        </dd>
        <dd v-else class="hint">未发布端口</dd>
      </div>
      <div class="fact">
        <dt>创建</dt>
        <dd>{{ formatUnix(container.created) }}</dd>
      </div>
      <div v-if="container.compose_project" class="fact">
        <dt>Compose</dt>
        <dd class="mono">{{ composeName(container) }}</dd>
      </div>
      <div v-if="container.restart_count" class="fact">
        <dt>重启</dt>
        <dd>{{ container.restart_count }} 次</dd>
      </div>
    </dl>

    <footer class="actions">
      <RowActions
        :actions="actionItems(container)"
        :max-visible="0"
        trigger-text="操作"
        menu-label="容器操作"
        @action="onAction(container, $event)"
      />
    </footer>
  </article>
</template>

<style scoped>
.container-card {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-1);
}

.head,
.meta,
.actions,
.ports {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.head {
  justify-content: space-between;
}

.name {
  min-width: 0;
  flex: 1 1 auto;
  overflow: hidden;
  padding: 0;
  border: 0;
  background: none;
  color: rgb(var(--primary-6));
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-body);
  font-weight: 600;
  text-align: left;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.name:hover {
  text-decoration: underline;
}

.meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.facts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
}

.fact {
  display: flex;
  min-width: 0;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
}

.fact dt {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.fact dd {
  min-width: 0;
  margin: 0;
  overflow: hidden;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.fact dd.mono {
  font-family: var(--font-mono);
}

.ports {
  justify-content: flex-end;
  overflow: visible;
  white-space: normal;
}

.ports code {
  font-size: var(--fs-hint);
}

.actions {
  justify-content: flex-end;
  margin-top: auto;
  padding-top: var(--sp-8);
  border-top: 1px solid var(--color-border-1);
}


.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}
</style>
