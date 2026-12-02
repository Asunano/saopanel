<script setup lang="ts">
import { computed } from 'vue'
import type { Health, NodeView } from '../../api'
import { StatusTag, UiButton } from '../../components/ui'
import { uptime } from './format'

const props = withDefaults(
  defineProps<{
    primary?: NodeView
    health?: Health | null
    onlineCount: number
    nodeCount: number
    refreshedAt?: string
  }>(),
  { health: null, refreshedAt: '' },
)
const emit = defineEmits<{ (e: 'open-nodes'): void }>()

const online = computed(() => props.primary?.status === 'online')
const version = computed(() => {
  if (!props.health) return '—'
  return props.health.commit ? `${props.health.version} (${props.health.commit.slice(0, 7)})` : props.health.version
})
const headline = computed(
  () => props.primary?.name || props.primary?.snapshot?.hostname || '等待节点接入',
)
const copy = computed(() => {
  const node = props.primary
  if (!node) return '受管机器启动 agent 后会自动连到面板'
  return `${node.os}/${node.arch} · agent ${node.agent_version || '—'} · 已运行 ${uptime(node.snapshot?.uptime_sec)}`
})
</script>

<template>
  <section class="host-inline" :class="{ 'is-empty': !primary }" :title="copy">
    <span
      class="host-dot"
      :class="{ live: online, offline: primary && !online }"
      aria-hidden="true"
    />
    <strong class="host-name">{{ headline }}</strong>
    <StatusTag
      v-if="primary"
      :tone="online ? 'success' : 'warning'"
      :text="online ? '在线' : '离线'"
      dot
    />
    <StatusTag v-else tone="neutral" text="未接入" />
    <span class="host-meta">{{ onlineCount }} / {{ nodeCount }} 节点</span>
    <span class="host-panel">
      面板{{ health?.ok ? '正常' : health ? '异常' : '状态未知' }}
      <span class="host-version mono"> · {{ version }}</span>
    </span>
    <span v-if="refreshedAt" class="host-meta">更新于 {{ refreshedAt }}</span>
    <UiButton size="small" type="text" @click="emit('open-nodes')">
      {{ primary ? '节点详情' : '查看接入' }}
    </UiButton>
  </section>
</template>

<style scoped>
.host-inline {
  display: flex;
  min-width: 0;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-4) var(--sp-8);
  padding: 0 var(--sp-4);
}

.host-name {
  max-width: var(--size-220);
  overflow: hidden;
  font-size: var(--fs-body);
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-meta,
.host-panel {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

.host-panel + .host-meta {
  padding-left: var(--sp-8);
  border-left: 1px solid var(--color-border-2);
}

.host-version {
  color: var(--color-text-3);
}

.host-dot {
  width: var(--sp-8);
  height: var(--sp-8);
  flex: 0 0 8px;
  border-radius: var(--border-radius-round);
  background: var(--color-text-3);
}

.host-dot.live {
  background: rgb(var(--success-6));
  box-shadow: var(--shadow-status-ring);
}

.host-dot.offline {
  background: rgb(var(--warning-6));
}

.mono {
  font-family: var(--font-mono);
}

@media (max-width: 1280px) {
  .host-panel {
    display: none;
  }
}

@media (max-width: 720px) {
  .host-inline {
    justify-content: flex-start;
  }

  .host-name {
    max-width: var(--size-150);
  }

  .host-panel + .host-meta {
    display: none;
  }
}
</style>
