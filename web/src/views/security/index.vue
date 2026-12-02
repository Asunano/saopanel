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
import SecurityBaselineChecks from './components/SecurityBaselineChecks.vue'
import SecurityFindings from './components/SecurityFindings.vue'
import SecurityFirewall from './components/SecurityFirewall.vue'
import SecurityFirewallRules from './components/SecurityFirewallRules.vue'
import SecurityOverview from './components/SecurityOverview.vue'
import SecurityPorts from './components/SecurityPorts.vue'
import SecuritySessions from './components/SecuritySessions.vue'
import SecuritySSH from './components/SecuritySSH.vue'
import SecuritySubTabs from './components/SecuritySubTabs.vue'
import SecurityWhitelist from './components/SecurityWhitelist.vue'
import { LEGACY, VALID, groupItems, subsOf, subItemsFor } from './categories'

const route = useRoute()
const router = useRouter()
const isAdmin = computed(() => session.user?.role === 'admin')

const data = ref<SecurityBaseline | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const refreshedAt = ref('')
const entranceEnabled = ref<boolean | null>(null)

const groups = computed(() => groupItems(data.value))
const subItems = computed(() => subItemsFor(tab.value, data.value))

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return VALID.has(key) ? key : 'overview'
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'overview') delete query.tab
    else query.tab = key
    const first = subsOf(key)[0]
    if (first) query.sub = first.key
    else delete query.sub
    void router.replace({ query })
  },
})

const sub = computed({
  get: () => {
    const items = subsOf(tab.value)
    if (items.length === 0) return ''
    const key = String(route.query.sub ?? '')
    return items.some((item) => item.key === key) ? key : items[0].key
  },
  set: (key: string) => {
    void router.replace({ query: { ...route.query, sub: key } })
  },
})

function openTarget(key: string) {
  const target = LEGACY[key]
  if (!target) return
  const query = { ...route.query }
  if (target.tab === 'overview') delete query.tab
  else query.tab = target.tab
  if (target.sub) query.sub = target.sub
  else delete query.sub
  void router.replace({ query })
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

watch(
  () => route.query.tab,
  () => {
    const raw = String(route.query.tab ?? '')
    const legacy = LEGACY[raw]
    if (legacy && !route.query.sub) {
      const query = { ...route.query }
      if (legacy.tab === 'overview') delete query.tab
      else query.tab = legacy.tab
      if (legacy.sub) query.sub = legacy.sub
      else delete query.sub
      void router.replace({ query })
      return
    }
    if (VALID.has(raw)) {
      const items = subsOf(raw)
      const current = String(route.query.sub ?? '')
      if (items.length && !items.some((item) => item.key === current)) {
        void router.replace({ query: { ...route.query, sub: items[0].key } })
      }
      return
    }
    if (!legacy) return
    const query = { ...route.query }
    if (legacy.tab === 'overview') delete query.tab
    else query.tab = legacy.tab
    if (legacy.sub) query.sub = legacy.sub
    else delete query.sub
    void router.replace({ query })
  },
  { immediate: true },
)

watch([tab, sub], () => {
  void nextTick(() => {
    document.getElementById('main-content')?.scrollTo({ top: 0 })
    const pane = Array.from(
      document.querySelectorAll<HTMLElement>('.security-page .security-tab'),
    ).find((section) => !section.closest('[hidden]'))
    pane?.scrollTo({ top: 0 })
  })
})
</script>

<template>
  <PageShell fill class="security-page">
    <PageHeader
      title="安全"
      description="风险概览、访问控制与主机加固；写操作先预演，再输入确认。"
      compact
    >
      <template #extra>
        <span v-if="refreshedAt" class="hint">基线刷新 {{ refreshedAt }}</span>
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
        :items="groups"
        class="security-tabs"
        fill
        aria-label="安全分类"
      >
        <template #tab-overview>
          <div class="security-tab">
            <SecurityOverview
              :baseline="data"
              :refreshing="refreshing"
              @refresh="load"
              @open-tab="openTarget"
            />
          </div>
        </template>

        <template #tab-access>
          <div class="security-tab">
            <div class="group-body">
              <SecuritySubTabs v-model:active-key="sub" :items="subItems" aria-label="访问控制分类" />
              <template v-if="sub === 'entrance'">
                <EntrancePanel embedded @status="entranceEnabled = $event" />
              </template>
              <SecuritySSH
                v-else-if="sub === 'ssh'"
                class="security-fill"
                :ssh="data.ssh"
                :audit="false"
                @applied="load"
              />
              <SecurityWhitelist v-else-if="sub === 'whitelist'" class="security-fill" />
              <SecuritySessions v-else :baseline="data" class="security-fill" />
            </div>
          </div>
        </template>

        <template #tab-edge>
          <div class="security-tab">
            <div class="group-body">
              <SecuritySubTabs v-model:active-key="sub" :items="subItems" aria-label="边界防护分类" />
              <template v-if="sub === 'firewall'">
                <SecurityFirewall :firewall="data.firewall" />
                <SecurityFirewallRules />
              </template>
              <SecurityPorts v-else :ports="data.ports" class="security-fill" />
            </div>
          </div>
        </template>

        <template #tab-assets>
          <div class="security-tab">
            <div class="group-body">
              <SecuritySubTabs v-model:active-key="sub" :items="subItems" aria-label="证书资产分类" />
              <SecurityAssets
                :baseline="data"
                :section="sub === 'resources' ? 'resources' : 'certs'"
                class="security-fill"
              />
            </div>
          </div>
        </template>

        <template #tab-audit>
          <div class="security-tab">
            <div class="group-body">
              <SecuritySubTabs v-model:active-key="sub" :items="subItems" aria-label="审计事件分类" />
              <SecurityFindings
                v-if="sub === 'findings'"
                class="security-fill"
                :findings="data.findings"
                :overall="data.overall"
              />
              <SecurityAudit v-else class="security-fill" />
            </div>
          </div>
        </template>

        <template #tab-hardening>
          <div class="security-tab">
            <div class="group-body">
              <SecuritySubTabs v-model:active-key="sub" :items="subItems" aria-label="系统加固分类" />
              <SecurityBaselineChecks
                v-if="sub === 'baseline'"
                :baseline="data"
                :refreshing="refreshing"
                class="security-fill"
                @refresh="load"
              />
              <SecuritySSH v-else :ssh="data.ssh" :hardening="false" class="security-fill" />
            </div>
          </div>
        </template>
      </UiPageTabs>
    </template>
  </PageShell>
</template>

<style scoped>
.security-page {
  height: 100%;
  min-height: 0;
  gap: var(--sp-12);
  overflow: hidden;
}

/* The categories sit one step tighter than the shared rhythm. This lands on
   the wrapper's own root, so it is a page decision, not a reach inside. */
.security-page .security-tabs {
  gap: var(--sp-12);
}

/* Each category supplies its own content; this surface is what scrolls, so the
   strip and the panel above stay put. */
.security-tab {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.group-body {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-height: 0;
  min-width: 0;
}

.security-fill {
  flex: 1 1 auto;
  min-height: 0;
}

@media (max-width: 720px) {
  .security-page {
    height: 100%;
  }

  .security-tab {
    padding-bottom: var(--sp-16);
  }

  .group-body {
    min-height: 100%;
  }

  .security-fill {
    min-height: auto;
  }
}
</style>
