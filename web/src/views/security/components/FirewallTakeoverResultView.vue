<script setup lang="ts">
// The apply answer, painted as returned: changed/mode, created marker groups,
// skipped groups, persistence and every step with its own ok flag. A rollback
// is shown as attempted/partial/failed, and warnings are never folded into a
// success line. TakeoverResult carries no boolean "host changed" field, so
// this view reads changed/mode/rollback and cannot invent one.
import { computed } from 'vue'
import type { FirewallTakeoverResult } from '../../../api/security'
import { UiAlert, UiTable, UiTag, statusColor } from '../../../components/ui'
import {
  formatBytes,
  takeoverLabel,
  takeoverRollbackText,
  takeoverStepTone,
  type TakeoverOutcome,
} from '../firewall-takeover'

const props = defineProps<{
  result: FirewallTakeoverResult
  outcome: TakeoverOutcome
}>()

const alertType = computed(() => {
  switch (props.outcome.tone) {
    case 'success':
      return 'success' as const
    case 'warning':
      return 'warning' as const
    case 'danger':
      return 'error' as const
    default:
      return 'info' as const
  }
})

const rows = computed(() =>
  (props.result.steps ?? []).map((step, index) => ({
    ...step,
    key: `${step.step}-${step.backend}-${index}`,
  })),
)
const columns = [
  { title: '步骤', slotName: 'step', width: 200 },
  { title: '后端', slotName: 'backend', width: 120 },
  { title: '结果', slotName: 'state', width: 96 },
  { title: '说明', slotName: 'detail', width: 300 },
]

const facts = computed(() => [
  { key: 'target', label: '接管目标', value: takeoverLabel(props.result.target) },
  { key: 'mode', label: '管理后端', value: `${props.result.previous_mode} → ${props.result.mode}` },
  { key: 'changed', label: '主机变更', value: props.result.changed ? '已变更' : '未变更' },
  { key: 'created', label: '新建标记组', value: String(props.result.created.length) },
  { key: 'skipped', label: '跳过已存在', value: String(props.result.skipped) },
  {
    key: 'snapshots',
    label: '快照',
    value: formatBytes(props.result.snapshot_total_bytes),
  },
])

const rollback = computed(() => takeoverRollbackText(props.result.rollback))
const persistFailed = computed(
  () => props.result.persist.attempted && !props.result.persist.saved,
)
</script>

<template>
  <div class="stack">
    <UiAlert :type="alertType" :title="outcome.text">
      <span v-for="(note, index) in outcome.notes" :key="`n-${index}`" class="note-line">
        {{ note }}
      </span>
    </UiAlert>

    <UiAlert v-if="persistFailed" type="error" title="目标未持久化">
      {{ result.persist.detail || '保存失败' }}；重启后可能丢失。本版本不会把未持久化说成成功。
    </UiAlert>

    <UiAlert v-if="rollback" type="warning" title="回滚结果">
      {{ rollback }}
      <span v-if="result.rollback.detail">（{{ result.rollback.detail }}）</span>
    </UiAlert>

    <dl class="facts">
      <div v-for="fact in facts" :key="fact.key">
        <dt>{{ fact.label }}</dt>
        <dd>{{ fact.value }}</dd>
      </div>
    </dl>

    <section v-if="rows.length" class="block">
      <h4>执行步骤（{{ rows.length }}）</h4>
      <UiTable
        :columns="columns"
        :data="rows"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 716 }"
        row-key="key"
        size="small"
        stripe
      >
        <template #step="{ record }"><span class="mono">{{ record.step }}</span></template>
        <template #backend="{ record }">{{ record.backend || '—' }}</template>
        <template #state="{ record }">
          <UiTag size="small" :color="statusColor(takeoverStepTone(record))">
            {{ record.ok ? '成功' : '失败' }}
          </UiTag>
        </template>
        <template #detail="{ record }">
          <span class="cell-sub">{{ record.detail || '—' }}</span>
        </template>
      </UiTable>
    </section>

    <UiAlert
      v-for="(warning, index) in result.warnings"
      :key="`w-${index}`"
      type="warning"
    >
      {{ warning }}
    </UiAlert>
  </div>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.note-line {
  display: block;
  overflow-wrap: anywhere;
}

.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(180px, 100%), 1fr));
  gap: var(--sp-8) var(--sp-12);
  margin: 0;
}

.facts div {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.facts dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.facts dd {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: var(--fs-hint);
}

.block {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.block h4 {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-hint);
}

.cell-sub {
  display: block;
  overflow-wrap: anywhere;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
}
</style>
