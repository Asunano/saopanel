<script setup lang="ts">
// DNAT/forward rows are read-only in P13-1. The table exists so an operator
// can see a published redirect that the main rule list cannot express, not so
// the panel can edit it.
import { computed } from 'vue'
import type { FirewallInventoryForward } from '../../../api/security'
import {
  EmptyState,
  UiCard,
  UiTable,
  UiTag,
  statusColor,
} from '../../../components/ui'
import { useNarrow } from '../../../composables/useNarrow'
import {
  backendLabel,
  familyLabel,
  forwardTarget,
  protocolLabel,
  ruleNote,
} from '../firewall-format'

const props = defineProps<{ forwards: FirewallInventoryForward[] }>()

const rows = computed(() =>
  props.forwards.map((forward) => ({ ...forward, key: `${forward.backend}:${forward.ref}` })),
)

const narrow = useNarrow()
const wideColumns = [
  { title: '公网端口', slotName: 'public', width: 120 },
  { title: '协议', slotName: 'protocol', width: 88 },
  { title: '目标', slotName: 'target', width: 200 },
  { title: '来源', slotName: 'source', width: 150 },
  { title: '后端 / 链', slotName: 'chain', width: 200 },
  { title: '备注', slotName: 'note', width: 200 },
  { title: '管理', slotName: 'managed', width: 96 },
]
const narrowColumns = [
  { title: '公网端口', slotName: 'public', width: 112 },
  { title: '目标', slotName: 'target', width: 180 },
  { title: '后端 / 链', slotName: 'chain', width: 168 },
]
const columns = computed(() => (narrow.value ? narrowColumns : wideColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 480 : 1120 }))
</script>

<template>
  <UiCard title="端口转发（只读）">
    <template #extra>
      <span class="hint">{{ rows.length }} 条</span>
    </template>
    <p class="hint lead">
      只读展示 DNAT/转发规则；本阶段不新增、不删除、不改写转发。
    </p>
    <UiTable
      :columns="columns"
      :data="rows"
      :pagination="false"
      :scroll="scroll"
      row-key="key"
      size="small"
      stripe
    >
      <template #empty>
        <EmptyState
          kind="empty"
          title="没有读到转发规则"
          reason="当前后端没有 DNAT/转发条目，或 /proc/sys/net/ipv4/ip_forward 未开启。"
          next="转发规则只读展示，不会在这里被创建。"
        />
      </template>
      <template #public="{ record }">
        <span class="mono">{{ record.public_port || '—' }}</span>
      </template>
      <template #protocol="{ record }">{{ protocolLabel(record.protocol) }}</template>
      <template #target="{ record }">
        <span class="mono">{{ forwardTarget(record) }}</span>
      </template>
      <template #source="{ record }">
        <span class="mono">{{ record.source || 'any' }}</span>
      </template>
      <template #chain="{ record }">
        <span class="chain">{{ backendLabel(record.backend) }} · {{ record.chain }}</span>
        <span class="cell-sub mono">{{ familyLabel(record.family) }} · {{ record.table }}</span>
        <span v-if="record.docker" class="cell-tags">
          <UiTag size="small" color="orange">Docker</UiTag>
        </span>
      </template>
      <template #note="{ record }">
        <span class="note" :title="record.raw">{{ ruleNote(record) }}</span>
      </template>
      <template #managed="{ record }">
        <UiTag size="small" :color="statusColor(record.managed ? 'success' : 'neutral')">
          {{ record.managed ? '面板' : '外部' }}
        </UiTag>
      </template>
    </UiTable>
  </UiCard>
</template>

<style scoped>
.lead {
  margin: 0 0 var(--sp-12);
}

.chain {
  display: block;
  overflow-wrap: anywhere;
}

.cell-sub {
  display: block;
  overflow-wrap: anywhere;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.cell-tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
  margin-top: var(--sp-4);
}

.note {
  display: block;
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
