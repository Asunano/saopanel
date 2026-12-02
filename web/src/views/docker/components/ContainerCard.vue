<script setup lang="ts">
import type { DockerContainer } from '../../../api/docker'
import { StatusTag, UiButton } from '../../../components/ui'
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

defineProps<{
  container: DockerContainer
  busy: boolean
}>()
const emit = defineEmits<{
  (e: 'inspect', container: DockerContainer): void
  (e: 'logs', container: DockerContainer): void
  (e: 'more', container: DockerContainer): void
  (e: 'lifecycle', container: DockerContainer, action: 'start' | 'stop'): void
}>()

function isRunning(container: DockerContainer): boolean {
  return (
    container.state === 'running' ||
    container.state === 'restarting' ||
    container.state === 'paused'
  )
}
</script>

<template>
  <article class="container-card">
    <header class="head">
      <button type="button" class="name" :title="container.name" @click="emit('inspect', container)">
        {{ container.name || shortID(container.id) }}
      </button>
      <StatusTag
        :tone="stateTone(container.state)"
        :text="containerState(container.state).label"
        dot
      />
    </header>

    <div class="meta">
      <span class="mono">{{ shortID(container.id) }}</span>
      <StatusTag
        v-if="container.managed"
        tone="info"
        :text="`应用 ${container.app_id || '托管'}`"
      />
      <StatusTag
        v-if="container.health"
        :tone="healthTone(container.health)"
        :text="healthLabel(container.health)"
      />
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
      <UiButton
        v-if="isRunning(container)"
        size="small"
        :loading="busy"
        @click="emit('lifecycle', container, 'stop')"
      >
        停止
      </UiButton>
      <UiButton
        v-else
        size="small"
        type="primary"
        :loading="busy"
        @click="emit('lifecycle', container, 'start')"
      >
        启动
      </UiButton>
      <UiButton size="small" @click="emit('logs', container)">日志</UiButton>
      <UiButton size="small" @click="emit('more', container)">更多</UiButton>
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
  font-family: var(--font-family-code);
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

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}
</style>
