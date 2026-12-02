<script setup lang="ts">
import { computed } from 'vue'
import type { SecurityBaseline, SecurityFinding, Severity } from '../../../api/security'
import {
  EmptyState,
  StatusTag,
  UiButton,
  UiCard,
  type StatusTone,
} from '../../../components/ui'
import ProtectionGrid from './ProtectionGrid.vue'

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
  return (
    [
      { severity: 'high', label: '高风险' },
      { severity: 'medium', label: '中风险' },
      { severity: 'low', label: '低风险' },
      { severity: 'info', label: '提示' },
    ] as { severity: Severity; label: string }[]
  ).map((item) => ({
    ...item,
    value: findings.filter((finding) => finding.severity === item.severity).length,
  }))
})

const rank: Record<string, number> = { high: 0, medium: 1, low: 2, info: 3 }
const labels: Record<string, string> = {
  high: '高风险',
  medium: '中风险',
  low: '低风险',
  info: '提示',
}
const recent = computed(() =>
  [...props.baseline.findings]
    .sort((a, b) => (rank[a.severity] ?? 9) - (rank[b.severity] ?? 9))
    .slice(0, 5),
)

function tone(value: string): StatusTone {
  if (value === 'high') return 'danger'
  if (value === 'medium') return 'warning'
  if (value === 'low') return 'info'
  return 'neutral'
}

function generatedAt(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}

function rowKey(finding: SecurityFinding): string {
  return `${finding.code}-${finding.source}-${finding.title}`
}
</script>

<template>
  <div class="overview-stack">
    <section class="overview-top">
      <UiCard class="risk-card" :bordered="false" title="风险发现">
        <template #extra>
          <StatusTag :tone="overallTone" :text="overallText[baseline.overall] ?? baseline.overall" dot />
        </template>
        <div class="risk-strip">
          <div
            v-for="item in counts"
            :key="item.severity"
            class="risk-item"
            :class="`is-${item.severity}`"
          >
            <strong class="risk-value">{{ item.value }}</strong>
            <span class="risk-label">{{ item.label }}</span>
          </div>
        </div>
        <div class="risk-foot">
          <span class="hint">
            共 {{ baseline.findings.length }} 项发现 · 扫描 {{ generatedAt(baseline.generated_at) }}
          </span>
          <UiButton size="small" @click="emit('open-tab', 'findings')">全部发现</UiButton>
        </div>
      </UiCard>

      <ProtectionGrid :baseline="baseline" @open-tab="emit('open-tab', $event)" />
    </section>

    <UiCard
      class="recent-card"
      :bordered="false"
      title="最近安全事件"
    >
      <template #extra>
        <UiButton size="small" @click="emit('open-tab', 'findings')">查看全部</UiButton>
      </template>
      <EmptyState
        v-if="recent.length === 0"
        title="没有需要列出的风险"
        reason="当前采集源返回的发现项为空。"
        next="刷新基线以确认最新状态。"
        cta="刷新基线"
        :busy="refreshing"
        @action="emit('refresh')"
      />
      <div v-else class="event-list">
        <article v-for="item in recent" :key="rowKey(item)" class="event-row">
          <StatusTag :tone="tone(item.severity)" :text="labels[item.severity] ?? item.severity" />
          <div class="event-main">
            <strong>{{ item.title }}</strong>
            <span class="hint">{{ item.detail }}</span>
          </div>
          <span class="event-source mono">{{ item.source }}</span>
        </article>
      </div>
    </UiCard>
  </div>
</template>

<style scoped>
.overview-stack {
  display: flex;
  flex: 1 1 auto;
  min-height: 100%;
  flex-direction: column;
  gap: var(--sp-16);
}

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

.risk-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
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
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-left-width: 3px;
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.risk-item.is-high {
  border-left-color: rgb(var(--danger-6));
  background: rgba(var(--danger-6), 0.05);
}

.risk-item.is-medium {
  border-left-color: rgb(var(--warning-6));
  background: rgba(var(--warning-6), 0.05);
}

.risk-item.is-low {
  border-left-color: rgb(var(--primary-6));
}

.risk-item.is-info {
  border-left-color: var(--color-border-3);
}

.risk-value {
  font-size: var(--fs-hero);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  line-height: 1.1;
}

.risk-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.risk-foot {
  margin-top: var(--sp-12);
}

.recent-card {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
}

.event-list {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.event-row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.event-main {
  display: flex;
  flex: 1 1 var(--size-320);
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.event-source {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.mono {
  font-family: var(--font-mono);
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

@media (max-width: 480px) {
  .risk-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
