// State for the P13-3/P13-4 firewall operations. Every control is gated by the
// capability probe and every result is reported from the real response: a
// failure keeps the dialog open, a persistence saved=false is a danger notice,
// and no operation paints an optimistic host state.
import { computed, ref, type Ref } from 'vue'
import {
  disableFirewall,
  enableFirewall,
  getFirewallExport,
  getFirewallPersistStatus,
  scanFirewallPorts,
  setFirewallPing,
  syncFirewall,
  type FirewallCapabilities,
  type FirewallInventory,
  type FirewallImportResult,
  type FirewallPersistStatusResponse,
  type FirewallPortScan,
  type FirewallSyncReport,
  type FirewallTakeoverResult,
} from '../../api/security'
import { describeApiError } from '../../errors'
import {
  firewallPingView,
  firewallSwitchView,
  firewallToggleState,
  gatedReason,
  importApplyOutcome,
  pingOutcome,
  pingValueAllowed,
  readCapability,
  scanSummary,
  switchOutcome,
  syncSummary,
  toggleOutcome,
  type FirewallToggleOutcome,
} from './firewall-ops'
import { takeoverOutcome } from './firewall-takeover'

export type OpsAlertType = 'success' | 'warning' | 'error' | 'info'

export function useFirewallOps(
  inventory: Ref<FirewallInventory | null>,
  capacities: Ref<FirewallCapabilities | null>,
  capError: Ref<string>,
  reload: () => Promise<void>,
) {
  const notice = ref('')
  const noticeType = ref<OpsAlertType>('success')
  const noticeTitle = ref('操作结果')

  const toggleOpen = ref(false)
  const toggleBusy = ref(false)
  const toggleError = ref('')

  const pingAllowed = ref<boolean | null>(null)
  const pingIPv6 = ref<boolean | null>(null)
  const pingLoading = ref(false)
  const pingBusy = ref(false)
  const pingError = ref('')

  const persistStatus = ref<FirewallPersistStatusResponse | null>(null)
  const persistLoading = ref(false)
  const persistError = ref('')

  const switchOpen = ref(false)

  const scanOpen = ref(false)
  const scanLoading = ref(false)
  const scanError = ref('')
  const scanResult = ref<FirewallPortScan | null>(null)

  const syncOpen = ref(false)
  const syncLoading = ref(false)
  const syncError = ref('')
  const syncResult = ref<FirewallSyncReport | null>(null)

  const exportOpen = ref(false)
  const importOpen = ref(false)

  const toggleState = computed(() =>
    firewallToggleState(inventory.value, capacities.value, capError.value),
  )
  const pingView = computed(() =>
    firewallPingView(capacities.value, capError.value, pingAllowed.value, pingIPv6.value),
  )
  const switchView = computed(() =>
    firewallSwitchView(capacities.value, capError.value, inventory.value),
  )
  const scanReason = computed(() =>
    gatedReason(
      capError.value,
      readCapability(capacities.value, 'scan'),
      '后端没有声明 scan 读能力（P13-3 之前的部署）',
    ),
  )
  const syncReason = computed(() =>
    gatedReason(
      capError.value,
      readCapability(capacities.value, 'sync'),
      '后端没有声明 sync 读能力（P13-4 之前的部署）',
    ),
  )
  const exportReason = computed(() =>
    gatedReason(
      capError.value,
      readCapability(capacities.value, 'export'),
      '后端没有声明 export 读能力（P13-4 之前的部署）',
    ),
  )
  const importReason = computed(() => {
    if (capError.value) return capError.value
    if (!capacities.value) return 'P13-4 后端能力未加载'
    if (!capacities.value.writes.import) return '后端能力没有声明 import 写操作'
    if (!capacities.value.confirms?.import) return '后端能力没有公布导入 typed confirm'
    if (!readCapability(capacities.value, 'import.preview')) {
      return '后端没有声明 import.preview 读能力'
    }
    return ''
  })
  const persistReason = computed(() =>
    gatedReason(
      capError.value,
      readCapability(capacities.value, 'persist.status'),
      '后端没有声明 persist.status 读能力',
    ),
  )
  const scanStats = computed(() => scanSummary(scanResult.value))
  const syncStats = computed(() => syncSummary(syncResult.value))

  function setNotice(outcome: FirewallToggleOutcome, fallbackType: OpsAlertType = 'success') {
    const type =
      outcome.tone === 'danger'
        ? 'error'
        : outcome.tone === 'warning' || outcome.tone === 'neutral'
          ? 'warning'
          : fallbackType
    noticeType.value = type
    noticeTitle.value = type === 'error' ? '操作未完成' : '操作结果'
    notice.value = [outcome.text, ...outcome.notes].filter(Boolean).join('；')
  }

  function clearNotice() {
    notice.value = ''
  }

  async function loadPingStatus() {
    pingLoading.value = true
    pingError.value = ''
    try {
      if (capError.value) throw new Error(capError.value)
      if (!readCapability(capacities.value, 'export')) {
        throw new Error('后端没有 export 读能力，无法读取 ping 状态')
      }
      const doc = await getFirewallExport(false)
      pingAllowed.value = doc.settings.ping ?? null
      pingIPv6.value = doc.settings.ping_ipv6 ?? null
    } catch (e) {
      pingAllowed.value = null
      pingIPv6.value = null
      pingError.value = describeApiError(e, '读取 ping 状态失败')
    } finally {
      pingLoading.value = false
    }
  }

  async function loadPersistStatus() {
    persistLoading.value = true
    persistError.value = ''
    try {
      if (capError.value) throw new Error(capError.value)
      if (!readCapability(capacities.value, 'persist.status')) {
        throw new Error('后端没有 GET /persist 状态端点')
      }
      persistStatus.value = await getFirewallPersistStatus()
    } catch (e) {
      persistStatus.value = null
      persistError.value = describeApiError(e, '读取持久化状态失败')
    } finally {
      persistLoading.value = false
    }
  }

  async function loadExtras() {
    await Promise.allSettled([loadPingStatus(), loadPersistStatus()])
  }

  function openToggle() {
    if (toggleState.value.reason) return
    toggleError.value = ''
    toggleOpen.value = true
  }

  async function confirmToggle(typed: string) {
    const state = toggleState.value
    if (!state.action) {
      toggleError.value = state.reason
      return
    }
    if (typed.trim() !== state.expected) {
      toggleError.value = `确认短语必须是 ${state.expected}`
      return
    }
    toggleBusy.value = true
    toggleError.value = ''
    try {
      const input = { backend: state.backend, confirm: state.expected }
      const result =
        state.action === 'enable'
          ? await enableFirewall(input)
          : await disableFirewall(input)
      setNotice(toggleOutcome(result))
      toggleOpen.value = false
      await reload()
    } catch (e) {
      toggleError.value = describeApiError(
        e,
        state.action === 'enable' ? '启用防火墙失败' : '停用防火墙失败',
      )
    } finally {
      toggleBusy.value = false
    }
  }

  async function togglePing(next: boolean) {
    if (!pingView.value.canToggle || pingBusy.value) return
    pingBusy.value = true
    pingError.value = ''
    try {
      const result = await setFirewallPing({ enabled: next })
      pingAllowed.value = pingValueAllowed(result.ipv4.after)
      pingIPv6.value = result.ipv6 ? pingValueAllowed(result.ipv6.after) : pingIPv6.value
      setNotice(pingOutcome(result))
    } catch (e) {
      pingError.value = describeApiError(e, next ? '允许 ping 失败' : '禁止 ping 失败')
    } finally {
      pingBusy.value = false
    }
  }

  function openSwitch() {
    switchOpen.value = true
  }

  function backendSwitched(result: {
    mode: string
    host_changed: boolean
    warnings: string[]
  }) {
    switchOpen.value = false
    setNotice(switchOutcome(result), result.host_changed ? 'warning' : 'success')
    void reload()
  }

  // A takeover keeps its dialog open so the operator can read the steps and
  // rollback, but the inventory is re-read immediately: the page behind the
  // mask must show the host as it is now.
  function takeoverApplied(result: FirewallTakeoverResult) {
    setNotice(takeoverOutcome(result), result.changed ? 'warning' : 'success')
    void reload()
  }

  async function runScan() {
    scanOpen.value = true
    scanLoading.value = true
    scanError.value = ''
    scanResult.value = null
    try {
      scanResult.value = await scanFirewallPorts()
    } catch (e) {
      scanError.value = describeApiError(e, '端口扫描失败')
    } finally {
      scanLoading.value = false
    }
  }

  async function runSync() {
    syncOpen.value = true
    syncLoading.value = true
    syncError.value = ''
    syncResult.value = null
    try {
      syncResult.value = await syncFirewall()
    } catch (e) {
      syncError.value = describeApiError(e, '同步对账失败')
    } finally {
      syncLoading.value = false
    }
  }

  function openExport() {
    exportOpen.value = true
  }

  function openImport() {
    importOpen.value = true
  }

  function imported(result: FirewallImportResult) {
    const outcome = importApplyOutcome(result)
    setNotice(outcome, outcome.tone === 'danger' ? 'error' : 'success')
    importOpen.value = false
    void reload()
  }

  return {
    notice,
    noticeType,
    noticeTitle,
    clearNotice,
    toggleOpen,
    toggleBusy,
    toggleError,
    toggleState,
    pingAllowed,
    pingIPv6,
    pingLoading,
    pingBusy,
    pingError,
    pingView,
    persistStatus,
    persistLoading,
    persistError,
    persistReason,
    switchOpen,
    switchView,
    scanOpen,
    scanLoading,
    scanError,
    scanResult,
    scanReason,
    scanStats,
    syncOpen,
    syncLoading,
    syncError,
    syncResult,
    syncReason,
    syncStats,
    exportOpen,
    exportReason,
    importOpen,
    importReason,
    loadPingStatus,
    loadPersistStatus,
    loadExtras,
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
  }
}
