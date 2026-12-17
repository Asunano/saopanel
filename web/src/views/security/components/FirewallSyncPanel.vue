<script setup lang="ts">
// Sync is a reconciliation report, not a database sync: this backend has no
// panel rule table, so marker rows read from the host are the source of truth.
// The report names malformed/multi-backend markers and changes nothing.
import { computed } from 'vue'
import type { FirewallSyncReport } from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiModal,
  UiSkeleton,
  UiTable,
  UiTag,
  statusColor,
} from '../../../components/ui'
import { backendLabel, timestamp } from '../firewall-format'
import {
  managementModeLabel,
  syncIssueLabel,
  syncIssueTone,
  syncSummary,
} from '../firewall-ops'

const props = defineProps<{
  visible: boolean
  loading: boolean
  error: string
  report: FirewallSyncReport | null
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'refresh'): void
}>()

const columns = [
  { title: '标记', slotName: 'marker', width: 220 },
  { title: '后端', slotName: 'backends', width: 160 },
  { title: '条数', slotName: 'count', width: 64 },
  { title: '规则 ref', slotName: 'refs', width: 260 },
  { title: '转发 ref', slotName: 'forwards', width: 200 },
]
const summary = computed(() => syncSummary(props.report))
const rows = computed(() =>
  (props.report?.markers ?? []).map((marker) => ({ ...marker, key: marker.marker })),
)
const issues = computed(() => props.report?.issues ?? [])
const warnings = computed(() => props.report?.warnings ?? [])
</script>

<template>
  <UiModal
    :visible="visible"
    title="同步规则（只读对账）"
    :width="900"
    :busy="loading"
    @cancel="emit('update:visible', false)"
  >
    <div class="stack">
      <UiAlert type="info" title="marker 是唯一事实来源">
        面板没有规则数据库，因此同步只重新读取主机、按 <code>saopanel:&lt;16 hex&gt;</code>
        汇总，并列出对账问题。不修改、不迁移、不删除任何主机规则。
      </UiAlert>
      <UiAlert v-if="error" type="error" title="同步对账失败">{{ error }}</UiAlert>

      <div class="head">
        <div class="chips">
          <UiTag size="small" color="gray">{{ `标记组 ${summary.markers}` }}</UiTag>
          <UiTag size="small" color="arcoblue">{{ `规则行 ${summary.rules}` }}</UiTag>
          <UiTag size="small" :color="statusColor(summary.issues ? 'warning' : 'success')">
            {{ `问题 ${summary.issues}` }}
          </UiTag>
          <UiTag size="small" color="orange">{{ `标识不合法 ${summary.malformed}` }}</UiTag>
          <UiTag size="small" color="red">{{ `跨后端 ${summary.multiBackend}` }}</UiTag>
        </div>
        <span v-if="report" class="hint">
          管理后端 {{ managementModeLabel(report.management_backend || report.configured_mode) }}
          · {{ timestamp(report.generated_at) }}
        </span>
        <UiButton size="small" :loading="loading" @click="emit('refresh')">重新对账</UiButton>
      </div>

      <UiSkeleton v-if="loading" :animation="true" />

      <template v-else-if="report">
        <UiAlert v-for="(warning, index) in warnings" :key="`${index}-${warning}`" type="warning">
          {{ warning }}
        </UiAlert>

        <UiTable
          :columns="columns"
          :data="rows"
          :pagination="false"
          :scroll="{ x: '100%', minWidth: 904 }"
          row-key="key"
          size="small"
          stripe
        >
          <template #empty>
            <p class="hint">主机上没有 saopanel 标记规则。</p>
          </template>
          <template #marker="{ record }">
            <span class="mono">{{ record.marker }}</span>
          </template>
          <template #backends="{ record }">
            {{ record.backends.map(backendLabel).join(' / ') || '—' }}
          </template>
          <template #count="{ record }">{{ record.count }}</template>
          <template #refs="{ record }">
            <span class="mono">{{ record.rule_refs.join(', ') || '—' }}</span>
          </template>
          <template #forwards="{ record }">
            <span class="mono">{{ record.forward_refs?.join(', ') || '—' }}</span>
          </template>
        </UiTable>

        <div v-if="issues.length" class="issues">
          <h4>对账问题（{{ issues.length }}）</h4>
          <div v-for="(issue, index) in issues" :key="`${index}-${issue.code}-${issue.marker}`" class="issue">
            <UiTag size="small" :color="statusColor(syncIssueTone(issue))">
              {{ syncIssueLabel(issue.code) }}
            </UiTag>
            <span class="mono">{{ issue.marker || issue.ref || '—' }}</span>
            <span class="hint">{{ issue.detail }}</span>
          </div>
        </div>
        <p v-else class="hint">没有检测到对账问题。</p>

      </template>

      <p v-else class="hint">还没有对账结果。</p>
    </div>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="loading" @click="emit('update:visible', false)">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.head,
.chips,
.issue,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.actions {
  justify-content: flex-end;
}

.issues {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.issues h4 {
  margin: 0;
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

code {
  font-family: var(--font-mono);
}
</style>
