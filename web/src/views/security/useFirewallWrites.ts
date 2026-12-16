// Write-side state for the P13-2 firewall page. It owns the capability probe,
// the dialogs, typed-confirm deletion and persistence result so the page file
// stays a thin view. Every successful write re-reads the inventory through the
// supplied reload callback; nothing here invents a rule after a failed call.
import { computed, ref, type Ref } from 'vue'
import {
  deleteFirewallForward,
  deleteFirewallRule,
  getFirewallCapabilities,
  saveFirewallPersistence,
  type FirewallCapabilities,
  type FirewallInventory,
  type FirewallPersistResult,
} from '../../api/security'
import { describeApiError } from '../../errors'
import {
  forwardBackendOptions,
  managedForwards,
  managedRuleGroups,
  persistBackend,
  ruleBackendOptions,
  type ManagedForward,
  type ManagedRuleGroup,
} from './firewall-write'

export function useFirewallWrites(
  inventory: Ref<FirewallInventory | null>,
  reload: () => Promise<void>,
) {
  const capabilities = ref<FirewallCapabilities | null>(null)
  const capError = ref('')
  const writeNotice = ref('')
  const ruleDialog = ref(false)
  const forwardDialog = ref(false)
  const editingRule = ref<ManagedRuleGroup | null>(null)
  const deleteRuleOpen = ref(false)
  const deleteForwardOpen = ref(false)
  const deleteTarget = ref<ManagedRuleGroup | null>(null)
  const deleteForwardTarget = ref<ManagedForward | null>(null)
  const deleteError = ref('')
  const busy = ref('')
  const persisting = ref(false)
  const persistResult = ref<FirewallPersistResult | null>(null)

  const ruleGroups = computed(() => managedRuleGroups(inventory.value?.rules ?? []))
  const forwardGroups = computed(() => managedForwards(inventory.value?.forwards ?? []))
  const ruleBackends = computed(() =>
    ruleBackendOptions(capabilities.value).map((capability) => capability.backend),
  )
  const writableBackends = computed(() => ruleBackends.value)
  const canAddRule = computed(
    () => capabilities.value?.writes.rules === true && ruleBackends.value.length > 0,
  )
  const capReason = computed(() => {
    if (capError.value) return capError.value
    if (!capabilities.value) return '正在读取 P13-2 后端能力'
    if (!capabilities.value.writes.rules) return '后端声明规则写入不可用'
    if (ruleBackends.value.length === 0) {
      return '后端能力没有声明任何可写规则后端（ufw / iptables / ip6tables / firewalld / nftables）'
    }
    return ''
  })
  const forwardBackends = computed(() =>
    forwardBackendOptions(capabilities.value).map((capability) => capability.backend),
  )
  const canForward = computed(
    () => capabilities.value?.writes.forwards === true && forwardBackends.value.length > 0,
  )
  const canDeleteForward = computed(() => capabilities.value?.writes.forwards === true)
  const forwardReason = computed(() => {
    if (capError.value) return capError.value
    if (!capabilities.value) return '正在读取防火墙能力'
    if (!capabilities.value.writes.forwards) return '后端声明转发写入不可用'
    if (forwardBackends.value.length === 0) {
      return '当前后端能力没有 DNAT 后端（iptables / ip6tables / nftables）；firewalld 与 UFW 不支持 DNAT'
    }
    return ''
  })
  const persistTarget = computed(() => persistBackend(inventory.value?.selected_backend))
  const canPersist = computed(
    () =>
      capabilities.value?.writes.persist === true &&
      !!persistTarget.value &&
      (capabilities.value.backends ?? []).includes(persistTarget.value),
  )
  const persistReason = computed(() => {
    if (capError.value) return capError.value
    if (!capabilities.value) return '正在读取防火墙能力'
    if (!capabilities.value.writes.persist) return '后端声明持久化写入不可用'
    if (!capabilities.value.backends.includes(persistBackend(persistTarget.value))) {
      return '当前生效后端不在能力声明的可保存后端内'
    }
    return '当前生效后端不支持保存；需要 ufw / iptables / ip6tables / firewalld / nftables'
  })
  const defaultBackend = computed(() => {
    const selected = persistBackend(inventory.value?.selected_backend)
    if (selected && ruleBackends.value.includes(selected)) return selected
    return ruleBackends.value.find((name) => name !== 'ufw') ?? ruleBackends.value[0] ?? ''
  })
  const writeStatus = computed(() =>
    canAddRule.value ? { tone: 'success' as const, text: '可写' } : { tone: 'neutral' as const, text: '只读' },
  )

  function deleteNotice(result: { persist: { saved: boolean; detail?: string }; warnings?: string[] }) {
    const notes = [...(result.warnings ?? [])]
    if (!result.persist.saved) notes.push(`未持久化：${result.persist.detail || '保存失败'}`)
    return notes.join('；')
  }

  async function loadCapabilities() {
    try {
      capabilities.value = await getFirewallCapabilities()
      capError.value = ''
    } catch (e) {
      capabilities.value = null
      const code = (e as { code?: string })?.code
      capError.value =
        code === 'not_found' || code === 'http_404'
          ? '当前部署没有 /api/v1/firewall/capabilities，写与运维按钮保持禁用'
          : `无法读取防火墙能力：${describeApiError(e)}`
    }
  }

  function openAdd() {
    editingRule.value = null
    ruleDialog.value = true
  }

  function openEdit(group: ManagedRuleGroup) {
    editingRule.value = group
    ruleDialog.value = true
  }

  function requestDelete(group: ManagedRuleGroup) {
    deleteTarget.value = group
    deleteError.value = ''
    deleteRuleOpen.value = true
  }

  function requestDeleteForward(forward: ManagedForward) {
    deleteForwardTarget.value = forward
    deleteError.value = ''
    deleteForwardOpen.value = true
  }

  async function confirmDeleteRule(typed: string) {
    const target = deleteTarget.value
    if (!target) return
    busy.value = `rule:${target.id}`
    deleteError.value = ''
    try {
      const result = await deleteFirewallRule(target.id, typed)
      writeNotice.value = deleteNotice(result)
      deleteRuleOpen.value = false
      deleteTarget.value = null
      await reload()
    } catch (e) {
      deleteError.value = describeApiError(e, '删除规则组失败')
    } finally {
      busy.value = ''
    }
  }

  async function confirmDeleteForward(typed: string) {
    const target = deleteForwardTarget.value
    if (!target) return
    busy.value = `forward:${target.id}`
    deleteError.value = ''
    try {
      const result = await deleteFirewallForward(target.id, typed)
      writeNotice.value = deleteNotice(result)
      deleteForwardOpen.value = false
      deleteForwardTarget.value = null
      await reload()
    } catch (e) {
      deleteError.value = describeApiError(e, '删除端口转发失败')
    } finally {
      busy.value = ''
    }
  }

  async function savePersistence() {
    if (!canPersist.value || !persistTarget.value) return
    persisting.value = true
    try {
      const result = await saveFirewallPersistence(persistTarget.value)
      persistResult.value = result
      writeNotice.value = result.persist.saved
        ? ''
        : `规则已生效，但未持久化：${result.persist.detail || result.warnings?.join('；') || '保存失败'}`
    } catch (e) {
      persistResult.value = null
      writeNotice.value = describeApiError(e, '保存防火墙规则失败')
    } finally {
      persisting.value = false
    }
  }

  return {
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
    writableBackends,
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
  }
}
