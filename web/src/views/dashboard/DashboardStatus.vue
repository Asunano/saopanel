<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import type { Health, NodeView } from '../../api'
import { UiButton, UiIcon } from '../../components/ui'
import { uptime } from './format'

interface DashboardQuickLink {
  path: string
  title: string
  icon: string
}

const props = withDefaults(
  defineProps<{
    primary?: NodeView
    health?: Health | null
    onlineCount: number
    nodeCount: number
    refreshedAt?: string
    quickLinks?: DashboardQuickLink[]
  }>(),
  {
    health: null,
    refreshedAt: '',
    quickLinks: () => [],
  },
)
const emit = defineEmits<{ (e: 'open-nodes'): void }>()

const online = computed(() => props.primary?.status === 'online')
const version = computed(() => {
  if (!props.health) return '—'
  const commit = props.health.commit ? ` (${props.health.commit.slice(0, 7)})` : ''
  return `${props.health.version}${commit}`
})
const headline = computed(() => {
  if (!props.primary) return '等待第一个节点接入'
  return props.primary.name || props.primary.snapshot?.hostname || '未命名节点'
})
const description = computed(() => {
  if (!props.primary) {
    return '在受管机器上启动 agent 后，节点会主动连到面板。此处随即显示主机、负载和模块状态。'
  }
  return `${props.primary.os}/${props.primary.arch} · agent ${props.primary.agent_version || '—'} · 已运行 ${uptime(props.primary.snapshot?.uptime_sec)}`
})
</script>

<template>
  <section class="status-card" :class="{ 'is-empty': !primary, 'is-offline': primary && !online }">
    <div class="status-main">
      <div class="status-line">
        <span class="status-dot" aria-hidden="true" />
        <span>{{ primary ? (online ? '节点在线' : '节点离线') : '尚未接入节点' }}</span>
        <span class="status-refresh">{{ refreshedAt ? `更新于 ${refreshedAt}` : '等待首次刷新' }}</span>
      </div>
      <h2 class="status-title">{{ headline }}</h2>
      <p class="status-copy">{{ description }}</p>

      <div class="quick-links">
        <RouterLink
          v-for="link in quickLinks"
          :key="link.path"
          class="quick-link"
          :to="link.path"
        >
          <UiIcon :name="link.icon" :size="16" />
          <span>{{ link.title }}</span>
        </RouterLink>
        <UiButton v-if="!primary" size="small" @click="emit('open-nodes')">查看接入方式</UiButton>
      </div>
    </div>

    <dl class="status-metrics">
      <div>
        <dt>在线节点</dt>
        <dd>{{ onlineCount }}<span class="metric-muted"> / {{ nodeCount }}</span></dd>
      </div>
      <div>
        <dt>面板健康</dt>
        <dd>{{ health?.ok ? '正常' : health ? '异常' : '—' }}</dd>
      </div>
      <div>
        <dt>数据库</dt>
        <dd>{{ health?.db ?? '—' }}</dd>
      </div>
      <div>
        <dt>版本</dt>
        <dd class="mono">{{ version }}</dd>
      </div>
    </dl>
  </section>
</template>

<style scoped>
.status-card {
  display: grid;
  grid-template-columns: minmax(0, 1.75fr) minmax(280px, 1fr);
  gap: var(--sp-24);
  padding: var(--sp-24);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background:
    linear-gradient(125deg, rgba(var(--primary-6), 0.1), transparent 44%),
    var(--color-bg-2);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.04);
}

.status-card.is-empty {
  border-style: dashed;
  background:
    linear-gradient(125deg, rgba(var(--primary-6), 0.06), transparent 46%),
    var(--color-bg-2);
}

.status-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.status-dot {
  width: 8px;
  height: 8px;
  border-radius: var(--border-radius-round);
  background: rgb(var(--danger-6));
}

.status-card:not(.is-empty):not(.is-offline) .status-dot {
  background: rgb(var(--success-6));
  box-shadow: 0 0 0 4px rgba(var(--success-6), 0.14);
}

.status-refresh {
  margin-left: auto;
}

.status-title {
  margin: var(--sp-8) 0 0;
  overflow-wrap: anywhere;
  font-size: var(--fs-hero);
  font-weight: 600;
  line-height: 1.25;
}

.status-copy {
  max-width: 780px;
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-body);
  line-height: 1.6;
}

.quick-links {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.quick-link {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  text-decoration: none;
  transition:
    border-color 0.16s ease,
    color 0.16s ease,
    background-color 0.16s ease;
}

.quick-link:hover {
  border-color: rgba(var(--primary-6), 0.38);
  background: var(--color-fill-1);
  color: rgb(var(--primary-6));
}

.status-metrics {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0;
  align-self: stretch;
  margin: 0;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
}

.status-metrics div {
  display: flex;
  min-width: 0;
  flex-direction: column;
  justify-content: center;
  gap: var(--sp-4);
  padding: var(--sp-12) var(--sp-16);
  border-right: 1px solid var(--color-border-2);
  border-bottom: 1px solid var(--color-border-2);
}

.status-metrics div:nth-child(2n) {
  border-right: 0;
}

.status-metrics div:nth-last-child(-n + 2) {
  border-bottom: 0;
}

.status-metrics dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.status-metrics dd {
  margin: 0;
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 600;
}

.metric-muted {
  color: var(--color-text-3);
  font-weight: 400;
}

.mono {
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

@media (max-width: 1200px) {
  .status-card {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 720px) {
  .status-card {
    gap: var(--sp-16);
    padding: var(--sp-16);
  }

  .status-refresh {
    flex-basis: 100%;
    margin-left: 0;
  }

  .status-metrics {
    grid-template-columns: minmax(0, 1fr);
  }

  .status-metrics div,
  .status-metrics div:nth-child(2n),
  .status-metrics div:nth-last-child(-n + 2) {
    border-right: 0;
    border-bottom: 1px solid var(--color-border-2);
  }

  .status-metrics div:last-child {
    border-bottom: 0;
  }
}
</style>
