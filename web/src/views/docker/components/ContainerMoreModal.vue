<script setup lang="ts">
import { ref } from 'vue'
import type { DockerContainer } from '../../../api/docker'
import { UiButton, UiModal, UiTag } from '../../../components/ui'
import { containerState, shortID } from '../format'
import ContainerRenameModal from './ContainerRenameModal.vue'
import ContainerTerminalModal from './ContainerTerminalModal.vue'

defineProps<{ container: DockerContainer | null }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'inspect', container: DockerContainer): void
  (e: 'logs', container: DockerContainer): void
  (e: 'stats', container: DockerContainer): void
  (e: 'lifecycle', container: DockerContainer, action: 'start' | 'stop'): void
  (e: 'restart', container: DockerContainer): void
  (e: 'remove', container: DockerContainer): void
  (e: 'renamed'): void
}>()

const terminalOpen = ref(false)

function openTerminal() {
  visible.value = false
  terminalOpen.value = true
}

// Rename needs its own form, and it belongs with the container it renames.
const renameOpen = ref(false)

function openRename() {
  visible.value = false
  renameOpen.value = true
}

function onRenamed() {
  renameOpen.value = false
  emit('renamed')
}

function isRunning(container: DockerContainer): boolean {
  return (
    container.state === 'running' ||
    container.state === 'restarting' ||
    container.state === 'paused'
  )
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="container ? `容器操作 · ${container.name}` : '容器操作'"
    :width="560"
    :footer="false"
    @cancel="visible = false"
  >
    <div v-if="container" class="target">
      <div class="head">
        <strong class="mono">{{ container.name }}</strong>
        <UiTag :color="containerState(container.state).color" size="small">
          {{ containerState(container.state).label }}
        </UiTag>
        <span class="hint mono">{{ shortID(container.id) }}</span>
      </div>
      <span class="hint mono">{{ container.image }}</span>
    </div>

    <div class="grid">
      <UiButton long @click="container && emit('inspect', container)">查看详情</UiButton>
      <UiButton long @click="container && emit('logs', container)">查看日志</UiButton>
      <UiButton long @click="container && emit('stats', container)">资源占用</UiButton>
      <UiButton
        v-if="container"
        long
        :type="isRunning(container) ? 'secondary' : 'primary'"
        @click="emit('lifecycle', container, isRunning(container) ? 'stop' : 'start')"
      >
        {{ isRunning(container) ? '停止容器' : '启动容器' }}
      </UiButton>
      <UiButton long @click="container && emit('restart', container)">重启容器</UiButton>
      <UiButton long @click="openRename">重命名容器</UiButton>
      <UiButton
        long
        :disabled="!container || container.state !== 'running'"
        @click="openTerminal"
      >
        容器终端
      </UiButton>
      <UiButton
        long
        status="danger"
        @click="container && emit('remove', container)"
      >
        删除容器
      </UiButton>
    </div>

    <p class="hint">
      列表与详情对所有容器可读；日志、资源读取和写操作受 docker.allowed_containers
      白名单约束。后端仍会再次校验白名单和 typed confirm。
    </p>

    <div class="actions">
      <UiButton @click="visible = false">关闭</UiButton>
    </div>
  </UiModal>

  <ContainerRenameModal
    v-model:visible="renameOpen"
    :container="container"
    @renamed="onRenamed"
  />

  <ContainerTerminalModal v-model:visible="terminalOpen" :container="container" />
</template>

<style scoped>
.target {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-bottom: var(--sp-16);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

.head,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: var(--sp-12) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 480px) {
  .grid {
    grid-template-columns: 1fr;
  }
}
</style>
