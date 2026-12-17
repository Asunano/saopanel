<script setup lang="ts">
// "获取可用模型": read the upstream list, tick the ones to keep, add them in one
// request. The manual field covers gateways that do not implement /models or
// return a name the listing hides. Loading, a failed read, an empty upstream
// listing and "all upstream models already added" are separate states so the
// dialog never claims one is another.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCheckbox,
  UiEmpty,
  UiInput,
  UiModal,
  UiSkeleton,
  reportError,
  toast,
} from '../../../components/ui'
import {
  addChannelModels,
  fetchChannelModels,
  type AiChannel,
} from '../../../api/ai'

const props = defineProps<{
  visible: boolean
  channel: AiChannel | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved', channel: AiChannel): void
}>()

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const models = ref<string[]>([])
const picked = ref<string[]>([])
const filter = ref('')
const manual = ref('')

const existing = computed(() => new Set((props.channel?.models ?? []).map((m) => m.model)))
const available = computed(() =>
  models.value.filter((name) => !existing.value.has(name)),
)
const visibleModels = computed(() => {
  const q = filter.value.trim().toLowerCase()
  return q ? available.value.filter((name) => name.toLowerCase().includes(q)) : available.value
})
const manualNames = computed(() =>
  manual.value
    .split(/[\n,，;；]+/)
    .map((name) => name.trim())
    .filter(Boolean),
)
const toAdd = computed(() => [...new Set([...picked.value, ...manualNames.value])].filter(Boolean))
const allPicked = computed(
  () =>
    visibleModels.value.length > 0 &&
    visibleModels.value.every((name) => picked.value.includes(name)),
)

async function load() {
  const channel = props.channel
  if (!channel) return
  loading.value = true
  error.value = ''
  models.value = []
  picked.value = []
  filter.value = ''
  manual.value = ''
  try {
    models.value = await fetchChannelModels({ id: channel.id })
  } catch (e) {
    models.value = []
    error.value = e instanceof Error ? e.message : '读取上游模型列表失败'
  } finally {
    loading.value = false
  }
}

watch(
  [() => props.visible, () => props.channel?.id],
  ([visible]) => {
    if (visible) void load()
  },
)

function toggle(name: string, on: string | number | boolean) {
  const next = Boolean(on)
  picked.value = next
    ? [...picked.value, name]
    : picked.value.filter((item) => item !== name)
}

function toggleAll(on: string | number | boolean) {
  if (!Boolean(on)) {
    picked.value = []
    return
  }
  picked.value = [...new Set([...picked.value, ...visibleModels.value])]
}

async function submit() {
  const channel = props.channel
  if (!channel || saving.value || toAdd.value.length === 0) return
  saving.value = true
  let saved = false
  try {
    const updated = await addChannelModels(
      channel.id,
      toAdd.value.map((model) => ({ model })),
    )
    toast.success(`已添加 ${toAdd.value.length} 个模型`)
    emit('saved', updated)
    saved = true
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
  if (saved) close()
}

function close() {
  if (saving.value) return
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="添加模型"
    :width="600"
    :busy="saving"
    @cancel="close"
  >
    <p v-if="channel" class="channel-line">
      {{ channel.name || channel.base_url }} · 已添加 {{ channel.models.length }} 个模型
    </p>

    <UiAlert v-if="error" type="error" title="读取上游模型失败" role="alert">
      {{ error }}
      <template #action>
        <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div v-if="!loading && !error && models.length > 0" class="toolbar">
      <UiInput v-model="filter" placeholder="筛选模型名" allow-clear aria-label="筛选模型名" />
      <UiCheckbox
        :model-value="allPicked"
        :disabled="visibleModels.length === 0"
        @update:model-value="(v) => toggleAll(Boolean(v))"
      >
        全选当前列表（{{ visibleModels.length }}）
      </UiCheckbox>
    </div>

    <UiSkeleton v-if="loading" :animation="true" :rows="3" />
    <div v-else-if="error" class="empty">
      <p class="hint">上游模型列表没有读到；请重试，或在下面手动填写模型名。</p>
    </div>
    <div v-else-if="models.length === 0" class="empty">
      <UiEmpty description="上游没有返回模型；可以重新读取，或在下面手动填写模型名。" />
      <UiButton size="small" :loading="loading" @click="load">重新读取上游模型</UiButton>
    </div>
    <div v-else-if="available.length === 0" class="empty">
      <UiEmpty description="上游返回的模型都已添加；也可以手动填写模型名。" />
    </div>
    <div v-else class="model-list">
      <UiCheckbox
        v-for="name in visibleModels"
        :key="name"
        :model-value="picked.includes(name)"
        @update:model-value="(v) => toggle(name, Boolean(v))"
      >
        <span class="mono">{{ name }}</span>
      </UiCheckbox>
      <p v-if="visibleModels.length === 0" class="hint">没有匹配的模型名。</p>
    </div>

    <div class="manual">
      <UiInput
        v-model="manual"
        aria-label="手动添加模型名"
        placeholder="手动添加：模型名，多个用逗号或换行分隔"
        allow-clear
      />
      <p class="hint">适用于不实现 /v1/models 的网关，或列表里没有的模型名。</p>
    </div>

    <template #footer>
      <div class="actions">
        <span class="hint">将添加 {{ toAdd.length }} 个模型</span>
        <div class="actions-right">
          <UiButton :disabled="saving" @click="close">取消</UiButton>
          <UiButton
            type="primary"
            :loading="saving"
            :disabled="toAdd.length === 0"
            @click="submit"
          >
            添加
          </UiButton>
        </div>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.channel-line {
  margin: 0 0 var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.model-list {
  display: flex;
  max-height: var(--size-260);
  flex-direction: column;
  gap: var(--sp-8);
  overflow: auto;
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.manual {
  margin-top: var(--sp-16);
}

.empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-16) 0;
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.actions-right {
  display: flex;
  gap: var(--sp-8);
}
</style>
