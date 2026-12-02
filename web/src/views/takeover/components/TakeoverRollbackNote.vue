<script setup lang="ts">
import { computed } from 'vue'
import { StatusTag, type StatusTone } from '../../../components/ui'

const props = defineProps<{
  backupTarget?: string
  rolledBack?: boolean
  failed?: boolean
  applied?: boolean
}>()

const tone = computed<StatusTone>(() => {
  if (props.rolledBack) return 'success'
  if (props.failed) return 'danger'
  if (props.applied) return 'info'
  return 'neutral'
})
const label = computed(() => {
  if (props.rolledBack) return '已自动回滚'
  if (props.failed) return '回滚未确认'
  if (props.applied) return '备份可用于撤销'
  return '失败自动回滚'
})
</script>

<template>
  <details class="rollback" :open="applied || rolledBack || failed">
    <summary>
      <span>回滚方案与备份</span>
      <StatusTag :tone="tone" :text="label" />
    </summary>
    <div class="body">
      <p>
        应用过程中如果 <code>nginx -t</code> 或 reload 失败，agent 会使用备份恢复
        <code>nginx.conf</code>、删除本次创建的软链，并重新 reload。
      </p>
      <p>
        备份目录：<code>{{ backupTarget || '生成预演计划后显示' }}</code>
      </p>
      <p class="hint">
        当前接管 API 没有独立的手动回滚端点；已成功接管后如需撤销，请按上述备份目录人工恢复，
        并在宿主执行 <code>nginx -t</code> 与 <code>nginx -s reload</code>。
      </p>
    </div>
  </details>
</template>

<style scoped>
.rollback {
  min-width: 0;
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 600;
  cursor: pointer;
}

.body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.body p {
  margin: 0;
  overflow-wrap: anywhere;
}

code {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
}
</style>
