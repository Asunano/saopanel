<script setup lang="ts">
// The preview is the only thing an operator sees before a host-changing apply.
// Every row here comes from POST /v1/firewall/takeover/preview: the detection
// verdict, what each involved backend would snapshot, which marker groups
// would migrate (and which would not), the SSH/panel guard and the blockers.
// Nothing is summarised into a nicer truth: unsupported and invalid rows stay
// visible with the agent's own reason.
import { computed } from 'vue'
import type {
  FirewallTakeoverPreview,
  FirewallTakeoverSnapshot,
} from '../../../api/security'
import { UiAlert, UiTable, UiTag, statusColor } from '../../../components/ui'
import {
  formatBytes,
  takeoverConflictText,
  takeoverGroupLabel,
  takeoverOutcomeLabel,
  takeoverOutcomeTone,
  type TakeoverPreviewView,
} from '../firewall-takeover'

const props = defineProps<{
  preview: FirewallTakeoverPreview
  model: TakeoverPreviewView
}>()

const alertType = computed(() => {
  switch (props.model.tone) {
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

const facts = computed(() => {
  const rows: Array<{ key: string; label: string; value: string }> = [
    { key: 'current', label: '当前检测', value: props.model.current },
  ]
  if (props.model.target) rows.push({ key: 'target', label: '接管目标', value: props.model.target })
  if (props.model.targetActive) {
    rows.push({ key: 'active', label: '目标状态', value: props.model.targetActive })
  }
  rows.push({ key: 'snapshots', label: '快照', value: props.model.snapshotTotal })
  rows.push({ key: 'guard', label: 'SSH/面板 guard', value: props.model.guard })
  if (props.preview.source_backends.length) {
    rows.push({
      key: 'sources',
      label: '将被停用的活跃源',
      value: props.preview.source_backends.join(' / '),
    })
  }
  return rows
})

const chips = computed(() => props.model.chips)
const conflicts = computed(() =>
  [...(props.preview.current.conflicts ?? []), ...(props.preview.conflicts ?? [])].map(
    takeoverConflictText,
  ),
)

const groups = computed(() =>
  (props.preview.groups ?? []).map((group, index) => ({
    ...group,
    key: `${group.marker}-${group.backend}-${index}`,
    label: takeoverGroupLabel(group),
  })),
)
const columns = [
  { title: '结果', slotName: 'outcome', width: 104 },
  { title: '标记', slotName: 'marker', width: 210 },
  { title: '规则', slotName: 'rule', width: 320 },
  { title: '展开', slotName: 'count', width: 72 },
  { title: '原因', slotName: 'reason', width: 280 },
]

function snapshotRow(snapshot: FirewallTakeoverSnapshot, index: number) {
  return {
    ...snapshot,
    key: `${snapshot.backend}-${snapshot.kind}-${index}`,
  }
}

const snapshots = computed(() =>
  (props.preview.snapshots ?? []).map((snapshot, index) => snapshotRow(snapshot, index)),
)
</script>

<template>
  <div class="stack">
    <UiAlert :type="alertType" :title="model.text">
      {{ model.current }}
    </UiAlert>

    <div class="chips">
      <UiTag v-for="chip in chips" :key="chip.key" size="small" :color="statusColor(chip.tone)">
        {{ `${chip.label} ${chip.value}` }}
      </UiTag>
      <UiTag size="small" color="arcoblue">{{ `标记组 ${model.markerGroups}` }}</UiTag>
      <UiTag size="small" color="arcoblue">{{ `展开规则 ${model.migrateRules}` }}</UiTag>
      <span v-if="preview.target_backend" class="hint">
        目标 {{ preview.target_backend }} · 持久化 {{ model.persistence }}
      </span>
    </div>

    <UiAlert
      v-for="(blocker, index) in model.blockers"
      :key="`b-${index}`"
      type="error"
      :title="`阻断：${blocker}`"
    />

    <UiAlert
      v-for="(conflict, index) in conflicts"
      :key="`c-${index}`"
      type="warning"
      title="后端冲突"
    >
      {{ conflict }}
    </UiAlert>

    <dl class="facts">
      <div v-for="fact in facts" :key="fact.key">
        <dt>{{ fact.label }}</dt>
        <dd>{{ fact.value }}</dd>
      </div>
    </dl>

    <section v-if="snapshots.length" class="block">
      <h4>将被快照的后端（{{ snapshots.length }} 份）</h4>
      <p v-for="snapshot in snapshots" :key="snapshot.key" class="line">
        <span class="mono">{{ snapshot.backend }}</span>
        · {{ snapshot.kind }} ·
        <span :class="snapshot.ok ? 'ok' : 'bad'">
          {{ snapshot.ok ? formatBytes(snapshot.bytes) : '读取失败' }}
        </span>
        <span v-if="snapshot.detail" class="hint"> · {{ snapshot.detail }}</span>
      </p>
      <p class="hint">预览只统计大小，不写文件；应用会在第一条主机写命令前保存全部快照。</p>
    </section>

    <section class="block">
      <h4>标记组迁移（{{ groups.length }} 组）</h4>
      <UiTable
        v-if="groups.length"
        :columns="columns"
        :data="groups"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 986 }"
        row-key="key"
        size="small"
        stripe
      >
        <template #outcome="{ record }">
          <UiTag size="small" :color="statusColor(takeoverOutcomeTone(record.outcome))">
            {{ takeoverOutcomeLabel(record.outcome) }}
          </UiTag>
        </template>
        <template #marker="{ record }">
          <span class="mono">{{ record.marker }}</span>
          <span class="cell-sub">
            {{ record.backend }} · {{ record.source }}
            <span v-if="record.unmanaged"> · 未标记</span>
          </span>
        </template>
        <template #rule="{ record }"><span class="mono">{{ record.label }}</span></template>
        <template #count="{ record }">{{ record.count }}</template>
        <template #reason="{ record }">
          <span class="cell-sub">{{ record.reason || '—' }}</span>
        </template>
      </UiTable>
      <p v-else class="hint">预览没有需要迁移的标记组。</p>
    </section>

    <section v-if="model.forwards.length" class="block">
      <h4>DNAT 转发不迁移（{{ model.forwards.length }}）</h4>
      <p v-for="(forward, index) in model.forwards" :key="`f-${index}`" class="line">
        <span class="mono">{{ forward.public_port || '—' }}</span>
        · {{ forward.backend }} · {{ forward.family }}
        · {{ forward.managed ? '面板标记' : '外部' }}
        <span v-if="forward.marker" class="mono"> · {{ forward.marker }}</span>
        · {{ forward.reason }}
      </p>
    </section>

    <UiAlert
      v-for="(warning, index) in preview.warnings"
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

.chips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr));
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
  color: var(--color-text-1);
  font-size: var(--fs-hint);
}

.block {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.block h4 {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-hint);
}

.line {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: var(--fs-hint);
}

.cell-sub {
  display: block;
  overflow-wrap: anywhere;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.ok {
  color: rgb(var(--success-6));
}

.bad {
  color: rgb(var(--danger-6));
}

.mono {
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
