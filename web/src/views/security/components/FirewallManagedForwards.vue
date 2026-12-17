<script setup lang="ts">
// Editable DNAT groups. The inventory Forward DTO has no marker field, so the
// id is parsed from the backend comment; a managed row whose marker is
// unreadable stays visible with delete disabled instead of guessing an id.
import { computed } from 'vue'
import { EmptyState, UiButton, UiCard, UiTable } from '../../../components/ui'
import {
  backendLabel,
  familyLabel,
  forwardTarget,
  protocolLabel,
  timestamp,
} from '../firewall-format'
import type { ManagedForward } from '../firewall-write'

const props = defineProps<{
  forwards: ManagedForward[]
  canWrite: boolean
  canForward: boolean
  writeReason: string
  busyId: string
}>()
const emit = defineEmits<{
  (e: 'add'): void
  (e: 'delete', forward: ManagedForward): void
}>()

const rows = computed(() => props.forwards.map((forward) => ({ ...forward, key: forward.id || forward.raw })))
const canAdd = computed(() => props.canWrite && props.canForward)
const addReason = computed(() =>
  props.canWrite
    ? '后端能力没有 DNAT 后端（iptables / ip6tables / nftables）；firewalld 与 UFW 不支持 DNAT'
    : props.writeReason,
)
const columns = computed(() => [
  { title: '公网端口', slotName: 'public', width: 120 },
  { title: '协议', slotName: 'protocol', width: 88 },
  { title: '目标', slotName: 'target', width: 200 },
  { title: '来源', slotName: 'source', width: 140 },
  { title: '后端', slotName: 'backend', width: 140 },
  { title: '备注', slotName: 'note', width: 200 },
  { title: '操作', slotName: 'actions', width: 96 },
])
</script>

<template>
  <UiCard title="面板管理的端口转发">
    <template #extra>
      <div class="head">
        <span class="hint">{{ rows.length }} 组</span>
        <UiButton size="small" :disabled="!canAdd" :title="canAdd ? '' : addReason" @click="emit('add')">添加转发</UiButton>
        <span v-if="!canAdd && addReason" class="hint" role="status">{{ addReason }}</span>
        <span v-if="!canWrite && writeReason" class="hint" role="status">{{ writeReason }}</span>
      </div>
    </template>
    <p class="hint lead">
      只管理带面板标记的 DNAT；Docker 的 NAT 链不在此处增删。inventory 的 Forward 没有 marker 字段时，从后端注释解析。
    </p>
    <UiTable
      :columns="columns"
      :data="rows"
      :pagination="false"
      :scroll="{ x: '100%', minWidth: 1040 }"
      row-key="key"
      size="small"
      stripe
    >
      <template #empty>
        <EmptyState
          kind="empty"
          title="还没有面板管理的端口转发"
          reason="外部 DNAT 仍在上方只读转发表中显示；只有带 saopanel 标记的转发可在这里删除。"
          next="用“添加转发”创建第一组，或先去只读表确认现有规则。"
        />
      </template>
      <template #public="{ record }"><span class="mono">{{ record.public_port || '—' }}</span></template>
      <template #protocol="{ record }">{{ protocolLabel(record.protocol) }}</template>
      <template #target="{ record }"><span class="mono">{{ forwardTarget(record) }}</span></template>
      <template #source="{ record }"><span class="mono">{{ record.source || 'any' }}</span></template>
      <template #backend="{ record }">
        {{ backendLabel(record.backend) }}
        <span class="cell-sub">{{ familyLabel(record.family) }}</span>
      </template>
      <template #note="{ record }">
        <span class="note">{{ record.note || '—' }}</span>
        <span class="cell-sub mono">{{ record.id ? `saopanel:${record.id}` : 'marker 无法解析' }}</span>
        <span v-if="record.createdAt" class="cell-sub">创建 {{ timestamp(record.createdAt) }}</span>
      </template>
      <template #actions="{ record }">
        <UiButton
          size="small"
          status="danger"
          :disabled="!canWrite || !record.canDelete || busyId === record.id"
          :title="!canWrite ? writeReason : !record.canDelete ? '无法从后端注释解析出 16 hex 规则 ID' : ''"
          @click="emit('delete', record)"
        >
          删除
        </UiButton>
        <span v-if="!record.canDelete" class="cell-sub warn">无法从后端注释解析出 16 hex 规则 ID</span>
      </template>
    </UiTable>
  </UiCard>
</template>

<style scoped>
.lead {
  margin: 0 0 var(--sp-12);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.cell-sub {
  display: block;
  overflow-wrap: anywhere;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.note {
  display: block;
  overflow-wrap: anywhere;
}

.warn {
  color: rgb(var(--warning-6));
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
