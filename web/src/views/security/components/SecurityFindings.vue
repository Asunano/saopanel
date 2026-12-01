<script setup lang="ts">
import type { Overall, SecurityFinding } from '../../../api/security'
import { UiAlert, UiCard, UiEmpty, UiTag } from '../../../components/ui'

defineProps<{ findings: SecurityFinding[]; overall: Overall }>()

const colour: Record<string, string> = {
  high: 'red',
  medium: 'orange',
  low: 'blue',
  info: 'gray',
}

const label: Record<string, string> = {
  high: '高',
  medium: '中',
  low: '低',
  info: '提示',
}
</script>

<template>
  <UiCard :bordered="false" title="风险与提示">
    <UiAlert v-if="overall === 'risk'" type="error" title="存在高风险项">
      先处理红色项，再考虑加固写操作。基线不会自动修复，也不会隐藏不可读的项。
    </UiAlert>
    <UiAlert v-else-if="overall === 'attention'" type="warning" title="有需要关注的项">
      这些项不一定立刻造成故障，但应在下一次维护窗口处理。
    </UiAlert>
    <UiAlert v-else-if="overall === 'unknown'" type="info" title="信息不完整">
      至少一个采集源不可用；详情在对应分区中，页面不会用零值冒充正常。
    </UiAlert>

    <UiEmpty v-if="findings.length === 0" description="没有发现需要列出的风险" />
    <div v-else class="finding-list">
      <article v-for="finding in findings" :key="finding.code + finding.source" class="finding">
        <div class="finding-head">
          <UiTag :color="colour[finding.severity] ?? 'gray'" size="small">
            {{ label[finding.severity] ?? finding.severity }}
          </UiTag>
          <strong>{{ finding.title }}</strong>
          <span class="mono hint">{{ finding.code }}</span>
        </div>
        <p>{{ finding.detail }}</p>
        <div class="hint mono">{{ finding.source }}</div>
      </article>
    </div>
  </UiCard>
</template>

<style scoped>
.finding-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.finding {
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-fill-1);
}

.finding-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.finding p {
  margin: var(--sp-8) 0;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
