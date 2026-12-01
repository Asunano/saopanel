<script setup lang="ts">
import { computed } from 'vue'
import type { DockerStatus } from '../../../api/docker'
import { StatusTag } from '../../../components/ui'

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
  <section class="status-bar" aria-label="Docker 运行状态">
    <div class="identity">
      <span class="pulse" :class="state.pulse" aria-hidden="true" />
      <strong>Docker Engine</strong>
      <StatusTag
        :tone="state.color === 'green' ? 'success' : state.color === 'red' ? 'danger' : 'neutral'"
        :text="state.label"
        dot
      />
      <span v-if="status.version" class="version">v{{ status.version }}</span>
      <span v-if="status.api_version" class="hint">API {{ status.api_version }}</span>
    </div>

    <details class="overview" open>
      <summary>资源概览</summary>
      <div class="metrics">
        <span class="metric">
          <strong>{{ status.containers_running }}</strong>
          <span>运行中</span>
        </span>
        <span class="metric">
          <strong>{{ status.containers_total }}</strong>
          <span>容器</span>
        </span>
        <span class="metric">
          <strong>{{ status.images }}</strong>
          <span>镜像</span>
        </span>
        <span class="metric">
          <strong>{{ status.compose_projects }}</strong>
          <span>Compose</span>
        </span>
      </div>
    </details>

    <div class="where">
      <span v-if="status.node_id" class="hint">节点 <span class="mono">{{ status.node_id }}</span></span>
      <span v-if="status.socket" class="hint mono">{{ status.socket }}</span>
    </div>
  </section>
</template>

<style scoped>
.status-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-12) var(--sp-24);
  padding: var(--sp-12) var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-bg-2);
}

.identity,
.metrics,
.metric,
.where {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.identity {
  min-width: 260px;
}

.overview {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.overview summary {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  cursor: pointer;
  list-style: none;
}

.overview summary::-webkit-details-marker {
  display: none;
}

.pulse {
  width: 8px;
  height: 8px;
  flex: 0 0 8px;
  border-radius: 50%;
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
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

.metrics {
  gap: var(--sp-16);
}

.metric {
  gap: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.metric strong {
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-variant-numeric: tabular-nums;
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
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

@media (max-width: 720px) {
  .status-bar,
  .metrics {
    align-items: flex-start;
  }

  .metrics {
    width: 100%;
  }

  .overview {
    width: 100%;
    flex-basis: 100%;
  }

  .where {
    margin-left: 0;
  }
}
</style>
