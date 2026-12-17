<script setup lang="ts">
// Persistence is a claim about reboot survival, so it gets its own panel: the
// last recorded attempt, what each backend would use, and a "save now" button
// that never renders saved=false as success.
import { computed } from 'vue'
import type {
  FirewallPersistResult,
  FirewallPersistStatusResponse,
} from '../../../api/security'
import { UiAlert, UiButton, UiCard, UiSkeleton, UiTag, statusColor } from '../../../components/ui'
import { backendLabel, timestamp } from '../firewall-format'
import {
  persistBackendView,
  persistRecordView,
  persistStatusWarnings,
} from '../firewall-ops'

const props = defineProps<{
  status: FirewallPersistStatusResponse | null
  loading: boolean
  error: string
  canPersist: boolean
  reason: string
  saving: boolean
  result: FirewallPersistResult | null
}>()
const emit = defineEmits<{
  (e: 'refresh'): void
  (e: 'save'): void
}>()

const record = computed(() => persistRecordView(props.status?.last_save))
const warnings = computed(() => persistStatusWarnings(props.status))
</script>

<template>
  <UiCard title="持久化状态" class="persist-card">
    <template #extra>
      <div class="head-actions">
        <UiButton size="small" :loading="loading" @click="emit('refresh')">刷新状态</UiButton>
        <UiButton
          type="primary"
          size="small"
          :loading="saving"
          :disabled="!canPersist"
          :title="canPersist ? '' : reason"
          @click="emit('save')"
        >
          立即保存
        </UiButton>
        <span v-if="!canPersist && reason" class="hint" role="status">{{ reason }}</span>
      </div>
    </template>

    <div class="persist-stack">
      <UiAlert v-if="error" type="warning" title="持久化状态不可用">{{ error }}</UiAlert>
      <UiSkeleton v-if="loading && !status" :animation="true" />

      <template v-else>
        <div class="last">
          <UiTag size="small" :color="statusColor(record.tone)">{{ record.text }}</UiTag>
          <span v-if="status?.last_save" class="hint">
            {{ backendLabel(status.last_save.backend) }} · {{ timestamp(status.last_save.at) }}
            <template v-if="status.last_save.detail"> · {{ status.last_save.detail }}</template>
          </span>
          <span v-else class="hint">
            面板只记录自己发起的保存；没有记录不等于主机不会在重启后恢复。
          </span>
        </div>
        <p v-for="note in record.notes" :key="note" class="hint">{{ note }}</p>

        <div v-if="result" class="last">
          <UiTag size="small" :color="statusColor(result.persist.saved ? 'success' : 'danger')">
            {{ result.persist.saved ? '刚刚保存成功' : '刚刚保存失败' }}
          </UiTag>
          <span class="hint">
            {{ result.persist.tool || result.backend }} · {{ result.persist.path || '无路径' }}
            <template v-if="result.persist.detail"> · {{ result.persist.detail }}</template>
          </span>
        </div>

        <div v-if="status?.backends.length" class="backends">
          <div v-for="row in status.backends" :key="row.backend" class="backend-row">
            <span class="backend-name">{{ backendLabel(row.backend) }}</span>
            <UiTag size="small" :color="statusColor(persistBackendView(row).tone)">
              {{ persistBackendView(row).text }}
            </UiTag>
            <span v-if="row.detail" class="hint">{{ row.detail }}</span>
          </div>
        </div>
        <p v-else-if="status" class="hint">后端没有返回保存工具列表。</p>

        <UiAlert v-for="(warning, index) in warnings" :key="`${index}-${warning}`" type="warning">
          {{ warning }}
        </UiAlert>
        <p class="hint">
          保存顺序由后端决定（优先 netfilter-persistent，否则 rules.v4 / rules.v6）；面板不会自动安装保存工具。
          <code>saved=false</code> 表示规则已生效但未持久化。
        </p>
      </template>
    </div>
  </UiCard>
</template>

<style scoped>
.persist-stack {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.head-actions,
.last,
.backend-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.backends {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.backend-name {
  min-width: var(--size-96);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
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
