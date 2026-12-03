<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  PageHeader,
  PageShell,
  SettingsSection,
  StatusTag,
  UiButton,
  UiModal,
  UiPageTabs,
} from '../../components/ui'
import { session } from '../../state'
import PanelTlsCard from '../../components/PanelTlsCard.vue'
import { usePanelHealth } from './usePanelHealth'
import { useSettingsTabs, type SettingsTab } from './useSettingsTabs'
import { provideSettingsDirtyRegistry } from './useSettingsDirty'
import AccessNetworkCard from './components/AccessNetworkCard.vue'
import ActiveSessionsCard from './components/ActiveSessionsCard.vue'
import CloudBackupCard from './components/CloudBackupCard.vue'
import MaintenanceCard from './components/MaintenanceCard.vue'
import PanelInfoCard from './components/PanelInfoCard.vue'
import SettingsAside from './components/SettingsAside.vue'
import TwoFactorCard from './components/TwoFactorCard.vue'
import UpdateCard from './components/UpdateCard.vue'
import UsersAndKeysCard from './components/UsersAndKeysCard.vue'

const TABS: SettingsTab[] = [
  { key: 'panel', title: '面板', description: '版本、健康与 HTTPS 摘要' },
  { key: 'account', title: '账户安全', description: '两步验证与登录设备' },
  { key: 'access', title: '访问与网络', description: '来源、入口门禁、端口与 HTTPS' },
  { key: 'users', title: '用户与密钥', description: '角色、API 密钥与权限' },
  { key: 'backup', title: '云备份', description: '远端镜像与保留策略' },
  { key: 'update', title: '更新', description: '签名发布源与升级命令' },
  { key: 'maintenance', title: '维护', description: '面板自备份与恢复' },
]

const route = useRoute()
const router = useRouter()
const { tabs, activeTab, applyHashTab: applyTabsHash } = useSettingsTabs(TABS)
const { health, loading: healthLoading, load: loadHealth } = usePanelHealth()
const dirtyRegistry = provideSettingsDirtyRegistry()
const leaveOpen = ref(false)
const pendingPath = ref('')
let bypassLeave = false
let removeRouterGuard: (() => void) | null = null

const dirtyEntries = computed(() =>
  Object.values(dirtyRegistry).filter((entry) => entry.dirty),
)
const hasDirty = computed(() => dirtyEntries.value.length > 0)
const dirtyLabels = computed(() =>
  dirtyEntries.value.map((entry) => entry.label).join('、'),
)

function applyHashTab() {
  // Model configuration moved to the assistant it configures (/ai?tab=models).
  // Old bookmarks and the retired links still carry #ai, so send them there
  // instead of landing on a tab that no longer exists.
  if (
    !session.twoFactorSetupRequired &&
    (route.hash === '#ai' || String(route.query.tab ?? '') === 'ai')
  ) {
    void router.replace({ path: '/ai', query: { tab: 'models' }, hash: '' })
    return
  }
  applyTabsHash(route.hash, String(route.query.tab ?? 'panel'))
}

function onBeforeUnload(event: BeforeUnloadEvent) {
  if (!hasDirty.value) return
  event.preventDefault()
  event.returnValue = ''
}

function cancelLeave() {
  leaveOpen.value = false
  pendingPath.value = ''
}

function confirmLeave() {
  const path = pendingPath.value
  if (!path) return
  cancelLeave()
  bypassLeave = true
  void router.push(path).finally(() => {
    bypassLeave = false
  })
}

function focusDirty(tab: string) {
  activeTab.value = tab
}

onMounted(async () => {
  window.addEventListener('beforeunload', onBeforeUnload)
  removeRouterGuard = router.beforeEach((to, from) => {
    if (to.path === from.path) return true
    if (to.name === 'login' || to.name === 'setup') return true
    if (!hasDirty.value || bypassLeave) return true
    pendingPath.value = to.fullPath
    leaveOpen.value = true
    return false
  })
  await loadHealth()
  applyHashTab()
  if (session.twoFactorSetupRequired || session.user?.role !== 'admin') {
    applyTabsHash('#2fa', 'account')
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', onBeforeUnload)
  removeRouterGuard?.()
  removeRouterGuard = null
})

watch(() => route.hash, applyHashTab)
</script>

<template>
  <PageShell class="settings-page">
    <PageHeader
      title="设置"
      description="面板身份、账户安全、访问控制与更新通道。"
      compact
    >
      <template #extra>
        <StatusTag v-if="hasDirty" tone="warning" text="有未保存修改" dot />
      </template>
    </PageHeader>

    <div v-if="hasDirty" class="dirty-strip" role="status" aria-live="polite">
      <span class="dirty-title">未保存：</span>
      <button
        v-for="entry in dirtyEntries"
        :key="entry.id"
        type="button"
        class="dirty-chip"
        @click="focusDirty(entry.tab)"
      >
        {{ entry.label }}
      </button>
      <span class="dirty-note">离开或刷新前请先保存或放弃。</span>
    </div>

    <div class="settings-workspace">
      <div class="settings-main">
        <UiPageTabs
          v-model:active-key="activeTab"
          :items="tabs"
          class="settings-tabs"
          sticky
          aria-label="设置分类"
        >
          <template #tab-panel>
            <div class="panel-columns">
              <PanelInfoCard :health="health" :loading="healthLoading" />
              <PanelTlsCard :health="health" :loading="healthLoading" />
            </div>
            <SettingsSection
              title="保存与生效"
              description="每个设置区独立保存；保存后注意生效方式，避免在维护窗口外误改监听。"
              :show-footer="false"
            >
              <div class="effect-grid">
                <div class="effect">
                  <StatusTag tone="success" text="独立保存" />
                  <p>各设置区互不覆盖；一个区保存失败，不会写入其他区。</p>
                </div>
                <div class="effect">
                  <StatusTag tone="warning" text="需重启" />
                  <p>端口、TLS、IP 白名单、Docker 与云备份在重启面板后生效。</p>
                </div>
                <div class="effect">
                  <StatusTag tone="info" text="立即生效" />
                  <p>两步验证、用户、API 密钥和更新通道保存后立即生效。</p>
                </div>
              </div>
            </SettingsSection>
          </template>

          <template #tab-account>
            <div class="account-columns">
              <TwoFactorCard />
              <ActiveSessionsCard v-if="!session.twoFactorSetupRequired" />
            </div>
          </template>

          <template #tab-access>
            <AccessNetworkCard />
          </template>

          <template #tab-users>
            <UsersAndKeysCard />
          </template>

          <template #tab-backup>
            <CloudBackupCard />
          </template>

          <template #tab-update>
            <UpdateCard />
          </template>

          <template #tab-maintenance>
            <MaintenanceCard />
          </template>
        </UiPageTabs>
      </div>

      <div class="settings-aside-wrap">
        <SettingsAside
          :health="health"
          :loading="healthLoading"
          :active-tab="activeTab"
          :tabs="tabs"
          @select="activeTab = $event"
        />
      </div>
    </div>

    <UiModal
      :visible="leaveOpen"
      title="有未保存的修改"
      :width="520"
      @cancel="cancelLeave"
    >
      <p class="leave-message">
        {{ dirtyLabels }} 尚未保存。离开后这些修改会丢失；已保存的设置不受影响。
      </p>
      <template #footer>
        <div class="leave-actions">
          <UiButton @click="cancelLeave">留在此页</UiButton>
          <UiButton status="danger" @click="confirmLeave">放弃修改并离开</UiButton>
        </div>
      </template>
    </UiModal>
  </PageShell>
</template>

<style scoped>
.settings-page {
  padding-top: var(--sp-16);
  gap: var(--sp-12);
}

.settings-workspace {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-items: start;
  gap: var(--sp-16);
  min-width: 0;
}

.settings-main {
  min-width: 0;
}

/* The settings workspace sits one step tighter than the shared rhythm. */
.settings-main .settings-tabs {
  gap: var(--sp-12);
}

.settings-aside-wrap {
  display: none;
  min-width: 0;
}

.panel-columns {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(520px, 100%), 1fr));
  align-items: start;
  gap: var(--sp-16);
}

.account-columns {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(440px, 100%), 1fr));
  align-items: start;
  gap: var(--sp-16);
}

.effect-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(240px, 100%), 1fr));
  gap: var(--sp-16);
  padding: var(--sp-16) 0;
}

.effect {
  display: flex;
  min-width: 0;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--sp-8);
}

.effect p {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.dirty-strip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid rgba(var(--warning-6), 0.28);
  border-radius: var(--border-radius-medium);
  background: rgba(var(--warning-6), 0.1);
}

.dirty-title {
  color: var(--color-text-1);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.dirty-chip {
  padding: 0 var(--sp-8);
  border: 1px solid rgba(var(--warning-6), 0.4);
  border-radius: var(--border-radius-round);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.dirty-chip:hover {
  border-color: rgb(var(--warning-6));
}

.dirty-note {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.leave-message {
  margin: 0;
  color: var(--color-text-2);
  line-height: 1.6;
}

.leave-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
}

@media (min-width: 1600px) {
  .settings-workspace {
    grid-template-columns: minmax(0, 1fr) 300px;
  }

  .settings-aside-wrap {
    position: sticky;
    top: var(--sp-16);
    display: block;
    max-height: calc(
      100dvh - var(--topbar-h) - var(--page-padding) - var(--page-tabs-height)
    );
    overflow-y: auto;
    overscroll-behavior: contain;
  }
}

@media (max-width: 720px) {
  .dirty-strip,
  .leave-actions {
    align-items: stretch;
  }

  .dirty-chip {
    flex: 1 1 auto;
  }
}
</style>
