<script setup lang="ts">
// The editable half of the firewall page: one row per marker group a POST
// created. Expanding the inventory rows back into groups is required because
// delete takes the group id and there is no per-expanded-row id. External
// rules never appear here; they stay in the read-only inventory table.
import { computed } from 'vue'
import type { StatusTone } from '../../../components/ui'
import { EmptyState, UiButton, UiCard, UiTable, UiTag, statusColor } from '../../../components/ui'
import {
  actionLabel,
  actionTone,
  backendLabel,
  directionLabel,
  familyLabel,
  protocolLabel,
  timestamp,
} from '../firewall-format'
import type { ManagedRuleGroup } from '../firewall-write'

const props = defineProps<{
  groups: ManagedRuleGroup[]
  canWrite: boolean
  writeReason: string
  busyId: string
}>()
const emit = defineEmits<{
  (e: 'edit', group: ManagedRuleGroup): void
  (e: 'delete', group: ManagedRuleGroup): void
}>()

const rows = computed(() => props.groups.map((group) => ({ ...group, key: group.id })))
const columns = [
  { title: '协议', slotName: 'protocol', width: 84 },
  { title: '端口', slotName: 'ports', width: 140 },
  { title: '策略', slotName: 'action', width: 92 },
  { title: '方向', slotName: 'direction', width: 84 },
  { title: '来源', slotName: 'source', width: 180 },
  { title: '备注', slotName: 'note', width: 200 },
  { title: '规则', slotName: 'count', width: 72 },
  { title: '操作', slotName: 'actions', width: 140 },
]

function familyText(group: ManagedRuleGroup): string {
  return group.families.map(familyLabel).join(' + ') || '未知'
}

function tone(action: string): StatusTone {
  return action === 'mixed' ? 'warning' : actionTone(action)
}
</script>

<template>
  <UiCard title="面板管理的端口规则">
    <template #extra>
      <span class="hint">{{ rows.length }} 组</span>
    </template>
    <p class="hint lead">
      只显示带 <code>saopanel:&lt;16 hex&gt;</code> 标记的规则组；修改会删除旧组再新增，删除必须输入规则 ID。
    </p>
    <p v-if="!canWrite && writeReason" class="hint warn" role="status">{{ writeReason }}</p>
    <UiTable
      :columns="columns"
      :data="rows"
      :pagination="false"
      :scroll="{ x: '100%', minWidth: 1080 }"
      row-key="key"
      size="small"
      stripe
    >
      <template #empty>
        <EmptyState
          kind="empty"
          title="还没有面板管理的端口规则"
          reason="清单里的外部规则只读显示；面板只会管理自己写入的 saopanel 标记规则。"
          next="用上方“添加端口规则”创建第一组。"
        />
      </template>
      <template #protocol="{ record }">
        {{ protocolLabel(record.protocol) }}
        <span class="cell-sub">{{ familyText(record) }}</span>
      </template>
      <template #ports="{ record }">
        <span class="mono">{{ record.ports.join(',') || 'any' }}</span>
        <span v-if="record.docker" class="cell-sub warn">含 Docker 发布端口</span>
      </template>
      <template #action="{ record }">
        <UiTag size="small" :color="statusColor(tone(record.action))">
          {{ record.action === 'mixed' ? '混合策略' : actionLabel(record.action) }}
        </UiTag>
      </template>
      <template #direction="{ record }">{{ directionLabel(record.direction) }}</template>
      <template #source="{ record }">
        <span class="mono">{{ record.sources.join(', ') || '所有 IP' }}</span>
        <span class="cell-sub">{{ record.backend ? backendLabel(record.backend.split(' / ')[0]) : '' }}</span>
      </template>
      <template #note="{ record }">
        <span class="note">{{ record.note || '—' }}</span>
        <span class="cell-sub mono">{{ record.marker }}</span>
        <span v-if="record.createdAt" class="cell-sub">
          创建 {{ timestamp(record.createdAt) }}
        </span>
      </template>
      <template #count="{ record }">{{ record.count }}</template>
      <template #actions="{ record }">
        <div class="actions">
          <UiButton
            size="small"
            :disabled="!canWrite || busyId === record.id"
            :title="canWrite ? '' : writeReason"
            @click="emit('edit', record)"
          >
            修改
          </UiButton>
          <UiButton
            size="small"
            status="danger"
            :disabled="!canWrite || busyId === record.id"
            :title="canWrite ? '' : writeReason"
            @click="emit('delete', record)"
          >
            删除
          </UiButton>
        </div>
      </template>
    </UiTable>
  </UiCard>
</template>

<style scoped>
.lead {
  margin: 0 0 var(--sp-12);
}

.cell-sub {
  display: block;
  overflow-wrap: anywhere;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.warn {
  color: rgb(var(--warning-6));
}

.note {
  display: block;
  overflow-wrap: anywhere;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

code {
  font-family: var(--font-mono);
}
</style>
