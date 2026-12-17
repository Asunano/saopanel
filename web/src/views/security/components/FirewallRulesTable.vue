<script setup lang="ts">
// The read-only rule table. It filters what the agent already returned; it
// never writes, reorders or deletes a rule. Managed means the rule carries a
// saopanel:<16 hex> marker; every other row is an operator's own rule shown
// unchanged.
import { computed, ref } from 'vue'
import type { FirewallInventoryRule } from '../../../api/security'
import {
  EmptyState,
  UiButton,
  UiCard,
  UiSelect,
  UiTable,
  UiTag,
  statusColor,
} from '../../../components/ui'
import { useNarrow } from '../../../composables/useNarrow'
import {
  actionLabel,
  actionTone,
  backendLabel,
  backendRank,
  directionLabel,
  familyLabel,
  filterRules,
  groupRulesByMarker,
  protocolLabel,
  ruleNote,
  ruleStatusAtText,
  ruleStatusView,
  ruleTimeRows,
} from '../firewall-format'

const props = defineProps<{ rules: FirewallInventoryRule[] }>()

const backend = ref('')
const family = ref('')
const managed = ref('')
const docker = ref('')

const backendOptions = computed(() => {
  const names = [...new Set(props.rules.map((rule) => rule.backend))].sort(
    (a, b) => backendRank(a) - backendRank(b),
  )
  return [
    { label: '全部后端', value: '' },
    ...names.map((name) => ({ label: backendLabel(name), value: name })),
  ]
})

const familyOptions = computed(() => {
  const names = [...new Set(props.rules.map((rule) => rule.family))].sort()
  return [
    { label: '全部协议族', value: '' },
    ...names.map((name) => ({ label: familyLabel(name), value: name })),
  ]
})

const managedOptions = [
  { label: '全部规则', value: '' },
  { label: '面板管理', value: 'managed' },
  { label: '外部规则', value: 'external' },
]

const dockerOptions = [
  { label: '全部规则', value: '' },
  { label: 'Docker 相关', value: 'docker' },
  { label: '非 Docker', value: 'other' },
]

const narrowed = computed(() =>
  Boolean(backend.value || family.value || managed.value || docker.value),
)

const filtered = computed(() =>
  filterRules(props.rules, {
    backend: backend.value,
    family: family.value,
    managed: managed.value,
    docker: docker.value,
  }),
)

const grouped = computed(() => groupRulesByMarker(filtered.value))
// Status and time are optional fields of a managed marker. Null/empty means
// "the backend did not report it" and the cell prints a dash, never a guess.
const rows = computed(() =>
  grouped.value.rows.map((row) => ({
    ...row,
    statusView: ruleStatusView(row.status),
    statusAtText: ruleStatusAtText(row),
    timeRows: ruleTimeRows(row),
    groupLabel: row.groupKey
      ? row.groupKey.startsWith('saopanel:')
        ? row.groupKey
        : `saopanel:${row.groupKey}`
      : '',
  })),
)

function reset() {
  backend.value = ''
  family.value = ''
  managed.value = ''
  docker.value = ''
}

const narrow = useNarrow()
const wideColumns = [
  { title: '标记组', slotName: 'marker', width: 190 },
  { title: '协议', slotName: 'protocol', width: 88 },
  { title: '端口', slotName: 'ports', width: 120 },
  { title: '动作', slotName: 'action', width: 104 },
  { title: '方向', slotName: 'direction', width: 88 },
  { title: '来源', slotName: 'source', width: 150 },
  { title: '目标', slotName: 'destination', width: 150 },
  { title: '后端 / 链', slotName: 'chain', width: 220 },
  { title: '状态', slotName: 'status', width: 108 },
  { title: '时间', slotName: 'time', width: 176 },
  { title: '备注', slotName: 'comment', width: 200 },
  { title: '管理', slotName: 'managed', width: 96 },
]
const narrowColumns = [
  { title: '端口', slotName: 'ports', width: 112 },
  { title: '动作', slotName: 'action', width: 96 },
  { title: '后端 / 链', slotName: 'chain', width: 184 },
  { title: '状态', slotName: 'status', width: 100 },
  { title: '管理', slotName: 'managed', width: 96 },
]
const columns = computed(() => (narrow.value ? narrowColumns : wideColumns))
const scroll = computed(() => ({ x: '100%', minWidth: narrow.value ? 620 : 1540 }))
</script>

<template>
  <UiCard title="规则">
    <template #extra>
      <span class="hint">
        {{ rows.length }} / {{ rules.length }} 条 · {{ grouped.groups }} 个标记组
      </span>
    </template>
    <p class="hint lead">
      只读展示探测到的运行时规则；同一 saopanel 标记的规则相邻成组。只有带标记的规则会被面板管理，
      其余规则不会被修改。状态与时间只来自面板元数据；没有记录时显示“—”，不会补一个时间。
    </p>
    <div class="filters">
      <label class="filter">
        <span>后端</span>
        <UiSelect v-model="backend" :options="backendOptions" size="small" aria-label="后端" />
      </label>
      <label class="filter">
        <span>协议族</span>
        <UiSelect v-model="family" :options="familyOptions" size="small" aria-label="协议族" />
      </label>
      <label class="filter">
        <span>管理</span>
        <UiSelect v-model="managed" :options="managedOptions" size="small" aria-label="管理" />
      </label>
      <label class="filter">
        <span>Docker</span>
        <UiSelect v-model="docker" :options="dockerOptions" size="small" aria-label="Docker" />
      </label>
      <UiButton v-if="narrowed" size="small" class="reset" @click="reset">清除筛选</UiButton>
    </div>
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
          :kind="narrowed ? 'filtered' : 'empty'"
          :title="narrowed ? '没有匹配的规则' : '没有读到防火墙规则'"
          :reason="
            narrowed
              ? '当前后端、协议族或标记筛选下没有规则。'
              : '已探测到的后端没有返回运行时规则，或规则读取被拒绝。'
          "
          :next="narrowed ? '清除筛选后查看全部规则。' : '检查上方后端告警后刷新清单。'"
          :cta="narrowed ? '清除筛选' : ''"
          @action="reset"
        />
      </template>
      <template #marker="{ record }">
        <span v-if="record.groupKey" class="mono">{{ record.groupLabel }}</span>
        <span v-if="record.groupKey" class="cell-sub">
          {{ record.groupPosition === 0 ? `组内 ${record.groupSize} 条` : '↳ 同组' }}
        </span>
        <span v-if="!record.groupKey" class="hint">外部规则</span>
      </template>
      <template #protocol="{ record }">{{ protocolLabel(record.protocol) }}</template>
      <template #ports="{ record }">
        <span class="mono">{{ record.ports || 'any' }}</span>
      </template>
      <template #action="{ record }">
        <UiTag size="small" :color="statusColor(actionTone(record.action))">
          {{ actionLabel(record.action) }}
        </UiTag>
      </template>
      <template #direction="{ record }">{{ directionLabel(record.direction) }}</template>
      <template #source="{ record }">
        <span class="mono">{{ record.source || 'any' }}</span>
        <span v-if="record.in_interface" class="cell-sub">入接口 {{ record.in_interface }}</span>
      </template>
      <template #destination="{ record }">
        <span class="mono">{{ record.destination || 'any' }}</span>
        <span v-if="record.out_interface" class="cell-sub">出接口 {{ record.out_interface }}</span>
      </template>
      <template #chain="{ record }">
        <span class="chain">{{ backendLabel(record.backend) }} · {{ record.chain }}</span>
        <span class="cell-sub mono">
          {{ familyLabel(record.family) }} · {{ record.table }}
        </span>
        <span v-if="record.docker || record.zone" class="cell-tags">
          <UiTag v-if="record.docker" size="small" color="orange">Docker</UiTag>
          <UiTag v-if="record.zone" size="small" color="gray">{{ record.zone }}</UiTag>
        </span>
      </template>
      <template #status="{ record }">
        <UiTag
          v-if="record.statusView"
          size="small"
          :color="statusColor(record.statusView.tone)"
          :title="record.statusView.hint"
        >
          {{ record.statusView.text }}
        </UiTag>
        <span v-else class="hint">—</span>
        <span v-if="record.statusAtText" class="cell-sub">{{ record.statusAtText }}</span>
      </template>
      <template #time="{ record }">
        <span v-for="row in record.timeRows" :key="row.key" class="cell-sub">
          {{ row.label }} {{ row.value }}
        </span>
        <span v-if="record.timeRows.length === 0" class="hint">—</span>
      </template>
      <template #comment="{ record }">
        <span class="note" :title="record.raw">{{ ruleNote(record) }}</span>
        <span v-if="record.note && record.note !== record.comment" class="cell-sub">
          面板备注 {{ record.note }}
        </span>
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

.filters {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(160px, 100%), 1fr));
  align-items: end;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.filter {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.filter span {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.reset {
  justify-self: start;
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
