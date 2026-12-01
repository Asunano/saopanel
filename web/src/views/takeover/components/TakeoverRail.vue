<script setup lang="ts">
import { computed } from 'vue'
import type { NginxAdoptResult, RuntimeDetectResult } from '../../../api/takeover'
import { StatusTag, UiAlert, UiCard, type StatusTone } from '../../../components/ui'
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
    <UiCard :bordered="false" title="当前状态">
      <div class="status-line">
        <StatusTag :tone="stateTone" :text="stateText" dot />
        <span class="hint">第 {{ Math.min(3, Math.max(1, step)) }} 步</span>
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
    </UiCard>

    <UiCard :bordered="false" title="计划摘要">
      <dl v-if="plan" class="facts">
        <div>
          <dt>主机</dt>
          <dd class="mono">{{ plan.hostname || '—' }}</dd>
        </div>
        <div>
          <dt>变更</dt>
          <dd>{{ plan.changed ? '需要写入' : '无变更' }}</dd>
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
    </UiCard>

    <UiAlert type="warning" title="风险">
      <ul class="risk-list">
        <li v-for="(risk, index) in risks" :key="`${index}-${risk}`">{{ risk }}</li>
      </ul>
    </UiAlert>

    <UiCard :bordered="false" title="回滚入口">
      <TakeoverRollbackNote
        :backup-target="plan?.backup_target"
        :rolled-back="plan?.rolled_back"
        :failed="plan?.state === 'failed'"
        :applied="plan?.applied"
      />
    </UiCard>
  </aside>
</template>

<style scoped>
.rail {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-16);
}

.status-line,
.facts > div {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.status-line {
  justify-content: space-between;
}

.facts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: var(--sp-12) 0 0;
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
}

.mono {
  font-family: var(--font-family-code);
}

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
