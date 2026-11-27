<script setup lang="ts">
// 设置: one section today — the model configuration the chat page points at.
// The list is the source of truth for "is the assistant usable", so the page
// never guesses: it reads /api/ai/providers on mount and says so when the
// module is off instead of showing a blank card.

import { computed, nextTick, onMounted, ref } from 'vue'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiEmpty,
  UiSkeleton,
  toast,
} from '../../components/ui'
import {
  AiRequestError,
  deleteProvider,
  listProviders,
  saveProvider,
  type Provider,
} from '../../api/ai'
import ProviderDialog from './components/ProviderDialog.vue'
import ProviderRow from './components/ProviderRow.vue'
import ModelSettingsModal from '../ai/components/ModelSettingsModal.vue'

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
  () => providers.value.find((p) => p.enabled && usable(p))?.id ?? '',
)

// supported is not enough: a legacy row may have kind=openai and a bad URL.
// The server computes base_url_valid with the one endpoint rule.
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
    // Rows saved before the single-model rule can leave two enabled: keep the
    // first supported one and switch everything else off. An unsupported row
    // (anthropic) must never hold "current": it can only be deleted.
    try {
      const keep = providers.value.find((p) => p.enabled && usable(p))?.id
      if (await normalizeEnabled(keep)) {
        providers.value = await listProviders()
      }
    } catch {
      // The list stays; the next toggle or save re-applies the rule.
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

// normalizeEnabled turns off every enabled row except keepID, and every row
// whose URL or kind cannot be used regardless of keepID. The caller reloads
// when it changed.
async function normalizeEnabled(keepID?: string): Promise<boolean> {
  const extras = providers.value.filter(
    (p) => p.enabled && (p.id !== keepID || !usable(p)),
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
    // Turn the others off first: at no point may two rows be enabled, and the
    // loop must never pick an older row while the target is being switched on.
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
  // A newly saved enabled row wins over whatever was enabled before, which is
  // not necessarily the first row load() would keep.
  if (saved?.enabled && usable(saved)) {
    providers.value = await listProviders()
    await normalizeEnabled(saved.id)
  }
  await load()
}

onMounted(async () => {
  await load()
  if (window.location.hash !== '#ai') return
  await nextTick()
  document.getElementById('ai')?.scrollIntoView({ block: 'start' })
})
</script>

<template>
  <PageShell>
    <PageHeader title="设置" description="面板级配置" />

    <section id="ai" class="section">
      <div class="section-head">
        <h2 class="section-title">AI 模型</h2>
        <UiButton v-if="providers.length" type="primary" @click="openAdd">添加模型</UiButton>
      </div>
      <p class="hint">Key 加密保存在本机，列表里只显示掩码。</p>
      <p class="hint">列表里同一时间只有一个模型在用。</p>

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
  align-items: center;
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
</style>
