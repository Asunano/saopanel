<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { PageHeader, PageShell, UiAlert, UiButton, UiEmpty, UiPageTabs, UiSkeleton, toast } from '../../components/ui'
import { AiRequestError, deleteProvider, listProviders, saveProvider, type Provider } from '../../api/ai'
import { session } from '../../state'
import PanelTlsCard from '../../components/PanelTlsCard.vue'
import { usePanelHealth } from './usePanelHealth'
import PanelInfoCard from './components/PanelInfoCard.vue'
import ProviderDialog from './components/ProviderDialog.vue'
import ProviderRow from './components/ProviderRow.vue'
import TwoFactorCard from './components/TwoFactorCard.vue'
import ActiveSessionsCard from './components/ActiveSessionsCard.vue'
import AccessNetworkCard from './components/AccessNetworkCard.vue'
import MaintenanceCard from './components/MaintenanceCard.vue'
import UpdateCard from './components/UpdateCard.vue'
import CloudBackupCard from './components/CloudBackupCard.vue'
import UsersAndKeysCard from './components/UsersAndKeysCard.vue'
import ModelSettingsModal from '../ai/components/ModelSettingsModal.vue'
import { useSettingsTabs } from './useSettingsTabs'

const TABS = [
  { key: 'panel', title: '面板' },
  { key: 'account', title: '账户安全' },
  { key: 'access', title: '访问与网络' },
  { key: 'users', title: '用户与密钥' },
  { key: 'backup', title: '云备份' },
  { key: 'update', title: '更新' },
  { key: 'maintenance', title: '维护' },
  { key: 'ai', title: 'AI 模型' },
]

const route = useRoute()
const { tabs, activeTab, applyHashTab: applyTabsHash } = useSettingsTabs(TABS)

function applyHashTab() {
  if (route.hash === '#ai' && !session.twoFactorSetupRequired) applyTabsHash('#ai', 'ai')
  else applyTabsHash(route.hash, String(route.query.tab ?? 'panel'))
}

const providers = ref<Provider[]>([])
const loading = ref(true)
const error = ref('')
const unavailable = ref(false)
const dialogVisible = ref(false)
const dialogMode = ref<'add' | 'rekey'>('add')
const dialogProvider = ref<Provider | null>(null)
const busyId = ref('')
const paramsVisible = ref(false)
const paramsProvider = ref<Provider | null>(null)
const { health, loading: healthLoading, load: loadHealth } = usePanelHealth()

const firstEnabledId = computed(
  () => providers.value.find((p) => p.enabled && usable(p))?.id ?? '',
)

// supported is not enough: a legacy row may have kind=openai and a bad URL.
function usable(provider: Provider): boolean {
  return (
    (provider.kind === 'openai' || provider.kind === 'ollama') &&
    provider.base_url_valid !== false
  )
}

function messageOf(e: unknown): string {
  if (e instanceof AiRequestError) return e.message
  return e instanceof Error ? e.message : String(e)
}

async function load() {
  loading.value = true
  try {
    providers.value = await listProviders()
    try {
      const keep = providers.value.find((p) => p.enabled && usable(p))?.id
      if (await normalizeEnabled(keep)) {
        providers.value = await listProviders()
      }
    } catch {
      // The list stays; the next toggle or save re-applies the single-model rule.
    }
    error.value = ''
    unavailable.value = false
  } catch (e) {
    providers.value = []
    if (e instanceof AiRequestError && (e.status === 404 || e.status === 503)) {
      unavailable.value = true
      error.value = 'AI 模块未启用或不可用'
    } else {
      unavailable.value = false
      error.value = messageOf(e)
    }
  } finally {
    loading.value = false
  }
}

async function normalizeEnabled(keepID?: string): Promise<boolean> {
  const extras = providers.value.filter((p) => p.enabled && (p.id !== keepID || !usable(p)))
  for (const extra of extras) {
    await saveProvider({
      id: extra.id,
      kind: extra.kind,
      base_url: extra.base_url,
      model: extra.model,
      enabled: false,
    })
  }
  return extras.length > 0
}

function openAdd() {
  dialogMode.value = 'add'
  dialogProvider.value = null
  dialogVisible.value = true
}

function openRekey(provider: Provider) {
  dialogMode.value = 'rekey'
  dialogProvider.value = provider
  dialogVisible.value = true
}

function openParams(provider: Provider) {
  paramsProvider.value = provider
  paramsVisible.value = true
}

async function toggle(provider: Provider, enabled: boolean) {
  if (busyId.value || !usable(provider)) return
  busyId.value = provider.id
  try {
    if (enabled) await normalizeEnabled(provider.id)
    await saveProvider({
      id: provider.id,
      kind: provider.kind,
      base_url: provider.base_url,
      model: provider.model,
      enabled,
    })
    toast.success(enabled ? '已启用' : '已停用')
    await load()
  } catch (e) {
    toast.error(messageOf(e))
    await load()
  } finally {
    busyId.value = ''
  }
}

async function remove(provider: Provider) {
  if (busyId.value) return
  busyId.value = provider.id
  try {
    await deleteProvider(provider.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    busyId.value = ''
  }
}

async function afterSaved(saved?: Provider) {
  if (saved?.enabled && usable(saved)) {
    providers.value = await listProviders()
    await normalizeEnabled(saved.id)
  }
  await load()
}

onMounted(async () => {
  await loadHealth()
  applyHashTab()
  if (session.twoFactorSetupRequired || session.user?.role !== 'admin') {
    loading.value = false
  } else {
    await load()
  }
})

// The AI endpoints are blocked while the session is restricted to 2FA setup.
watch(
  () => session.twoFactorSetupRequired,
  (blocked) => {
    if (!blocked && session.user?.role === 'admin') void load()
  },
)
watch(() => route.hash, applyHashTab)
</script>

<template>
  <PageShell>
    <PageHeader
      title="设置"
      description="面板信息、账户安全、访问控制与签名更新通道；网络相关修改仍需重启面板。"
    />

    <UiPageTabs v-model:active-key="activeTab" :items="tabs" aria-label="设置分类">
      <template #tab-panel>
        <div class="panel-grid">
          <PanelInfoCard :health="health" :loading="healthLoading" />
          <PanelTlsCard :health="health" :loading="healthLoading" />
        </div>
      </template>

      <template #tab-account>
        <TwoFactorCard />
        <ActiveSessionsCard v-if="!session.twoFactorSetupRequired" />
      </template>

      <template #tab-access>
        <AccessNetworkCard />
      </template>

      <template #tab-users>
        <UsersAndKeysCard />
      </template>

      <template #tab-update>
        <UpdateCard />
      </template>

      <template #tab-backup>
        <CloudBackupCard />
      </template>

      <template #tab-maintenance>
        <MaintenanceCard />
      </template>

      <template #tab-ai>
        <section id="ai" class="section">
          <div class="section-head">
            <div>
              <h2 class="section-title">AI 模型</h2>
              <p class="hint">Key 加密保存在本机，列表里只显示掩码；同一时间只有一个模型在用。</p>
            </div>
            <UiButton v-if="providers.length" type="primary" @click="openAdd">添加模型</UiButton>
          </div>

          <UiAlert v-if="error" type="error" :title="unavailable ? 'AI 模块不可用' : '读取失败'">
            {{ error }}
            <template #action>
              <UiButton size="small" @click="load">重试</UiButton>
            </template>
          </UiAlert>

          <UiSkeleton v-else-if="loading" :animation="true" />

          <div v-else-if="providers.length === 0" class="empty">
            <UiEmpty description="还没有模型。填一个 OpenAI 兼容服务就能开始对话。" />
            <UiButton type="primary" @click="openAdd">添加模型</UiButton>
          </div>

          <div v-else class="list">
            <ProviderRow
              v-for="provider in providers"
              :key="provider.id"
              :provider="provider"
              :active="provider.id === firstEnabledId"
              :busy="busyId === provider.id"
              @toggle="toggle(provider, $event)"
              @params="openParams(provider)"
              @rekey="openRekey(provider)"
              @remove="remove(provider)"
            />
          </div>
        </section>
      </template>
    </UiPageTabs>

    <ProviderDialog
      v-model:visible="dialogVisible"
      :mode="dialogMode"
      :provider="dialogProvider"
      @saved="afterSaved"
    />

    <ModelSettingsModal
      :visible="paramsVisible"
      :provider="paramsProvider"
      @update:visible="paramsVisible = $event"
      @saved="afterSaved"
    />
  </PageShell>
</template>

<style scoped>
.panel-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(360px, 100%), 1fr));
  gap: var(--sp-16);
  align-items: start;
}

.section {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-2);
}

.section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.section-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-4);
}

.empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
