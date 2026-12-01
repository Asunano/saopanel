<script setup lang="ts">
import { computed } from 'vue'
import type { SecurityBaseline } from '../../../api/security'
import { UiButton, UiCard, UiTag } from '../../../components/ui'
import SecurityFindings from './SecurityFindings.vue'

const props = defineProps<{ baseline: SecurityBaseline }>()
const emit = defineEmits<{ (e: 'open-tab', key: string): void }>()

const overallText: Record<string, string> = {
  ok: '未发现高风险项',
  attention: '需要关注',
  risk: '存在高风险项',
  unknown: '信息不完整',
}
const overallColour: Record<string, string> = {
  ok: 'green',
  attention: 'orange',
  risk: 'red',
  unknown: 'gray',
}

const highRisks = computed(
  () => props.baseline.findings.filter((finding) => finding.severity === 'high').length,
)
const certificateIssues = computed(
  () => props.baseline.certificates.expired + props.baseline.certificates.expiring,
)

const kpis = computed(() => {
  const certs = props.baseline.certificates
  const firewall = props.baseline.firewall
  const twoFactor = props.baseline.two_factor
  return [
    {
      key: 'risk',
      label: '高风险项',
      value: String(highRisks.value),
      hint: highRisks.value
        ? '先处理红色发现项，再执行加固写操作'
        : '当前基线没有标记为高风险的项',
      state: highRisks.value ? '需处理' : '正常',
      colour: highRisks.value ? 'red' : 'green',
    },
    {
      key: 'cert',
      label: '证书到期',
      value: certs.available ? String(certificateIssues.value) : '—',
      hint: certs.available
        ? `${certs.expired} 张已过期 · ${certs.expiring} 张 30 天内到期`
        : certs.reason || '证书信息不可用',
      state: !certs.available ? '未知' : certificateIssues.value ? '需处理' : '正常',
      colour: !certs.available
        ? 'gray'
        : certs.expired
          ? 'red'
          : certs.expiring
            ? 'orange'
            : 'green',
    },
    {
      key: 'firewall',
      label: '防火墙',
      value:
        firewall.protection === 'active'
          ? '已启用'
          : firewall.protection === 'inactive'
            ? '未启用'
            : '未知',
      hint: firewall.active_backend
        ? `当前后端：${firewall.active_backend}`
        : '未检测到活动的防火墙后端',
      state:
        firewall.protection === 'active'
          ? '正常'
          : firewall.protection === 'inactive'
            ? '需处理'
            : '未知',
      colour:
        firewall.protection === 'active'
          ? 'green'
          : firewall.protection === 'inactive'
            ? 'orange'
            : 'gray',
    },
    {
      key: 'two-factor',
      label: '两步验证',
      value: twoFactor.enabled ? '已启用' : twoFactor.available ? '未启用' : '未知',
      hint: twoFactor.available
        ? `${twoFactor.users_enabled} 个用户已开启`
        : twoFactor.reason || '两步验证状态不可用',
      state: twoFactor.enabled ? '正常' : twoFactor.available ? '需处理' : '未知',
      colour: twoFactor.enabled ? 'green' : twoFactor.available ? 'orange' : 'gray',
    },
  ]
})

function generatedAt(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime())
    ? value
    : date.toLocaleString('zh-CN', { hour12: false })
}
</script>

<template>
  <UiCard :bordered="false">
    <div class="summary-head">
      <div>
        <div class="summary-title">整体状态</div>
        <p class="hint">
          生成于 {{ generatedAt(baseline.generated_at) }} · 面板监听 {{ baseline.panel.listen }}
        </p>
      </div>
      <UiTag :color="overallColour[baseline.overall] ?? 'gray'" size="large">
        {{ overallText[baseline.overall] ?? baseline.overall }}
      </UiTag>
    </div>
    <div class="quick-actions">
      <UiButton size="small" @click="emit('open-tab', 'ssh')">查看 SSH 审计</UiButton>
      <UiButton size="small" @click="emit('open-tab', 'firewall')">管理防火墙规则</UiButton>
      <UiButton size="small" @click="emit('open-tab', 'whitelist')">编辑 IP 白名单</UiButton>
      <UiButton size="small" @click="emit('open-tab', 'sessions')">检查登录会话</UiButton>
      <UiButton size="small" @click="emit('open-tab', 'audit')">查看安全审计</UiButton>
      <UiButton size="small" @click="emit('open-tab', 'assets')">检查证书与资源</UiButton>
    </div>
  </UiCard>

  <div class="stat-grid">
    <UiCard v-for="kpi in kpis" :key="kpi.key" :bordered="false">
      <div class="stat-label">{{ kpi.label }}</div>
      <div class="stat-value">{{ kpi.value }}</div>
      <UiTag :color="kpi.colour" size="small">{{ kpi.state }}</UiTag>
      <p class="hint">{{ kpi.hint }}</p>
    </UiCard>
  </div>

  <SecurityFindings :findings="baseline.findings" :overall="baseline.overall" />
</template>

<style scoped>
.summary-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.summary-title {
  margin-bottom: var(--sp-4);
  font-size: var(--fs-section);
  font-weight: 600;
}

.quick-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
