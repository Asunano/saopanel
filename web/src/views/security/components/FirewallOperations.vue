<script setup lang="ts">
// The P13-3/P13-4 operating layer: status strip, tool row, persistence panel
// and every operation dialog. Keeping it here lets the page stay about the
// inventory while this component owns the capability-gated mutations.
import { ref, watch } from 'vue'
import type {
  FirewallCapabilities,
  FirewallInventory,
  FirewallPersistResult,
} from '../../../api/security'
import { UiAlert, type StatusTone } from '../../../components/ui'
import { useFirewallOps } from '../useFirewallOps'
import FirewallBackendDialog from './FirewallBackendDialog.vue'
import FirewallExportDialog from './FirewallExportDialog.vue'
import FirewallImportDialog from './FirewallImportDialog.vue'
import FirewallPersistencePanel from './FirewallPersistencePanel.vue'
import FirewallScanPanel from './FirewallScanPanel.vue'
import FirewallStatusBar from './FirewallStatusBar.vue'
import FirewallSyncPanel from './FirewallSyncPanel.vue'
import FirewallToggleDialog from './FirewallToggleDialog.vue'
import FirewallToolbar from './FirewallToolbar.vue'

const props = defineProps<{
  inventory: FirewallInventory | null
  capabilities: FirewallCapabilities | null
  capError: string
  writeStatus: { tone: StatusTone; text: string }
  refreshedAt: string
  loading: boolean
  header: { tone: StatusTone; text: string }
  mode: { tone: StatusTone; text: string }
  selectedText: string
  configuredMode: string
  stats: Array<{ key: string; label: string; value: number }>
  canAddRule: boolean
  addReason: string
  canPersist: boolean
  persistReason: string
  persisting: boolean
  persistResult: FirewallPersistResult | null
  reload: () => Promise<void>
  savePersistence: () => Promise<void>
}>()
const emit = defineEmits<{ (e: 'add'): void }>()

// useFirewallOps consumes writable refs; mirror the page props one way so the
// composable never needs to write back into a prop.
const inventoryModel = ref<FirewallInventory | null>(props.inventory)
const capabilitiesModel = ref<FirewallCapabilities | null>(props.capabilities)
const capErrorModel = ref(props.capError)
watch(
  () => props.inventory,
  (value) => {
    inventoryModel.value = value
  },
)
watch(
  () => props.capabilities,
  (value) => {
    capabilitiesModel.value = value
  },
)
watch(
  () => props.capError,
  (value) => {
    capErrorModel.value = value
  },
)
const ops = useFirewallOps(inventoryModel, capabilitiesModel, capErrorModel, props.reload)
const {
  notice,
  noticeType,
  noticeTitle,
  toggleOpen,
  toggleBusy,
  toggleError,
  toggleState,
  pingBusy,
  pingError,
  pingView,
  persistStatus,
  persistLoading,
  persistError,
  switchOpen,
  switchView,
  scanOpen,
  scanLoading,
  scanError,
  scanResult,
  scanReason,
  syncOpen,
  syncLoading,
  syncError,
  syncResult,
  syncReason,
  exportOpen,
  exportReason,
  importOpen,
  importReason,
  loadExtras,
  loadPersistStatus,
  openToggle,
  confirmToggle,
  togglePing,
  openSwitch,
  backendSwitched,
  takeoverApplied,
  runScan,
  runSync,
  openExport,
  openImport,
  imported,
} = ops

watch(
  [() => props.inventory, () => props.capabilities, () => props.capError],
  () => {
    if (props.inventory && (props.capabilities || props.capError)) void loadExtras()
  },
  { immediate: true },
)

async function saveNow() {
  await props.savePersistence()
  await loadPersistStatus()
}
</script>

<template>
  <div class="ops">
    <FirewallStatusBar
      :selected-text="selectedText"
      :configured-mode="configuredMode"
      :header="header"
      :mode="mode"
      :write-status="writeStatus"
      :refreshed-at="refreshedAt"
      :loading="loading"
      :toggle="toggleState"
      :ping="pingView"
      :ping-busy="pingBusy"
      :can-switch="switchView.canSwitch"
      :switch-reason="switchView.reason"
      :stats="stats"
      @refresh="reload"
      @toggle="openToggle"
      @ping="togglePing"
      @switch="openSwitch"
    />
    <UiAlert v-if="pingError" type="warning" title="ping 读取/操作失败">{{ pingError }}</UiAlert>
    <UiAlert
      v-if="notice"
      :type="noticeType"
      :title="noticeTitle"
    >
      {{ notice }}
    </UiAlert>

    <FirewallToolbar
      :can-add-rule="canAddRule"
      :add-reason="addReason"
      :export-reason="exportReason"
      :import-reason="importReason"
      :scan-reason="scanReason"
      :sync-reason="syncReason"
      @add="emit('add')"
      @import="openImport"
      @export="openExport"
      @scan="runScan"
      @sync="runSync"
    />

    <FirewallPersistencePanel
      :status="persistStatus"
      :loading="persistLoading"
      :error="persistError"
      :can-persist="canPersist"
      :reason="persistReason"
      :saving="persisting"
      :result="persistResult"
      @refresh="loadPersistStatus"
      @save="saveNow"
    />

    <FirewallToggleDialog
      v-model:visible="toggleOpen"
      :state="toggleState"
      :busy="toggleBusy"
      :error="toggleError"
      @confirm="confirmToggle"
    />
    <FirewallBackendDialog
      v-model:visible="switchOpen"
      :view="switchView"
      :capabilities="capabilities"
      :cap-error="capError"
      @switched="backendSwitched"
      @applied="takeoverApplied"
    />
    <FirewallScanPanel
      v-model:visible="scanOpen"
      :loading="scanLoading"
      :error="scanError"
      :scan="scanResult"
      @refresh="runScan"
    />
    <FirewallSyncPanel
      v-model:visible="syncOpen"
      :loading="syncLoading"
      :error="syncError"
      :report="syncResult"
      @refresh="runSync"
    />
    <FirewallExportDialog v-model:visible="exportOpen" />
    <FirewallImportDialog
      v-if="capabilities"
      v-model:visible="importOpen"
      :capabilities="capabilities"
      :reason="importReason"
      @imported="imported"
    />
  </div>
</template>

<style scoped>
.ops {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}
</style>
