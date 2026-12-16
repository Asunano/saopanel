<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import {
  getPanelSettings,
  savePanelSettings,
  toPanelSettingsUpdate,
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

const profileOptions = [
  { label: '标准档（默认）', value: 'standard' },
  { label: '低内存档（tiny）', value: 'tiny' },
]

const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const error = ref('')
const committed = ref('standard')
const selected = ref('standard')
const saved = ref(false)

const dirty = computed(
  () => !loading.value && !loadError.value && selected.value !== committed.value,
)

useSettingsDirtyFlag('memory-profile', '内存档位', 'panel', () => dirty.value)

function normalize(value: string): string {
  return value === 'tiny' ? 'tiny' : 'standard'
}

function labelOf(value: string): string {
  return value === 'tiny' ? '低内存档（tiny）' : '标准档（默认）'
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return '只有管理员可以修改面板设置'
  if (e instanceof ApiError && e.status === 422) return e.message
  return e instanceof Error ? e.message : '请求失败'
}

async function load() {
  loading.value = true
  loadError.value = ''
  error.value = ''
  saved.value = false
  try {
    const view = await getPanelSettings()
    const profile = normalize(toPanelSettingsUpdate(view).memory_profile)
    committed.value = profile
    selected.value = profile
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
  try {
    // Read the latest full document before writing: PUT replaces every
    // section, so a stale copy here would roll back other tab's saves.
    const view = await getPanelSettings()
    const body = {
      ...toPanelSettingsUpdate(view),
      memory_profile: selected.value,
    }
    const next = toPanelSettingsUpdate(await savePanelSettings(body))
    const profile = normalize(next.memory_profile)
    committed.value = profile
    selected.value = profile
    saved.value = true
    toast.success('内存档位已保存，重启面板后生效')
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
    title="内存档位"
    description="按主机内存选择面板运行档位；默认标准档，保存后需要重启面板。"
    :dirty="dirty"
    :saving="saving"
    :error="error"
    save-label="保存内存档位"
    @save="save"
    @discard="discard"
  >
    <template #header>
      <UiTag size="small" color="orange">保存后需重启</UiTag>
    </template>
    <template #state>
      <template v-if="loading">读取中…</template>
      <template v-else-if="loadError">不可用</template>
      <template v-else>已保存：{{ labelOf(committed) }}</template>
    </template>

    <UiAlert v-if="loadError" type="error" title="读取面板设置失败">
      {{ loadError }}
      <template #action>
        <UiButton size="small" @click="load">重新读取</UiButton>
      </template>
    </UiAlert>
    <UiSkeleton v-else-if="loading" :animation="true" />

    <template v-else>
      <UiAlert v-if="saved" type="warning" title="已保存，重启面板后生效">
        新档位已写入 panel.yaml。可执行 <code>sp restart</code> 或
        <code>systemctl restart saopanel</code> 重启面板；重启后节点 agent
        会自动重连并应用同一档位。
      </UiAlert>

      <SettingsRow
        label="运行档位"
        hint="标准档适合常规内存；低内存档（tiny）降低 GOGC/GOMEMLIMIT、采样间隔放宽到 60 秒并关闭持久化指标历史，适合 1C1G 小内存主机。"
      >
        <template #control>
          <div role="group" aria-label="内存档位">
            <UiSelect v-model="selected" :options="profileOptions" :disabled="saving" />
          </div>
        </template>
      </SettingsRow>

      <UiAlert type="info" title="安装脚本不再区分档位">
        安装脚本不再区分档位，所有安装统一在这里切换并保存。
      </UiAlert>
    </template>
  </SettingsSection>
</template>

<style scoped>
code {
  font-family: var(--font-mono);
}
</style>
