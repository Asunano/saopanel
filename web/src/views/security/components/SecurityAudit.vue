<script setup lang="ts">
// Security writes (SSH hardening, firewall changes, approvals) land in the
// hash-chained audit trail. The logs module owns the query surface; this tab
// only wraps it in the same card rhythm as the rest of the security page.
import { UiCard } from '../../../components/ui'
import AuditPanel from '../../logs/components/AuditPanel.vue'
</script>

<template>
  <UiCard :bordered="false" title="安全审计">
    <p class="hint">
      登录、审批、SSH 加固和防火墙变更都写入哈希链；这里只读，删除和归档由日志生命周期管理。
    </p>
    <AuditPanel />
  </UiCard>
</template>

<style scoped>
.hint {
  margin: 0 0 var(--sp-16);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
