<script setup lang="ts">
// The baseline tab explains what the snapshot could actually read. It never
// turns an unavailable collector into a zero or a green check.
import { computed } from 'vue'
import type { SecurityBaseline } from '../../../api/security'
import { StatusTag, UiButton, UiCard, type StatusTone } from '../../../components/ui'

const props = defineProps<{ baseline: SecurityBaseline; refreshing?: boolean }>()
const emit = defineEmits<{ (e: 'refresh'): void }>()

interface SourceRow {
  key: string
  label: string
  available: boolean
  status: string
  tone: StatusTone
  detail: string
}

const sources = computed<SourceRow[]>(() => {
  const b = props.baseline
  const sshIssues = b.ssh.checks.filter(
    (item) => item.status === 'fail' || item.status === 'warning',
  ).length
  const certs = b.certificates.expired + b.certificates.expiring
  return [
    {
      key: 'ssh',
      label: 'SSH 配置',
      available: b.ssh.available,
      status: b.ssh.available ? (sshIssues ? `${sshIssues} 项待处理` : '通过') : '未审计',
      tone: b.ssh.available ? (sshIssues ? 'warning' : 'success') : 'neutral',
      detail: b.ssh.available
        ? `${b.ssh.checks.length} 项检查 · ${b.ssh.config_path || '未报告配置文件'}`
        : b.ssh.reason || '当前主机没有可审计的 sshd 配置',
    },
    {
      key: 'firewall',
      label: '主机防火墙',
      available: b.firewall.available,
      status:
        b.firewall.protection === 'active'
          ? '运行中'
          : b.firewall.protection === 'inactive'
            ? '未启用'
            : '未知',
      tone:
        b.firewall.protection === 'active'
          ? 'success'
          : b.firewall.protection === 'inactive'
            ? 'warning'
            : 'neutral',
      detail: b.firewall.active_backend || b.firewall.reason || '未检测到活动后端',
    },
    {
      key: 'ports',
      label: '监听端口',
      available: b.ports.available,
      status: b.ports.available ? `${b.ports.count} 个` : '不可用',
      tone: b.ports.available ? 'neutral' : 'warning',
      detail: b.ports.available ? `扫描于 ${formatTime(b.ports.scanned_at)}` : b.ports.reason || '端口扫描不可用',
    },
    {
      key: 'certificates',
      label: '站点证书',
      available: b.certificates.available,
      status: b.certificates.available ? (certs ? `${certs} 张临期/过期` : '正常') : '不可用',
      tone: !b.certificates.available ? 'neutral' : b.certificates.expired ? 'danger' : certs ? 'warning' : 'success',
      detail: b.certificates.available
        ? `共 ${b.certificates.items.length} 张证书`
        : b.certificates.reason || '证书扫描不可用',
    },
    {
      key: 'disk',
      label: '磁盘水位',
      available: b.disk.available,
      status: b.disk.available ? `${b.disk.used_pct.toFixed(1)}%` : '不可用',
      tone: !b.disk.available
        ? 'neutral'
        : b.disk.severity === 'high'
          ? 'danger'
          : b.disk.severity === 'medium'
            ? 'warning'
            : 'success',
      detail: b.disk.available ? b.disk.path || '根目录' : b.disk.reason || '磁盘统计不可用',
    },
    {
      key: 'two_factor',
      label: '两步验证',
      available: b.two_factor.available,
      status: b.two_factor.enabled ? '已启用' : b.two_factor.available ? '未启用' : '不可用',
      tone: b.two_factor.enabled ? 'success' : b.two_factor.available ? 'warning' : 'neutral',
      detail: `${b.two_factor.users_enabled} 个用户已开启`,
    },
  ]
})

const findingCounts = computed(() => {
  const findings = props.baseline.findings
  return [
    { key: 'high', label: '高风险', value: findings.filter((item) => item.severity === 'high').length, tone: 'danger' as StatusTone },
    { key: 'medium', label: '中风险', value: findings.filter((item) => item.severity === 'medium').length, tone: 'warning' as StatusTone },
    { key: 'low', label: '低风险', value: findings.filter((item) => item.severity === 'low').length, tone: 'info' as StatusTone },
    { key: 'info', label: '提示', value: findings.filter((item) => item.severity === 'info').length, tone: 'neutral' as StatusTone },
  ]
})

function formatTime(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}
</script>

<template>
  <div class="baseline-stack">
    <UiCard :bordered="false" title="基线采集状态">
    <template #extra>
      <span class="hint scan-time">扫描于 {{ formatTime(baseline.generated_at) }}</span>
      <UiButton size="small" :loading="refreshing" @click="emit('refresh')">刷新</UiButton>
    </template>
    <div class="source-list">
      <article v-for="item in sources" :key="item.key" class="source-row">
        <div class="source-head">
          <strong>{{ item.label }}</strong>
          <StatusTag :tone="item.tone" :text="item.status" dot />
        </div>
        <span class="hint">{{ item.detail }}</span>
      </article>
    </div>
    </UiCard>

    <UiCard :bordered="false" title="检查范围">
      <div class="count-strip">
        <div v-for="item in findingCounts" :key="item.key" class="count-item">
          <strong>{{ item.value }}</strong>
          <StatusTag :tone="item.tone" :text="item.label" />
        </div>
      </div>
      <p class="hint">
        基线只读取当前主机与站点配置；不可读的采集源会保持“不可用”，不会被当成零值或通过。
        需要查看逐项说明时，请打开“审计事件 → 安全发现”或“系统加固 → SSH 加固详情”。
      </p>
    </UiCard>
  </div>
</template>

<style scoped>
.baseline-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}

.baseline-stack > :last-child {
  flex: 1 1 auto;
}

.source-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: var(--sp-8);
}

.source-row {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.source-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.count-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--sp-8);
}

.count-item {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.count-item strong {
  font-size: var(--fs-hero);
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}

.hint {
  margin: var(--sp-12) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .scan-time {
    display: none;
  }

  .count-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
