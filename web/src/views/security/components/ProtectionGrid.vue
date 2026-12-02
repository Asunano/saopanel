<script setup lang="ts">
import { computed } from 'vue'
import type { SecurityBaseline } from '../../../api/security'
import { StatusTag, UiButton, UiCard, UiIcon, type StatusTone } from '../../../components/ui'

const props = defineProps<{ baseline: SecurityBaseline }>()
const emit = defineEmits<{ (e: 'open-tab', key: string): void }>()

interface ProtectionItem {
  key: string
  label: string
  status: string
  tone: StatusTone
  hint: string
  tab: string
}

const items = computed<ProtectionItem[]>(() => {
  const firewall = props.baseline.firewall.protection
  const ssh = props.baseline.ssh.overall
  const twoFactor = props.baseline.two_factor
  const disk = props.baseline.disk
  const exposed = props.baseline.ports.listeners.filter(
    (item) => item.address === '0.0.0.0' || item.address === '::',
  ).length
  const exposure = props.baseline.panel.exposure
  return [
    {
      key: 'firewall',
      label: '防火墙',
      status: firewall === 'active' ? '已启用' : firewall === 'inactive' ? '未启用' : '未知',
      tone: firewall === 'active' ? 'success' : firewall === 'inactive' ? 'warning' : 'neutral',
      hint: props.baseline.firewall.active_backend
        ? `后端 ${props.baseline.firewall.active_backend}`
        : '未检测到活动后端',
      tab: 'firewall',
    },
    {
      key: 'ssh',
      label: 'SSH 加固',
      status: ssh === 'ok' ? '基线正常' : ssh === 'unknown' ? '未审计' : '需加固',
      tone: ssh === 'ok' ? 'success' : ssh === 'unknown' ? 'neutral' : ssh === 'risk' ? 'danger' : 'warning',
      hint: props.baseline.ssh.available
        ? `${props.baseline.ssh.checks.filter((check) => check.status === 'fail' || check.status === 'warning').length} 项待检查`
        : props.baseline.ssh.reason || 'sshd 配置不可读',
      tab: 'ssh',
    },
    {
      key: 'two-factor',
      label: '两步验证',
      status: twoFactor.enabled ? '已启用' : twoFactor.available ? '未启用' : '不可用',
      tone: twoFactor.enabled ? 'success' : twoFactor.available ? 'warning' : 'neutral',
      hint: `${twoFactor.users_enabled} 个用户已开启`,
      tab: 'sessions',
    },
    {
      key: 'disk',
      label: '磁盘水位',
      status: disk.available ? `${disk.used_pct.toFixed(0)}%` : '不可用',
      tone: !disk.available
        ? 'neutral'
        : disk.severity === 'high'
          ? 'danger'
          : disk.severity === 'medium'
            ? 'warning'
            : 'success',
      hint: disk.path || '根目录水位',
      tab: 'resources',
    },
    {
      key: 'ports',
      label: '端口暴露',
      status: props.baseline.ports.available ? `${exposed} 个对外` : '未知',
      tone: !props.baseline.ports.available ? 'neutral' : exposed > 0 ? 'warning' : 'success',
      hint: props.baseline.ports.available
        ? `共 ${props.baseline.ports.count} 个监听`
        : props.baseline.ports.reason || '端口扫描不可用',
      tab: 'ports',
    },
    {
      key: 'panel',
      label: '面板入口',
      status:
        exposure === 'loopback'
          ? '仅本机'
          : exposure === 'public'
            ? '公网监听'
            : exposure === 'specific'
              ? '指定地址'
              : '未知',
      tone:
        exposure === 'loopback'
          ? 'success'
          : exposure === 'public'
            ? 'danger'
            : exposure === 'specific'
              ? 'info'
              : 'neutral',
      hint: `${props.baseline.panel.listen} · 门禁在入口页管理`,
      tab: 'entrance',
    },
  ]
})

const healthy = computed(() => items.value.filter((item) => item.tone === 'success').length)
</script>

<template>
  <UiCard class="protection-card" :bordered="false" title="防护状态">
    <template #extra>
      <StatusTag
        :tone="healthy === items.length ? 'success' : healthy ? 'warning' : 'neutral'"
        :text="`${healthy}/${items.length} 项正常`"
      />
    </template>
    <div class="protection-grid">
      <article v-for="item in items" :key="item.key" class="protection-item">
        <div class="item-head">
          <strong>{{ item.label }}</strong>
          <UiButton
            size="mini"
            class="config-button"
            :aria-label="`配置${item.label}`"
            @click="emit('open-tab', item.tab)"
          >
            <UiIcon name="settings" :size="14" />
          </UiButton>
        </div>
        <div class="item-state">
          <StatusTag :tone="item.tone" :text="item.status" dot />
          <span class="hint" :title="item.hint">{{ item.hint }}</span>
        </div>
      </article>
    </div>
  </UiCard>
</template>

<style scoped>
.protection-card {
  min-width: 0;
}

.protection-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-8);
}

.protection-item {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.item-head {
  display: flex;
  width: 100%;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.config-button {
  flex: 0 0 auto;
}

.item-state {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.hint {
  min-width: 0;
  flex: 1 1 120px;
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 720px) {
  .protection-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
