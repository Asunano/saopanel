<script setup lang="ts">
// P13-1..P13-4 firewall page. Inventory is the source of truth and is re-read
// after every write. The capability probe gates every operation: a deployment
// without one of the new routes keeps the control disabled with the probe's
// reason instead of failing like a fake success.
import { computed, onMounted, ref } from 'vue'
import { getFirewallInventory, type FirewallInventory } from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  UiTypedConfirm,
  type StatusTone,
} from '../../../components/ui'
import { describeApiError } from '../../../errors'
import FirewallBackendCards from './FirewallBackendCards.vue'
import FirewallDefaults from './FirewallDefaults.vue'
import FirewallDockerPorts from './FirewallDockerPorts.vue'
import FirewallForwardDialog from './FirewallForwardDialog.vue'
import FirewallForwards from './FirewallForwards.vue'
import FirewallManagedForwards from './FirewallManagedForwards.vue'
import FirewallManagedRules from './FirewallManagedRules.vue'
import FirewallOperations from './FirewallOperations.vue'
import FirewallRuleDialog from './FirewallRuleDialog.vue'
import FirewallRulesTable from './FirewallRulesTable.vue'
import { backendLabel } from '../firewall-format'
import { useFirewallWrites } from '../useFirewallWrites'

const inventory = ref<FirewallInventory | null>(null)
const loading = ref(false)
const error = ref('')
const refreshedAt = ref('')
const writes = useFirewallWrites(inventory, () => load())
const {
  capabilities,
  capError,
  writeNotice,
  ruleDialog,
  forwardDialog,
  editingRule,
  deleteRuleOpen,
  deleteForwardOpen,
  deleteTarget,
  deleteForwardTarget,
  deleteError,
  busy,
  persisting,
  persistResult,
  ruleGroups,
  forwardGroups,
  capReason,
  canAddRule,
  canForward,
  canDeleteForward,
  forwardReason,
  canPersist,
  persistReason,
  defaultBackend,
  writeStatus,
  loadCapabilities,
  openAdd,
  openEdit,
  requestDelete,
  requestDeleteForward,
  confirmDeleteRule,
  confirmDeleteForward,
  savePersistence,
} = writes

interface StatusView {
  tone: StatusTone
  text: string
}

const header = computed<StatusView>(() => {
  const inv = inventory.value
  if (!inv) return { tone: 'neutral', text: '未加载' }
  if (!inv.available) return { tone: 'danger', text: '清单不可用' }
  if (inv.conflict) return { tone: 'danger', text: '后端冲突' }
  if (inv.mode === 'none' || !inv.selected_backend) return { tone: 'warning', text: '防火墙未启用' }
  return { tone: 'success', text: `${backendLabel(inv.selected_backend)} 生效` }
})

const mode = computed<StatusView>(() => {
  const inv = inventory.value
  if (!inv) return { tone: 'neutral', text: '未知模式' }
  if (inv.conflict) return { tone: 'danger', text: '冲突模式' }
  if (inv.mode === 'none') return { tone: 'neutral', text: '无活跃后端' }
  if (inv.mode === 'auto') return { tone: 'info', text: '自动识别' }
  return { tone: 'info', text: `模式 ${inv.mode}` }
})

const selectedText = computed(() => {
  const inv = inventory.value
  if (!inv) return '未知'
  if (inv.selected_backend) return backendLabel(inv.selected_backend)
  return inv.conflict ? '待手动指定' : '无'
})
const configuredMode = computed(
  () => inventory.value?.configured_mode || capabilities.value?.configured_mode || 'auto',
)
const publishCount = computed(
  () => inventory.value?.docker_ports.filter((port) => port.published).length ?? 0,
)
const stats = computed(() => [
  { key: 'rules', label: '面板规则组', value: ruleGroups.value.length },
  { key: 'forwards', label: '面板转发', value: forwardGroups.value.length },
  { key: 'runtime', label: '运行时规则', value: inventory.value?.rules.length ?? 0 },
  { key: 'docker', label: 'Docker 发布端口', value: publishCount.value },
])

async function load() {
  loading.value = true
  try {
    const [invResult] = await Promise.allSettled([getFirewallInventory(), loadCapabilities()])
    if (invResult.status === 'rejected') throw invResult.reason
    inventory.value = invResult.value
    error.value = ''
    refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    error.value = describeApiError(e, '读取防火墙清单失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <UiCard title="防火墙" class="firewall-card">
    <div class="firewall-stack">
      <UiAlert v-if="error" type="error" title="防火墙操作未完成">{{ error }}</UiAlert>
      <UiAlert v-if="writeNotice" type="warning" title="操作提示">{{ writeNotice }}</UiAlert>
      <UiAlert v-if="capError" type="warning" title="防火墙能力不可用">{{ capError }}</UiAlert>
      <UiSkeleton v-if="loading && !inventory" :animation="true" />

      <template v-else-if="inventory">
        <FirewallOperations
          :inventory="inventory"
          :capabilities="capabilities"
          :cap-error="capError"
          :write-status="writeStatus"
          :refreshed-at="refreshedAt"
          :loading="loading"
          :header="header"
          :mode="mode"
          :selected-text="selectedText"
          :configured-mode="configuredMode"
          :stats="stats"
          :can-add-rule="canAddRule"
          :add-reason="capReason"
          :can-persist="canPersist"
          :persist-reason="persistReason"
          :persisting="persisting"
          :persist-result="persistResult"
          :reload="load"
          :save-persistence="savePersistence"
          @add="openAdd"
        />

        <UiAlert v-if="!inventory.available" type="error" title="清单不可用">
          后端没有完成探测；下方空集合不代表没有防火墙。
        </UiAlert>
        <UiAlert
          v-for="conflict in inventory.conflicts"
          :key="conflict.code"
          type="error"
          :title="`检测到冲突：${conflict.code}`"
        >
          {{ conflict.message }}
          <span v-if="conflict.backends.length" class="mono">
            （{{ conflict.backends.map(backendLabel).join(' / ') }}）
          </span>
        </UiAlert>
        <UiAlert
          v-for="(warning, index) in inventory.warnings"
          :key="`${index}-${warning}`"
          type="warning"
        >
          {{ warning }}
        </UiAlert>

        <FirewallManagedRules
          :groups="ruleGroups"
          :can-write="canAddRule"
          :write-reason="capReason"
          :busy-id="busy"
          @edit="openEdit"
          @delete="requestDelete"
        />
        <FirewallManagedForwards
          :forwards="forwardGroups"
          :can-write="canDeleteForward"
          :can-forward="canForward"
          :write-reason="forwardReason"
          :busy-id="busy"
          @add="forwardDialog = true"
          @delete="requestDeleteForward"
        />

        <FirewallBackendCards :backends="inventory.backends" />
        <FirewallDefaults :defaults="inventory.defaults" />

        <p class="hint next">
          写操作只管理带 <code>saopanel:&lt;16 hex&gt;</code> 标记的规则；不 flush、不改默认策略、不写 Docker 链。
          iptables 保存失败会标记“未持久化”，不会假装重启后仍保留。
        </p>
      </template>

      <div v-else class="empty">
        <p class="hint">还没有读取到防火墙清单。</p>
        <UiButton size="small" :loading="loading" @click="load">重新读取</UiButton>
      </div>
    </div>
  </UiCard>

  <template v-if="inventory">
    <FirewallRulesTable :rules="inventory.rules" />
    <h3 class="runtime-note">以下为全部运行时规则与转发，只读展示；面板管理规则已在上方单独列出。</h3>
    <FirewallForwards :forwards="inventory.forwards" />
    <FirewallDockerPorts :ports="inventory.docker_ports" />
  </template>

  <FirewallRuleDialog
    v-if="inventory && capabilities"
    v-model:visible="ruleDialog"
    :inventory="inventory"
    :capabilities="capabilities"
    :backend="defaultBackend"
    :editing="editingRule"
    @saved="load"
    @changed="load"
  />
  <FirewallForwardDialog
    v-if="capabilities"
    v-model:visible="forwardDialog"
    :capabilities="capabilities"
    @saved="load"
  />

  <UiTypedConfirm
    v-model:visible="deleteRuleOpen"
    title="删除面板规则组"
    :expected="deleteTarget?.id || ''"
    :description="`将删除整个规则组 ${deleteTarget?.marker || ''}（${deleteTarget?.count || 0} 条展开规则）。删除后立即生效；输入规则 ID 才会提交。`"
    confirm-label="删除规则组"
    danger
    :busy="busy.startsWith('rule:')"
    :error="deleteError"
    @confirm="confirmDeleteRule"
  />
  <UiTypedConfirm
    v-model:visible="deleteForwardOpen"
    title="删除面板端口转发"
    :expected="deleteForwardTarget?.id || ''"
    :description="`将删除整个 DNAT 组 ${deleteForwardTarget ? `saopanel:${deleteForwardTarget.id}` : ''}（含可选 FORWARD 规则）。输入规则 ID 才会提交。`"
    confirm-label="删除转发"
    danger
    :busy="busy.startsWith('forward:')"
    :error="deleteError"
    @confirm="confirmDeleteForward"
  />
</template>

<style scoped>
.firewall-card,
.firewall-stack {
  min-width: 0;
}

.firewall-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.next,
.runtime-note {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.empty {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.empty p {
  margin: 0;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono,
code {
  font-family: var(--font-mono);
}
</style>
