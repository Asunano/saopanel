<script setup lang="ts">
// One card per detected backend. The inventory always emits all five rows, so
// a host without ufw still renders iptables/ip6tables instead of an empty
// warning. "installed" and "active" are separate facts here on purpose: a
// binary can exist while nothing is enforced.
import { computed } from 'vue'
import type { FirewallInventoryBackend } from '../../../api/security'
import { UiTag, statusColor } from '../../../components/ui'
import {
  backendDetail,
  backendLabel,
  backendRank,
  familyLabel,
  persistenceLabel,
} from '../firewall-format'

const props = defineProps<{ backends: FirewallInventoryBackend[] }>()

const rows = computed(() =>
  [...props.backends].sort((a, b) => backendRank(a.name) - backendRank(b.name)),
)
</script>

<template>
  <section class="backends" aria-label="防火墙后端">
    <h3 class="section-title">后端探测</h3>
    <div class="backend-grid">
      <article
        v-for="backend in rows"
        :key="backend.name"
        class="backend"
        :class="{ 'is-active': backend.active }"
      >
        <header class="backend-head">
          <strong>{{ backendLabel(backend.name) }}</strong>
          <span class="hint">{{ familyLabel(backend.family) }}</span>
          <UiTag size="small" :color="statusColor(backend.active ? 'success' : 'neutral')">
            {{ backend.active ? '生效' : '未生效' }}
          </UiTag>
        </header>
        <div class="tags">
          <UiTag size="small" :color="statusColor(backend.installed ? 'info' : 'neutral')">
            {{ backend.installed ? '已安装' : '未安装' }}
          </UiTag>
          <UiTag size="small" :color="statusColor(backend.service_enabled ? 'success' : 'neutral')">
            {{ `开机自启 ${backend.service_enabled ? '是' : '否'}` }}
          </UiTag>
          <UiTag
            v-if="backend.service"
            size="small"
            :color="statusColor(backend.service_active ? 'success' : 'neutral')"
          >
            {{ `服务 ${backend.service_active ? '运行中' : '未运行'}` }}
          </UiTag>
        </div>
        <dl class="facts">
          <div>
            <dt>版本</dt>
            <dd class="mono">{{ backend.version || '—' }}</dd>
          </div>
          <div>
            <dt>实现</dt>
            <dd>{{ backend.implementation || '—' }}</dd>
          </div>
          <div>
            <dt>持久化</dt>
            <dd>{{ persistenceLabel(backend.persistence) }}</dd>
          </div>
          <div>
            <dt>规则</dt>
            <dd>{{ backend.rule_count }} 条</dd>
          </div>
        </dl>
        <p class="detail">{{ backendDetail(backend) }}</p>
      </article>
    </div>
  </section>
</template>

<style scoped>
.backends {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  min-width: 0;
}

.section-title {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-body);
  font-weight: 600;
}

.backend-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(240px, 100%), 1fr));
  gap: var(--sp-12);
}

.backend {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.backend.is-active {
  border-color: rgba(var(--success-6), 0.36);
}

.backend-head,
.tags {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.backend-head strong {
  font-size: var(--fs-body);
}

.facts {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-8);
  margin: 0;
}

.facts div {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.facts dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.facts dd {
  margin: 0;
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-size: var(--fs-hint);
}

.detail {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
