<script setup lang="ts">
// Single-node chrome: the topbar names the node the panel is managing. The
// multi-node selector belongs to the dedicated multi-node page and is not
// shown here.
import { computed } from 'vue'
import { UiIcon, UiTag, statusColor } from './ui'
import { currentNode, nodeState } from '../composables/useNodeContext'

const label = computed(() => currentNode.value?.name || nodeState.nodeId || '当前节点')
const status = computed(() => currentNode.value?.status ?? '')
const issue = computed(() => nodeState.error || '')
</script>

<template>
  <div
    class="node-chip"
    :class="{ 'node-chip-error': !!issue }"
    :title="issue || `当前节点：${label}`"
    role="status"
  >
    <UiIcon name="cpu" :size="14" />
    <span class="node-chip-label">{{ label }}</span>
    <UiTag v-if="status" size="small" :color="statusColor(status === 'online' ? 'success' : 'neutral')">
      {{ status === 'online' ? '在线' : '离线' }}
    </UiTag>
  </div>
</template>

<style scoped>
.node-chip {
  display: inline-flex;
  min-width: 0;
  min-height: var(--control-height-sm);
  max-width: var(--size-260);
  align-items: center;
  gap: var(--sp-4);
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font-size: var(--fs-hint);
}

.node-chip-error {
  border-color: rgb(var(--warning-6));
}

.node-chip-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 720px) {
  .node-chip {
    max-width: var(--size-150);
  }
}
</style>
