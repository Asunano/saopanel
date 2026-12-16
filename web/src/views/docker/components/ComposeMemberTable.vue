<script setup lang="ts">
// One compose project's members (P10 T10). The row answers "what is running,
// where is it published, and how do I get in": short id, ports, and the same
// terminal/log dialogs the container tab uses. It owns no compose action.
import { ref } from 'vue'
import type { DockerComposeContainer, DockerContainer } from '../../../api/docker'
import { UiButton, UiTag, statusColor } from '../../../components/ui'
import { containerState, healthLabel, healthTone, portsText, shortID, stateTone } from '../format'
import ContainerLogsModal from './ContainerLogsModal.vue'
import ContainerTerminalModal from './ContainerTerminalModal.vue'

defineProps<{ members: DockerComposeContainer[] }>()

const logsVisible = ref(false)
const terminalVisible = ref(false)
const target = ref<DockerContainer | null>(null)

// The dialogs take the container projection; a compose member is a subset of
// it, so the adapter fills the fields the dialogs never read.
function asContainer(member: DockerComposeContainer): DockerContainer {
  return {
    id: member.id,
    name: member.name,
    image: '',
    state: member.state,
    managed: member.managed,
    app_id: member.app_id,
    health: member.health,
  }
}

function openLogs(member: DockerComposeContainer) {
  target.value = asContainer(member)
  logsVisible.value = true
}

function openTerminal(member: DockerComposeContainer) {
  target.value = asContainer(member)
  terminalVisible.value = true
}

function ports(member: DockerComposeContainer): string[] {
  return portsText(member.ports)
}
</script>

<template>
  <div class="members">
    <p v-if="!members.length" class="hint">项目还没有容器。应用文件后成员会出现在这里。</p>
    <div v-for="member in members" :key="member.id" class="member">
      <UiTag size="small" :color="statusColor(stateTone(member.state))">
        {{ containerState(member.state).label }}
      </UiTag>
      <span class="service">{{ member.service || '未标记服务' }}</span>
      <span class="name mono" :title="member.id">{{ member.name }}</span>
      <span class="id mono">{{ shortID(member.id) }}</span>
      <UiTag v-if="member.health" size="small" :color="statusColor(healthTone(member.health))">
        {{ healthLabel(member.health) }}
      </UiTag>
      <div v-if="ports(member).length" class="ports">
        <UiTag v-for="port in ports(member)" :key="port" size="small">{{ port }}</UiTag>
      </div>
      <span v-else class="hint">未发布端口</span>
      <span class="spacer" />
      <UiButton size="mini" :disabled="member.state !== 'running'" @click="openTerminal(member)">
        终端
      </UiButton>
      <UiButton size="mini" @click="openLogs(member)">日志</UiButton>
    </div>

    <ContainerLogsModal v-model:visible="logsVisible" :container="target" />
    <ContainerTerminalModal
      :visible="terminalVisible"
      :container="target"
      @update:visible="terminalVisible = $event"
    />
  </div>
</template>

<style scoped>
.members {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.member {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
  padding: var(--sp-8) 0;
  border-bottom: 1px solid var(--color-border-1);
}

.member:last-child {
  border-bottom: 0;
}

.service {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.name {
  overflow: hidden;
  max-width: 220px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.id {
  color: var(--color-text-3);
}

.ports {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.spacer {
  flex: 1 1 auto;
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .name {
    max-width: 100%;
  }
}
</style>
