<script setup lang="ts">
import { computed } from 'vue'
import type { DockerStatus } from '../../../api/docker'
import { UiCard, UiTag, statusColor } from '../../../components/ui'

const props = defineProps<{ status: DockerStatus }>()

const state = computed(() => {
  if (!props.status.enabled) {
    return { label: '已关闭', color: 'gray', pulse: 'disabled' }
  }
  if (!props.status.available) {
    return { label: '不可用', color: 'red', pulse: 'off' }
  }
  return { label: '可用', color: 'green', pulse: 'on' }
})
</script>

<template>
  <UiCard class="status-bar" flush role="group" aria-label="Docker 运行状态">
    <div class="status-body">
      <div class="identity">
        <span class="pulse" :class="state.pulse" aria-hidden="true" />
        <strong>Docker Engine</strong>
        <UiTag
          size="small"
          :color="statusColor(state.color === 'green' ? 'success' : state.color === 'red' ? 'danger' : 'neutral')"
        >
          {{ state.label }}
        </UiTag>
        <span v-if="status.version" class="version">v{{ status.version }}</span>
        <span v-if="status.api_version" class="hint">API {{ status.api_version }}</span>
      </div>

      <div class="where">
        <span v-if="status.node_id" class="hint">节点 <span class="mono">{{ status.node_id }}</span></span>
        <span v-if="status.socket" class="hint mono">{{ status.socket }}</span>
        <span
          v-if="status.enabled"
          class="hint"
          :title="status.available ? 'daemon 可用' : status.reason || 'daemon 不可用'"
        >
          {{ status.available ? '管理已启用' : '管理已启用，daemon 不可用' }}
        </span>
      </div>
    </div>
  </UiCard>
</template>

<style scoped>
.status-bar {
  flex: 0 0 auto;
}

.status-body {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-12) var(--sp-24);
  padding: var(--sp-12) var(--sp-16);
}

.identity,
.where {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.identity {
  min-width: var(--size-260);
}

.pulse {
  width: var(--sp-8);
  height: var(--sp-8);
  flex: 0 0 8px;
  border-radius: var(--border-radius-circle);
  background: var(--color-text-4);
}

.pulse.on {
  background: rgb(var(--success-6));
}

.pulse.off {
  background: rgb(var(--danger-6));
}

.pulse.disabled {
  background: var(--color-text-4);
}

.version {
  color: var(--color-text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.where {
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-12);
  margin-left: auto;
}

.hint,
.mono {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

@media (max-width: 720px) {
  .status-body {
    align-items: flex-start;
  }

  .where {
    margin-left: 0;
  }
}
</style>
