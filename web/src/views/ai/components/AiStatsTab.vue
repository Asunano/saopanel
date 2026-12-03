<script setup lang="ts">
// A cost and reliability dashboard, not a vanity chart: the first row answers
// spend/success, the SVG answers "which tool is hot", and coverage shows which
// modules the assistant never reaches.
import { computed, onMounted, ref } from 'vue'
import { describeApiError } from '../../../errors'
import {
  UiAlert, UiButton, UiCard, UiEmpty, UiSkeleton, UiTag, reportError,
} from '../../../components/ui'
import { getAiStats, type AiStats, type StatsRange } from '../../../api/aiAdmin'

const ranges: { key: StatsRange; label: string }[] = [
  { key: '24h', label: '24 小时' },
  { key: '7d', label: '7 天' },
  { key: '30d', label: '30 天' },
]
const range = ref<StatsRange>('24h')
const stats = ref<AiStats | null>(null)
const loading = ref(true)
const error = ref('')

const summary = computed(() => stats.value?.summary)
const bars = computed(() => {
  const rows = (stats.value?.tools ?? []).slice(0, 8)
  const max = Math.max(1, ...rows.map((row) => row.calls))
  return rows.map((row, index) => {
    const height = Math.max(3, (row.calls / max) * 110)
    return {
      key: row.tool,
      x: 18 + index * 70,
      y: 145 - height,
      height,
      calls: row.calls,
      label: row.tool.split('.').slice(-1)[0] ?? row.tool,
    }
  })
})
const chartWidth = computed(() => Math.max(600, bars.value.length * 70 + 30))

async function load() {
  loading.value = true
  try {
    stats.value = await getAiStats(range.value)
    error.value = ''
  } catch (e) {
    error.value = describeApiError(e, '读取 AI 观测数据失败')
  } finally {
    loading.value = false
  }
}

function choose(next: StatsRange) {
  if (range.value === next) return
  range.value = next
  void load()
}

function money(usd: number): string {
  if (!usd) return '$0'
  return usd < 0.01 ? `$${usd.toFixed(4)}` : `$${usd.toFixed(2)}`
}

function ms(value: number): string {
  if (!value) return '—'
  return value >= 1000 ? `${(value / 1000).toFixed(1)} s` : `${Math.round(value)} ms`
}

onMounted(load)
</script>

<template>
  <div class="stats-head">
    <div>
      <h2 class="section-title">观测</h2>
      <p class="hint">成本、时延、工具成功率与审批拒绝率；按内置参考价估算，未知模型标记为未定价。</p>
    </div>
    <div class="range-picker" role="group" aria-label="统计时间范围">
      <UiButton
        v-for="item in ranges"
        :key="item.key"
        size="small"
        :type="range === item.key ? 'primary' : 'secondary'"
        :aria-pressed="range === item.key"
        @click="choose(item.key)"
      >
        {{ item.label }}
      </UiButton>
    </div>
  </div>

  <UiAlert v-if="error" type="error" title="观测数据读取失败">
    {{ error }}
    <template #action><UiButton size="small" @click="load">重试</UiButton></template>
  </UiAlert>
  <UiSkeleton v-if="loading && !stats" :animation="true" />

  <template v-else-if="stats && summary">
    <div class="stat-grid">
      <UiCard :bordered="false">
        <div class="stat-label">会话 / 轮数</div>
        <div class="stat-value">{{ summary.sessions }} / {{ summary.turns }}</div>
        <p class="hint">同一会话的多次追问只计一次会话</p>
      </UiCard>
      <UiCard :bordered="false">
        <div class="stat-label">Token / 预估费用</div>
        <div class="stat-value">{{ summary.total_tokens.toLocaleString() }}</div>
        <p class="hint">
          {{ money(summary.estimated_cost_usd) }} ·
          {{ summary.unpriced_turns ? `${summary.unpriced_turns} 轮未定价` : '全部已定价' }}
        </p>
      </UiCard>
      <UiCard :bordered="false">
        <div class="stat-label">成功率</div>
        <div class="stat-value">{{ summary.success_rate.toFixed(1) }}%</div>
        <p class="hint">超时率 {{ summary.timeout_rate.toFixed(1) }}%</p>
      </UiCard>
      <UiCard :bordered="false">
        <div class="stat-label">审批拒绝率</div>
        <div class="stat-value">{{ summary.approval_reject_rate.toFixed(1) }}%</div>
        <p class="hint">{{ stats.approvals.rejected }} 次拒绝 / {{ stats.approvals.total }} 次审批</p>
      </UiCard>
      <UiCard :bordered="false">
        <div class="stat-label">首字节 / 整轮</div>
        <div class="stat-value">{{ ms(summary.avg_ttfb_ms) }}</div>
        <p class="hint">平均整轮 {{ ms(summary.avg_duration_ms) }}</p>
      </UiCard>
      <UiCard :bordered="false">
        <div class="stat-label">回滚</div>
        <div class="stat-value">{{ summary.rollbacks }}</div>
        <p class="hint">来自审计事件的回滚记录</p>
      </UiCard>
    </div>

    <UiCard :bordered="false" title="工具调用 Top 8">
      <div v-if="bars.length" class="chart-wrap">
        <svg class="chart" :viewBox="`0 0 ${chartWidth} 180`" role="img" aria-label="工具调用次数柱状图">
          <line x1="8" y1="145" :x2="chartWidth - 8" y2="145" class="axis" />
          <g v-for="bar in bars" :key="bar.key">
            <rect :x="bar.x" :y="bar.y" :width="42" :height="bar.height" rx="3" class="bar" />
            <text :x="bar.x + 21" :y="bar.y - 5" text-anchor="middle" class="value">{{ bar.calls }}</text>
            <text :x="bar.x + 21" y="162" text-anchor="middle" class="label">{{ bar.label }}</text>
          </g>
        </svg>
      </div>
      <UiEmpty v-else description="当前时间窗还没有工具调用" />
    </UiCard>

    <div class="lower-grid">
      <UiCard :bordered="false" title="工具明细">
        <div v-if="stats.tools.length" class="table-wrap">
          <table class="data-table">
            <thead>
              <tr><th>工具</th><th>调用</th><th>成功</th><th>平均</th></tr>
            </thead>
            <tbody>
              <tr v-for="row in stats.tools" :key="row.tool">
                <td class="mono">{{ row.tool }}</td>
                <td>{{ row.calls }}</td>
                <td>
                  <UiTag size="small" :color="row.failed ? 'orange' : 'green'">
                    {{ row.success_rate.toFixed(0) }}%
                  </UiTag>
                </td>
                <td>{{ ms(row.avg_ms) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <UiEmpty v-else description="没有工具调用" />
      </UiCard>

      <UiCard :bordered="false" title="模块工具覆盖率">
        <div v-if="stats.coverage.length" class="coverage-list">
          <div v-for="row in stats.coverage" :key="row.module" class="coverage-row">
            <span class="mono">{{ row.module }}</span>
            <span class="coverage-track"><i :style="{ width: `${Math.min(100, row.rate)}%` }" /></span>
            <span class="hint">{{ row.used }}/{{ row.tools }}</span>
          </div>
        </div>
        <UiEmpty v-else description="没有已注册工具" />
      </UiCard>
    </div>
  </template>
</template>

<style scoped>
.stats-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.section-title {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-section);
  font-weight: 600;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.range-picker {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.stat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
  gap: var(--sp-16);
}

.stat-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.stat-value {
  margin: var(--sp-8) 0 var(--sp-4);
  font-size: var(--fs-page);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
}

.chart-wrap {
  overflow-x: auto;
}

.chart {
  display: block;
  width: 100%;
  min-width: var(--size-560);
  height: auto;
}

.bar {
  fill: rgb(var(--primary-6));
}

.axis {
  stroke: var(--color-border-2);
}

.value,
.label {
  fill: var(--color-text-3);
  font-size: var(--fs-hint);
}

.lower-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr);
  gap: var(--sp-16);
  align-items: start;
}

.table-wrap {
  overflow-x: auto;
}

.data-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--fs-hint);
}

.data-table th,
.data-table td {
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
  text-align: left;
  white-space: nowrap;
}

.data-table th {
  color: var(--color-text-3);
  font-weight: 500;
}

.mono {
  font-family: var(--font-mono);
}

.coverage-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.coverage-row {
  display: grid;
  grid-template-columns: minmax(80px, 1fr) minmax(80px, 2fr) auto;
  align-items: center;
  gap: var(--sp-8);
  font-size: var(--fs-hint);
}

.coverage-track {
  height: var(--sp-8);
  overflow: hidden;
  border-radius: var(--border-radius-round);
  background: var(--color-fill-2);
}

.coverage-track i {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: rgb(var(--primary-6));
}

@media (max-width: 900px) {
  .lower-grid {
    grid-template-columns: 1fr;
  }
}
</style>
