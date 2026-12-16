<script setup lang="ts">
// The read-only import preview. It separates the three things a document can
// carry now: managed marker groups (rules), DNAT forward groups, and unmanaged
// rows that only become panel rules when adopt_unmanaged asked for it. Rows the
// importer refuses stay in the skipped list with the agent's own reason.
import { computed } from 'vue'
import type { FirewallImportPreviewResult } from '../../../api/security'
import { UiAlert, UiTable, UiTag, statusColor } from '../../../components/ui'
import {
  importAdoptionRows,
  importCountChips,
  importForwardGroups,
  importForwardLabel,
  importGroupLabel,
  importGroupMeta,
  importOutcomeLabel,
  importOutcomeTone,
  importRuleGroups,
} from '../firewall-ops'

const props = defineProps<{
  preview: FirewallImportPreviewResult
  blocked: string
}>()

const chips = computed(() => importCountChips(props.preview.summary))
const ruleGroups = computed(() =>
  importRuleGroups(props.preview).map((group, index) => ({
    ...group,
    key: `${group.marker}-${index}`,
    label: importGroupLabel(group),
    meta: importGroupMeta(group),
  })),
)
const forwardGroups = computed(() =>
  importForwardGroups(props.preview).map((group, index) => ({
    ...group,
    key: `${group.marker}-f-${index}`,
    label: importForwardLabel(group),
    meta: importGroupMeta(group),
  })),
)
const adoptions = computed(() => importAdoptionRows(props.preview))
const skipped = computed(() => props.preview.skipped ?? [])

const columns = [
  { title: '标记', slotName: 'marker', width: 210 },
  { title: '规则', slotName: 'rule', width: 320 },
  { title: '展开', slotName: 'count', width: 72 },
  { title: '结果', slotName: 'outcome', width: 104 },
  { title: '原因', slotName: 'reason', width: 260 },
]
</script>

<template>
  <div class="stack">
    <div class="chips">
      <UiTag size="small" :color="statusColor(preview.valid ? 'success' : 'danger')">
        {{ preview.valid ? '预览通过' : '预览未通过' }}
      </UiTag>
      <UiTag v-for="chip in chips" :key="chip.key" size="small" :color="statusColor(chip.tone)">
        {{ `${chip.label} ${chip.value}` }}
      </UiTag>
      <span v-if="preview.backend" class="hint">目标后端 {{ preview.backend }}</span>
    </div>

    <UiAlert
      v-for="(warning, index) in preview.warnings"
      :key="`w-${index}`"
      type="warning"
    >
      {{ warning }}
    </UiAlert>
    <UiAlert v-if="blocked" type="warning" title="应用被阻止">{{ blocked }}</UiAlert>

    <section class="block">
      <h4>面板标记规则（{{ ruleGroups.length }} 组）</h4>
      <UiTable
        v-if="ruleGroups.length"
        :columns="columns"
        :data="ruleGroups"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: 966 }"
        row-key="key"
        size="small"
        stripe
      >
        <template #marker="{ record }">
          <span class="mono">{{ record.marker }}</span>
          <span class="cell-sub mono">{{ record.backend }} · {{ record.family }}</span>
        </template>
        <template #rule="{ record }">
          <span class="mono">{{ record.label }}</span>
          <span v-for="meta in record.meta" :key="meta" class="cell-sub">{{ meta }}</span>
        </template>
        <template #count="{ record }">{{ record.count }}</template>
        <template #outcome="{ record }">
          <UiTag size="small" :color="statusColor(importOutcomeTone(record.outcome))">
            {{ importOutcomeLabel(record.outcome) }}
          </UiTag>
        </template>
        <template #reason="{ record }">
          <span class="cell-sub">{{ record.reason || '—' }}</span>
        </template>
      </UiTable>
      <p v-else class="hint">文档没有面板标记规则组。</p>
    </section>

    <section v-if="forwardGroups.length" class="block">
      <h4>DNAT 端口转发（{{ forwardGroups.length }} 组）</h4>
      <p class="hint">
        iptables / ip6tables / nftables 会真正写入 DNAT（含可选 FORWARD 规则）；firewalld 与 UFW 返回
        unsupported，原因列在下方。
      </p>
      <div v-for="group in forwardGroups" :key="group.key" class="line">
        <UiTag size="small" :color="statusColor(importOutcomeTone(group.outcome))">
          {{ importOutcomeLabel(group.outcome) }}
        </UiTag>
        <span class="mono">{{ group.marker }}</span>
        · <span class="mono">{{ group.label }}</span>
        <span v-for="meta in group.meta" :key="meta" class="cell-sub">{{ meta }}</span>
        <span v-if="group.reason" class="cell-sub">{{ group.reason }}</span>
      </div>
    </section>

    <section v-if="adoptions.length" class="block">
      <h4>可接管为面板规则（{{ adoptions.length }} 条）</h4>
      <p class="hint">
        应用时会先插入带 marker 的面板规则，再按 -S 原始 token 删除原生规则；失败会恢复原生规则。
        仅 iptables / ip6tables 的 filter INPUT / OUTPUT 可接管。
      </p>
      <p v-for="row in adoptions" :key="row.key" class="line">
        <UiTag size="small" :color="statusColor(row.adoptable ? 'success' : 'warning')">可接管</UiTag>
        <span class="mono">{{ row.ref }}</span> · {{ row.text }}
      </p>
    </section>

    <section v-if="skipped.length" class="block">
      <h4>跳过 / 不支持（{{ skipped.length }}）</h4>
      <p v-for="(skip, index) in skipped" :key="`s-${index}`" class="line">
        <span class="mono">{{ skip.marker || skip.ref || '—' }}</span>
        <span v-if="skip.backend"> · {{ skip.backend }}</span>
        · {{ skip.reason }}
      </p>
    </section>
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

.mono {
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
