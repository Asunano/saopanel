<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  SettingsSection,
  UiAlert,
  UiButton,
  UiEmpty,
  UiSkeleton,
  toast,
} from '../../../components/ui'
import {
  AiRequestError,
  deleteProvider,
  listProviders,
  saveProvider,
  type Provider,
} from '../../../api/ai'
import { session } from '../../../state'
import ModelSettingsModal from '../../ai/components/ModelSettingsModal.vue'
import ProviderDialog from './ProviderDialog.vue'
import ProviderRow from './ProviderRow.vue'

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

const firstEnabledId = computed(
  () => providers.value.find((provider) => provider.enabled && usable(provider))?.id ?? '',
)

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
      const keep = providers.value.find((provider) => provider.enabled && usable(provider))?.id
      if (await normalizeEnabled(keep)) {
        providers.value = await listProviders()
      }
    } catch {
      // Keep the list; the next toggle or save re-applies the single-model rule.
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
  const extras = providers.value.filter(
    (provider) => provider.enabled && (provider.id !== keepID || !usable(provider)),
  )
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
  if (session.twoFactorSetupRequired || session.user?.role !== 'admin') {
    loading.value = false
    return
  }
  await load()
})

watch(
  () => session.twoFactorSetupRequired,
  (blocked) => {
    if (!blocked && session.user?.role === 'admin') void load()
  },
)
</script>

<template>
  <div class="ai-model-stack">
    <SettingsSection
      id="ai"
      title="AI 模型"
      description="Key 加密保存在本机，列表里只显示掩码；同一时间只有一个模型在用。"
      :show-footer="false"
    >
      <template #header>
        <UiButton v-if="providers.length" type="primary" @click="openAdd">添加模型</UiButton>
      </template>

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
    </SettingsSection>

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
  </div>
</template>

<style scoped>
.ai-model-stack {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-16);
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
</style>
