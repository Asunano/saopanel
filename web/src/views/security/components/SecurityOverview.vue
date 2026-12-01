<script setup lang="ts">
import { computed } from 'vue'
import type { SecurityBaseline, Severity } from '../../../api/security'
import { StatusTag, UiButton, UiCard, type StatusTone } from '../../../components/ui'
import ProtectionGrid from './ProtectionGrid.vue'
import SecurityFindings from './SecurityFindings.vue'

const props = defineProps<{ baseline: SecurityBaseline; refreshing?: boolean }>()
const emit = defineEmits<{
  (e: 'open-tab', key: string): void
  (e: 'refresh'): void
}>()

const overallText: Record<string, string> = {
  ok: '未发现高风险项',
  attention: '需要关注',
  risk: '存在高风险项',
  unknown: '信息不完整',
}
const overallTone = computed<StatusTone>(() => {
  if (props.baseline.overall === 'ok') return 'success'
  if (props.baseline.overall === 'attention') return 'warning'
  if (props.baseline.overall === 'risk') return 'danger'
  return 'neutral'
})

const counts = computed(() => {
  const findings = props.baseline.findings
  return ([
    { severity: 'high', label: '高风险', tone: 'danger' },
    { severity: 'medium', label: '中风险', tone: 'warning' },
    { severity: 'low', label: '低风险', tone: 'info' },
    { severity: 'info', label: '提示', tone: 'neutral' },
  ] as { severity: Severity; label: string; tone: StatusTone }[]).map((item) => ({
    ...item,
    value: findings.filter((finding) => finding.severity === item.severity).length,
  }))
})

interface NextStep {
  key: string
  title: string
  hint: string
  tab?: string
  focus?: boolean
}

const nextSteps = computed<NextStep[]>(() => {
  const steps: NextStep[] = []
  const high = props.baseline.findings.filter((finding) => finding.severity === 'high')
  const certIssues = props.baseline.certificates.expired + props.baseline.certificates.expiring
  if (high.length) {
    steps.push({
      key: 'findings',
      title: `优先处理 ${high.length} 个高风险发现`,
      hint: high[0]?.title || '展开下方风险列表查看详情。',
      focus: true,
    })
  }
  if (props.baseline.firewall.protection !== 'active') {
    steps.push({
      key: 'firewall',
      title: '防火墙未启用或状态未知',
      hint: '先确认后端可用，再添加受管规则。',
      tab: 'firewall',
    })
  }
  if (props.baseline.ssh.overall !== 'ok') {
    steps.push({
      key: 'ssh',
      title: 'SSH 基线需要复核',
      hint: '检查 root 登录、密码认证与公钥前置条件。',
      tab: 'ssh',
    })
  }
  if (certIssues > 0) {
    steps.push({
      key: 'certs',
      title: `${certIssues} 张证书已过期或临近到期`,
      hint: '在证书与资源分区查看到期时间。',
      tab: 'assets',
    })
  }
  if (!steps.length) {
    steps.push({
      key: 'steady',
      title: '当前没有阻断性风险',
      hint: '保持基线刷新，并在变更后重新检查。',
      tab: 'ssh',
    })
  }
  return steps.slice(0, 3)
})

function generatedAt(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}

function focusFindings() {
  document.getElementById('security-findings')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

function runStep(step: NextStep) {
  if (step.tab) emit('open-tab', step.tab)
  else focusFindings()
}

</script>

<template>
  <section class="overview-top">
    <UiCard class="risk-card" :bordered="false">
      <div class="card-head">
        <div>
          <h2>风险计数</h2>
          <p class="hint">按当前基线发现项统计，不使用推断评分。</p>
        </div>
        <StatusTag :tone="overallTone" :text="overallText[baseline.overall] ?? baseline.overall" dot />
      </div>
      <div class="risk-strip">
        <div v-for="item in counts" :key="item.severity" class="risk-item">
          <strong class="risk-value">{{ item.value }}</strong>
          <StatusTag :tone="item.tone" :text="item.label" />
        </div>
      </div>
      <p class="hint risk-note">
        共 {{ baseline.findings.length }} 项发现；不可读的采集源会显示“未知”，不会被当作正常。
      </p>
    </UiCard>

    <ProtectionGrid :baseline="baseline" @open-tab="emit('open-tab', $event)" />
  </section>

  <UiCard class="next-card" :bordered="false">
    <div class="next-head">
      <div>
        <h2>下一步</h2>
        <p class="hint">上次扫描 {{ generatedAt(baseline.generated_at) }}</p>
      </div>
      <UiButton type="primary" :loading="refreshing" @click="emit('refresh')">
        刷新基线
      </UiButton>
    </div>
    <div class="next-list">
      <article v-for="step in nextSteps" :key="step.key" class="next-item">
        <div>
          <strong>{{ step.title }}</strong>
          <p class="hint">{{ step.hint }}</p>
        </div>
        <UiButton size="small" @click="runStep(step)">
          {{ step.focus ? '查看风险' : '去处理' }}
        </UiButton>
      </article>
    </div>
  </UiCard>

  <SecurityFindings
    id="security-findings"
    :key="baseline.generated_at"
    :findings="baseline.findings"
    :overall="baseline.overall"
  />
</template>

<style scoped>
.overview-top {
  display: grid;
  grid-template-columns: minmax(320px, 0.85fr) minmax(0, 1.15fr);
  align-items: stretch;
  gap: var(--sp-16);
  min-width: 0;
}

.risk-card {
  min-width: 0;
}

.card-head,
.next-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.card-head h2,
.next-head h2 {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-section);
  font-weight: 600;
}

.risk-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.risk-item {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.risk-value {
  font-size: var(--fs-hero);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  line-height: 1.1;
}

.risk-note {
  margin: var(--sp-12) 0 0;
}

.next-head {
  align-items: center;
}

.next-list {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.next-item {
  display: flex;
  min-width: 0;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.next-item strong {
  display: block;
  margin-bottom: var(--sp-4);
}

.next-item p {
  margin: 0;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 1200px) {
  .overview-top {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 900px) {
  .next-list {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 480px) {
  .risk-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
