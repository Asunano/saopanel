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
  if (!node) return '受管机器启动 agent 后会自动连到面板；这里随即显示节点和资源状态。'
  return `${node.os}/${node.arch} · agent ${node.agent_version || '—'} · 已运行 ${uptime(node.snapshot?.uptime_sec)}`
})
</script>

<template>
  <section class="host-bar" :class="{ 'is-empty': !primary }">
    <div class="host-main">
      <span
        class="host-dot"
        :class="{ live: online, offline: primary && !online }"
        aria-hidden="true"
      />
      <div class="host-text">
        <div class="host-line">
          <strong>{{ headline }}</strong>
          <StatusTag
            v-if="primary"
            :tone="online ? 'success' : 'warning'"
            :text="online ? '在线' : '离线'"
            dot
          />
          <StatusTag v-else tone="neutral" text="未接入" />
        </div>
        <p class="host-copy">{{ copy }}</p>
      </div>
    </div>

    <dl class="host-facts">
      <div>
        <dt>在线节点</dt>
        <dd>{{ onlineCount }} / {{ nodeCount }}</dd>
      </div>
      <div>
        <dt>面板</dt>
        <dd>{{ health?.ok ? '正常' : health ? '异常' : '—' }}</dd>
      </div>
      <div>
        <dt>版本</dt>
        <dd class="mono">{{ version }}</dd>
      </div>
      <div>
        <dt>更新</dt>
        <dd>{{ refreshedAt || '—' }}</dd>
      </div>
      <UiButton size="small" @click="emit('open-nodes')">
        {{ primary ? '节点与接入' : '查看接入方式' }}
      </UiButton>
    </dl>
  </section>
</template>

<style scoped>
.host-bar {
  display: flex;
  min-height: var(--row-height);
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-12) var(--sp-24);
  padding: var(--sp-12) var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.host-bar.is-empty {
  border-style: dashed;
}

.host-main,
.host-line,
.host-facts {
  display: flex;
  align-items: center;
}

.host-main {
  min-width: 0;
  flex: 1 1 420px;
  gap: var(--sp-12);
}

.host-line {
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.host-line strong {
  overflow: hidden;
  font-size: var(--fs-section);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-text {
  min-width: 0;
}

.host-copy {
  margin: var(--sp-4) 0 0;
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-dot {
  width: 8px;
  height: 8px;
  flex: 0 0 8px;
  border-radius: var(--border-radius-round);
  background: var(--color-text-3);
}

.host-dot.live {
  background: rgb(var(--success-6));
  box-shadow: 0 0 0 4px rgba(var(--success-6), 0.14);
}

.host-dot.offline {
  background: rgb(var(--warning-6));
}

.host-facts {
  flex: 1 1 auto;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8) var(--sp-16);
  margin: 0;
}

.host-facts div {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.host-facts dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.host-facts dd {
  margin: 0;
  font-size: var(--fs-hint);
  font-weight: 600;
}

.mono {
  font-family: var(--font-family-code);
}

@media (max-width: 1080px) {
  .host-bar {
    align-items: flex-start;
    flex-direction: column;
  }

  .host-facts {
    justify-content: flex-start;
  }
}

@media (max-width: 720px) {
  .host-main {
    flex-basis: auto;
  }

  .host-copy {
    white-space: normal;
  }
}
</style>
