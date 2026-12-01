<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { getSecurityBaseline, type SecurityBaseline } from '../../api/security'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiPageTabs,
  UiSkeleton,
  reportError,
} from '../../components/ui'
import { session } from '../../state'
import EntrancePanel from '../EntrancePanel.vue'
import SecurityAssets from './components/SecurityAssets.vue'
import SecurityAudit from './components/SecurityAudit.vue'
import SecurityFirewall from './components/SecurityFirewall.vue'
import SecurityFirewallRules from './components/SecurityFirewallRules.vue'
import SecurityOverview from './components/SecurityOverview.vue'
import SecurityPorts from './components/SecurityPorts.vue'
import SecuritySessions from './components/SecuritySessions.vue'
import SecuritySSH from './components/SecuritySSH.vue'
import SecurityWhitelist from './components/SecurityWhitelist.vue'

const TABS = [
  { key: 'overview', title: '总览' },
  { key: 'ssh', title: 'SSH 加固' },
  { key: 'firewall', title: '防火墙' },
  { key: 'whitelist', title: 'IP 白名单' },
  { key: 'sessions', title: '登录与会话' },
  { key: 'audit', title: '审计' },
  { key: 'ports', title: '端口' },
  { key: 'assets', title: '证书与资源' },
  { key: 'entrance', title: '入口门禁' },
]
const VALID_TABS = new Set(TABS.map((item) => item.key))
type TabTone = 'neutral' | 'success' | 'warning' | 'danger'
interface TabItem {
  key: string
  title: string
  badge?: string
  tone?: TabTone
  hint?: string
}

const route = useRoute()
const router = useRouter()
const isAdmin = computed(() => session.user?.role === 'admin')

const data = ref<SecurityBaseline | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
const entranceEnabled = ref<boolean | null>(null)

const tabs = computed<TabItem[]>(() => {
  const baseline = data.value
  if (!baseline) return TABS
  const highRisks = baseline.findings.filter((finding) => finding.severity === 'high').length
  const sshIssues = baseline.ssh.available
    ? baseline.ssh.checks.filter((check) => check.status === 'fail' || check.status === 'warning').length
    : 0
  const certIssues = baseline.certificates.expired + baseline.certificates.expiring
  const firewallTone: TabTone =
    baseline.firewall.protection === 'active'
      ? 'success'
      : baseline.firewall.protection === 'inactive'
        ? 'warning'
        : 'neutral'
  const entranceTone: TabTone =
    entranceEnabled.value === null ? 'neutral' : entranceEnabled.value ? 'success' : 'warning'
  const badges: Record<string, Partial<TabItem>> = {
    overview: {
      badge: highRisks ? String(highRisks) : baseline.overall === 'unknown' ? '未知' : '正常',
      tone: highRisks ? 'danger' : baseline.overall === 'unknown' ? 'neutral' : 'success',
      hint: highRisks ? `${highRisks} 个高风险项` : '没有高风险项',
    },
    ssh: {
      badge: !baseline.ssh.available ? '未审计' : sshIssues ? String(sshIssues) : '通过',
      tone: !baseline.ssh.available ? 'neutral' : sshIssues ? 'danger' : 'success',
    },
    firewall: {
      badge:
        baseline.firewall.protection === 'active'
          ? '已启用'
          : baseline.firewall.protection === 'inactive'
            ? '未启用'
            : '未知',
      tone: firewallTone,
    },
    ports: { badge: String(baseline.ports.count), tone: 'neutral' },
    assets: {
      badge: certIssues ? String(certIssues) : '正常',
      tone: certIssues ? (baseline.certificates.expired ? 'danger' : 'warning') : 'success',
    },
    entrance: {
      badge:
        entranceEnabled.value === null ? '待查看' : entranceEnabled.value ? '已开启' : '已关闭',
      tone: entranceTone,
    },
  }
  return TABS.map((item) => ({ ...item, ...(badges[item.key] ?? {}) }))
})

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return VALID_TABS.has(key) ? key : 'overview'
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'overview') delete query.tab
    else query.tab = key
    void router.replace({ query })
  },
})

function openTab(key: string) {
  tab.value = key
}

function scrollToTop() {
  document.getElementById('main-content')?.scrollTo({ top: 0, behavior: 'auto' })
}

async function load() {
  if (!isAdmin.value) {
    loading.value = false
    return
  }
  refreshing.value = true
  try {
    data.value = await getSecurityBaseline()
    error.value = ''
    refreshedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    error.value = reportError(e, '读取安全基线失败')
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

watch(
  isAdmin,
  (admin) => {
    if (!admin) {
      loading.value = false
      return
    }
    if (!data.value && !refreshing.value) void load()
  },
  { immediate: true },
)

watch(tab, () => {
  void nextTick(scrollToTop)
})
</script>

<template>
  <PageShell>
    <PageHeader
      title="安全"
      description="按分类检查基线、SSH 加固、防火墙、白名单、登录会话与审计；写操作先预演再确认。"
      compact
      description-collapsible
    >
      <template #extra>
        <span v-if="refreshedAt" class="hint">{{ refreshedAt }}</span>
        <UiButton v-if="isAdmin" :loading="refreshing" @click="load">刷新</UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
      安全基线与加固信息只对管理员开放。当前账号不会发起任何安全请求。
    </UiAlert>

    <template v-else>
      <UiAlert v-if="error && data" type="error" title="安全基线刷新失败">
        {{ error }}
        <template #action>
          <UiButton size="small" @click="load">重试</UiButton>
        </template>
      </UiAlert>

      <UiSkeleton v-if="loading && !data" :animation="true" />

      <UiAlert v-else-if="!data" type="warning" title="安全基线尚未加载">
        {{ error || '基线请求没有返回数据。' }}
        <template #action>
          <UiButton size="small" @click="load">重新读取</UiButton>
        </template>
      </UiAlert>

      <UiPageTabs
        v-else-if="data"
        v-model:active-key="tab"
        :items="tabs"
        aria-label="安全分类"
      >
        <template #tab-overview>
          <SecurityOverview
            :baseline="data"
            :refreshing="refreshing"
            @refresh="load"
            @open-tab="openTab"
          />
        </template>

        <template #tab-ssh>
          <SecuritySSH :ssh="data.ssh" @applied="load" />
        </template>

        <template #tab-firewall>
          <SecurityFirewall :firewall="data.firewall" />
          <SecurityFirewallRules />
        </template>

        <template #tab-ports>
          <SecurityPorts :ports="data.ports" />
        </template>

        <template #tab-assets>
          <SecurityAssets :baseline="data" />
        </template>

        <template #tab-entrance>
          <EntrancePanel embedded @status="entranceEnabled = $event" />
        </template>

        <template #tab-whitelist>
          <SecurityWhitelist />
        </template>

        <template #tab-sessions>
          <SecuritySessions />
        </template>

        <template #tab-audit>
          <SecurityAudit />
        </template>
      </UiPageTabs>
    </template>
  </PageShell>
</template>

<style scoped>
.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
