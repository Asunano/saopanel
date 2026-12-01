<script setup lang="ts">
import type { FirewallStatus } from '../../../api/security'
import { UiAlert, UiCard, UiTag } from '../../../components/ui'

defineProps<{ firewall: FirewallStatus }>()

function colour(value: string): string {
  if (value === 'active') return 'green'
  if (value === 'inactive') return 'gray'
  return 'orange'
}

function text(value: string): string {
  if (value === 'active') return '运行中'
  if (value === 'inactive') return '未启用'
  return '未知'
}
</script>

<template>
  <UiCard :bordered="false" title="防火墙">
    <UiAlert v-if="firewall.protection !== 'active'" type="warning" title="未确认到可写的 ufw 防火墙">
      {{
        firewall.reason ||
        '当前只支持 ufw ≥ 0.35 的受管规则；firewall-cmd/nft/iptables 只读检测，不提供写操作。'
      }}
    </UiAlert>
    <div class="backend-list">
      <article v-for="backend in firewall.backends" :key="backend.name" class="backend">
        <div class="backend-head">
          <strong>{{ backend.name }}</strong>
          <UiTag size="small" :color="backend.installed ? 'blue' : 'gray'">
            {{ backend.installed ? '已安装' : '未安装' }}
          </UiTag>
          <UiTag size="small" :color="backend.enabled ? 'green' : 'gray'">
            开机启用 {{ backend.enabled ? '是' : '否' }}
          </UiTag>
          <UiTag size="small" :color="colour(backend.active)">
            {{ text(backend.active) }}
          </UiTag>
        </div>
        <div v-if="backend.binary" class="hint mono">{{ backend.binary }}</div>
        <p class="hint">{{ backend.detail }}</p>
      </article>
    </div>
  </UiCard>
</template>

<style scoped>
.backend-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.backend {
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-fill-1);
}

.backend-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.backend p {
  margin: var(--sp-4) 0 0;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
