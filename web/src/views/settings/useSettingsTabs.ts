import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { session } from '../../state'

export interface SettingsTab {
  key: string
  title: string
  description?: string
}

// Settings categories are URL-backed. Access control is admin-only and is
// withheld while the session is restricted to the 2FA setup surface.
export function useSettingsTabs(items: SettingsTab[]) {
  const route = useRoute()
  const router = useRouter()

  const isAdmin = computed(() => session.user?.role === 'admin')
  const tabs = computed(() => {
    if (session.twoFactorSetupRequired) return items.filter((item) => item.key === 'account')
    if (isAdmin.value) return items
    // The rest of this page edits panel-wide configuration and is admin-only
    // at the API. Account security (own 2FA and own sessions) is the one
    // section every human account owns.
    return items.filter((item) => item.key === 'account')
  })
  const available = computed(() => new Set(tabs.value.map((item) => item.key)))
  const valid = new Set(items.map((item) => item.key))
  const fallbackTab = computed(() => (isAdmin.value ? 'panel' : 'account'))

  function setTab(key: string) {
    if (!available.value.has(key)) {
      key = session.twoFactorSetupRequired ? 'account' : fallbackTab.value
    }
    const query = { ...route.query }
    if (key === 'panel') delete query.tab
    else query.tab = key
    void router.replace({ query, hash: '' })
  }

  const activeTab = computed({
    get: () => {
      if (session.twoFactorSetupRequired) return 'account'
      const key = String(route.query.tab ?? '')
      return valid.has(key) && available.value.has(key) ? key : fallbackTab.value
    },
    set: (key: string) => setTab(key),
  })

  function applyHashTab(hash: string, queryTab: string) {
    if (hash === '#ai' && !session.twoFactorSetupRequired) setTab('ai')
    else if (hash === '#2fa') setTab('account')
    else if (!available.value.has(queryTab)) setTab(activeTab.value)
  }

  watch(
    () => session.twoFactorSetupRequired,
    (blocked) => {
      if (blocked) setTab('account')
    },
  )

  return { tabs, activeTab, applyHashTab }
}
