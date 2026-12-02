<script setup lang="ts">
import { computed } from 'vue'
import type { NginxAdoptResult, RuntimeDetectResult } from '../../../api/takeover'
import { StatusTag, UiCard, type StatusTone } from '../../../components/ui'
import TakeoverRollbackNote from './TakeoverRollbackNote.vue'

const props = defineProps<{
  data: RuntimeDetectResult | null
  plan: NginxAdoptResult | null
  stateText: string
  stateTone: StatusTone
  probedAt: string
  availableCount: number
  nginxAvailable: boolean
  nginxManaged: boolean
  step: number
}>()

const stepText = computed(() => {
  if (props.plan?.applied || props.plan?.rolled_back || props.plan?.state === 'failed') {
    return '应用 / 回滚阶段：核对结果与备份。'
  }
  if (props.plan) return '预演阶段：核对计划、风险与备份路径。'
  if (props.data) return '检测完成：确认运行时后再生成预演。'
  return '等待检测宿主运行时。'
})
const nginxText = computed(() => {
  if (props.nginxManaged) return '面板已管理'
  if (props.nginxAvailable) return '可用，未接管'
  if (props.data) return '未检测到'
  return '待探测'
})
const risks = computed(() => {
  const out = ['应用会写入宿主 Nginx 配置并 reload，已有连接可能短暂中断。']
  if (!props.plan) out.push('生成预演计划前不会写入任何文件。')
  for (const warning of props.plan?.warnings || []) {
    if (!out.includes(warning)) out.push(warning)
  }
  return out
})
</script>

<template>
  <aside class="rail" aria-label="接管状态、风险与回滚">
    <UiCard :bordered="false" title="接管摘要">
      <section class="rail-section">
        <div class="section-head">
          <h3>当前状态</h3>
          <span class="hint">第 {{ Math.min(3, Math.max(1, step)) }} 步</span>
        </div>
        <div class="status-line">
          <StatusTag :tone="stateTone" :text="stateText" dot />
        </div>
        <p class="hint">{{ stepText }}</p>
        <dl class="facts">
          <div>
            <dt>探测时间</dt>
            <dd>{{ probedAt || '—' }}</dd>
          </div>
          <div>
            <dt>可用组件</dt>
            <dd>{{ availableCount }} 个</dd>
          </div>
          <div>
            <dt>systemd</dt>
            <dd>{{ data ? (data.systemd ? '可用' : '不可用') : '待探测' }}</dd>
          </div>
          <div>
            <dt>Nginx</dt>
            <dd>{{ nginxText }}</dd>
          </div>
        </dl>
      </section>

      <section class="rail-section">
        <div class="section-head">
          <h3>计划摘要</h3>
          <StatusTag v-if="plan" tone="neutral" :text="plan.changed ? '需写入' : '无变更'" />
        </div>
        <dl v-if="plan" class="facts">
          <div>
            <dt>主机</dt>
            <dd class="mono">{{ plan.hostname || '—' }}</dd>
          </div>
          <div>
            <dt>主配置</dt>
            <dd class="mono">{{ plan.conf_path || '—' }}</dd>
          </div>
          <div>
            <dt>plan token</dt>
            <dd>{{ plan.plan_token ? '有效' : '已消费 / 缺失' }}</dd>
          </div>
        </dl>
        <p v-else class="hint">尚未生成预演计划。预演只读取配置，不会写入文件。</p>
      </section>

      <section class="rail-section rail-risk">
        <h3>风险</h3>
        <ul class="risk-list">
          <li v-for="(risk, index) in risks" :key="`${index}-${risk}`">{{ risk }}</li>
        </ul>
      </section>

      <section class="rail-section">
        <h3>回滚入口</h3>
        <TakeoverRollbackNote
          :backup-target="plan?.backup_target"
          :rolled-back="plan?.rolled_back"
          :failed="plan?.state === 'failed'"
          :applied="plan?.applied"
        />
      </section>
    </UiCard>
  </aside>
</template>

<style scoped>
.rail {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.rail-section {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.rail-section + .rail-section {
  margin-top: var(--sp-16);
  padding-top: var(--sp-16);
  border-top: 1px solid var(--color-border-2);
}

.rail-section h3 {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 600;
}

.section-head,
.status-line,
.facts > div {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.section-head {
  justify-content: space-between;
}

.facts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
}

.facts > div {
  justify-content: space-between;
  align-items: flex-start;
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.facts > div:last-child {
  padding-bottom: 0;
  border-bottom: 0;
}

.facts dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.facts dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-size: var(--fs-hint);
  text-align: right;
}

.risk-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.rail-risk {
  padding-left: var(--sp-12);
  border-left: 2px solid rgb(var(--warning-6));
}

.mono {
  font-family: var(--font-family-code);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
