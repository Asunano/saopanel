<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import {
  getMirrorSettings,
  saveMirrorSettings,
  type MirrorSettings,
} from '../../../api/settings'
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
  UiSelect,
  UiSkeleton,
  UiTag,
  toast,
} from '../../../components/ui'
import { useSettingsDirtyFlag } from '../useSettingsDirty'

const modeOptions = [
  { label: '自动（默认）', value: 'auto' },
  { label: '仅直连 GitHub', value: 'direct' },
  { label: '仅镜像', value: 'mirror' },
]

const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const error = ref('')
const committed = ref('auto')
const selected = ref('auto')
const mirrors = ref<string[]>([])
const defaultMode = ref('auto')
const saved = ref(false)

const dirty = computed(
  () => !loading.value && !loadError.value && selected.value !== committed.value,
)

useSettingsDirtyFlag('mirror-source', '镜像源', 'update', () => dirty.value)

function normalizeMode(value: string): string {
  const mode = String(value || '').trim().toLowerCase()
  return mode === 'direct' || mode === 'mirror' ? mode : 'auto'
}

function labelOf(value: string): string {
  switch (normalizeMode(value)) {
    case 'direct':
      return '仅直连 GitHub'
    case 'mirror':
      return '仅镜像'
    default:
      return '自动（默认）'
  }
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return '只有管理员可以修改镜像源设置'
  if (e instanceof ApiError && (e.status === 422 || e.status === 503)) return e.message
  return e instanceof Error ? e.message : '请求失败'
}

function apply(view: MirrorSettings) {
  const fallback = normalizeMode(view.default_mode || 'auto')
  const mode = normalizeMode(view.mode || fallback)
  committed.value = mode
  selected.value = mode
  defaultMode.value = fallback
  mirrors.value = Array.isArray(view.mirrors)
    ? view.mirrors.filter((item) => typeof item === 'string' && item.trim() !== '')
    : []
}

async function load() {
  loading.value = true
  loadError.value = ''
  error.value = ''
  saved.value = false
  try {
    apply(await getMirrorSettings())
  } catch (e) {
    loadError.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

function discard() {
  if (saving.value) return
  selected.value = committed.value
  error.value = ''
  saved.value = false
}

async function save() {
  if (saving.value || !dirty.value) return
  saving.value = true
  error.value = ''
  saved.value = false
  try {
    const next = await saveMirrorSettings(selected.value)
    if (next && typeof next.mode === 'string') {
      apply(next)
    } else {
      committed.value = selected.value
    }
    saved.value = true
    toast.success('镜像源已保存')
  } catch (e) {
    error.value = messageOf(e)
    toast.error(error.value)
  } finally {
    saving.value = false
  }
}

watch(selected, () => {
  if (selected.value !== committed.value) saved.value = false
})

onMounted(load)
</script>

<template>
  <SettingsSection
    title="镜像源"
    description="用于面板更新、应用商店索引与应用包下载；默认自动，直连失败后依次切换镜像。"
    :dirty="dirty"
    :saving="saving"
    :error="error"
    save-label="保存镜像源"
    @save="save"
    @discard="discard"
  >
    <template #header>
      <UiTag v-if="!loading && !loadError" size="small" color="arcoblue">
        {{ `当前：${labelOf(committed)}` }}
      </UiTag>
    </template>
    <template #state>
      <template v-if="loading">读取中…</template>
      <template v-else-if="loadError">不可用</template>
      <template v-else>
        已保存：{{ labelOf(committed) }}<template v-if="defaultMode !== committed">（默认 {{ labelOf(defaultMode) }}）</template>
      </template>
    </template>

    <UiAlert v-if="loadError" type="error" title="读取镜像源设置失败">
      {{ loadError }}
      <template #action>
        <UiButton size="small" @click="load">重新读取</UiButton>
      </template>
    </UiAlert>
    <UiSkeleton v-else-if="loading" :animation="true" :rows="3" />

    <template v-else>
      <UiAlert v-if="saved" type="info" title="镜像源已保存">
        新设置已立即用于面板更新检查；节点 agent 在重启或重连面板后应用（用于应用商店索引与应用包下载）。
      </UiAlert>

      <SettingsRow
        label="镜像源档位"
        hint="自动：先直连 GitHub，约 5 秒超时/不响应/失败后依次切换下方两个镜像；仅直连：只访问 GitHub；仅镜像：依次使用两个镜像，不直连。"
      >
        <template #control>
          <div role="group" aria-label="镜像源档位">
            <UiSelect v-model="selected" :options="modeOptions" :disabled="saving" />
          </div>
        </template>
      </SettingsRow>

      <div class="mirror-block">
        <h3 class="mirror-title">镜像地址</h3>
        <p class="mirror-hint">
          地址由后端配置提供，只读；保存后立即用于面板更新检查，节点 agent 重启/重连后应用。
        </p>
        <ol v-if="mirrors.length" class="mirror-list">
          <li v-for="(url, index) in mirrors" :key="url" class="mirror-item">
            <UiTag size="small" color="neutral">{{ index + 1 }}</UiTag>
            <code class="mirror-url">{{ url }}</code>
          </li>
        </ol>
        <p v-else class="mirror-hint">当前接口未返回镜像地址。</p>
      </div>
    </template>
  </SettingsSection>
</template>

<style scoped>
code {
  font-family: var(--font-mono);
}

.mirror-block {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12) 0;
}

.mirror-title {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-weight: 600;
}

.mirror-hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.mirror-list {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.mirror-item {
  display: flex;
  min-width: 0;
  align-items: flex-start;
  gap: var(--sp-8);
}

.mirror-url {
  flex: 1 1 auto;
  min-width: 0;
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
  word-break: break-all;
}
</style>
