<script setup lang="ts">
// Add or edit a channel: one endpoint and one key, plus the first batch of
// models. The upstream list is fetched from the same URL/key the chat call will
// use, so saving a provider does not leave the operator with an empty model
// list and a disabled save button.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCheckbox,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  UiSelect,
  reportError,
  toast,
} from '../../../components/ui'
import {
  AiRequestError,
  addChannelModels,
  fetchChannelModels,
  saveChannel,
  updateModel,
  type AiChannel,
} from '../../../api/ai'
import { baseUrlHint, baseUrlOk, normalizeBaseUrl } from './baseUrl'

const props = defineProps<{
  visible: boolean
  channel?: AiChannel | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved', channel: AiChannel): void
}>()

const form = ref({ name: '', kind: 'openai', base_url: '', key: '' })
const busy = ref(false)
const testing = ref(false)
const probe = ref<{ ok: boolean; text: string } | null>(null)
const fetched = ref<string[]>([])
const picked = ref<string[]>([])
const manualModel = ref('')

const title = computed(() => (props.channel ? '编辑渠道' : '添加模型提供商'))
const normalizedBase = computed(() => normalizeBaseUrl(form.value.base_url))
const baseOk = computed(() => baseUrlOk(normalizedBase.value))
const baseHint = computed(() => baseUrlHint(form.value.base_url))
const existingModels = computed(() => new Set((props.channel?.models ?? []).map((m) => m.model)))
const modelCandidates = computed(() => fetched.value.filter((name) => !existingModels.value.has(name)))
const manualNames = computed(() =>
  manualModel.value
    .split(/[\n,，;；]+/)
    .map((name) => name.trim())
    .filter(Boolean),
)
const toAdd = computed(() =>
  [...new Set([...picked.value, ...manualNames.value])].filter(
    (name) => name && !existingModels.value.has(name),
  ),
)
const canSubmit = computed(
  () => Boolean(form.value.kind) && baseOk.value && !busy.value,
)
const kindOptions = [
  { label: 'OpenAI 兼容', value: 'openai' },
  { label: 'Ollama（OpenAI 兼容接口）', value: 'ollama' },
]

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    busy.value = false
    testing.value = false
    probe.value = null
    const channel = props.channel
    fetched.value = []
    picked.value = []
    manualModel.value = ''
    form.value = channel
      ? { name: channel.name, kind: channel.kind, base_url: channel.base_url, key: '' }
      : { name: '', kind: 'openai', base_url: '', key: '' }
  },
)

function toggleModel(name: string, on: string | number | boolean) {
  picked.value = Boolean(on)
    ? [...new Set([...picked.value, name])]
    : picked.value.filter((item) => item !== name)
}

function failureText(e: unknown): string {
  return e instanceof AiRequestError ? e.message : e instanceof Error ? e.message : String(e)
}

// The listing endpoint is the cheapest honest connectivity test: it uses the
// same key and URL the chat call will use, and it tells the operator how many
// models this channel can offer.
async function runTest() {
  if (!baseOk.value || testing.value) return
  testing.value = true
  probe.value = null
  try {
    const draft = form.value.key.trim() !== '' || !props.channel
    const models = draft
      ? await fetchChannelModels({
          kind: form.value.kind,
          base_url: normalizedBase.value,
          key: form.value.key.trim() || undefined,
        })
      : await fetchChannelModels({ id: props.channel?.id })
    fetched.value = models
    picked.value = models.filter((name) => !existingModels.value.has(name))
    probe.value = models.length
      ? { ok: true, text: `连接成功：上游返回 ${models.length} 个模型，已勾选可添加项` }
      : { ok: false, text: '连接成功，但上游没有返回模型；可以手动添加模型名' }
  } catch (e) {
    fetched.value = []
    picked.value = []
    probe.value = { ok: false, text: `连接失败：${failureText(e)}` }
  } finally {
    testing.value = false
  }
}

async function submit() {
  if (!canSubmit.value) return
  busy.value = true
  let saved = false
  try {
    const channel = await saveChannel({
      id: props.channel?.id,
      name: form.value.name.trim(),
      kind: form.value.kind,
      base_url: normalizedBase.value,
      key: form.value.key.trim() || undefined,
    })
    saved = true
    emit('saved', channel)
    const names = toAdd.value
    if (names.length) {
      try {
        const updated = await addChannelModels(
          channel.id,
          names.map((model) => ({ model })),
        )
        if (!updated.models.some((m) => m.enabled)) {
          const first = updated.models.find((m) => names.includes(m.model))
          if (first) await updateModel(first.id, { enabled: true })
        }
        toast.success(
          `${props.channel ? '渠道已更新' : '渠道已添加'}，并添加 ${names.length} 个模型`,
        )
      } catch (e) {
        // The channel is already saved; do not make the operator repeat it.
        reportError(e)
        toast.warning('渠道已保存，但模型添加失败；可在渠道卡片里重试')
      }
    } else {
      toast.success(props.channel ? '渠道已更新' : '渠道已添加')
    }
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
  // close() refuses while busy; call it after the flag drops.
  if (saved) close()
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}
</script>

<template>
  <UiModal :visible="visible" :title="title" :width="560" :mask-closable="false" @cancel="close">
    <UiAlert v-if="channel" type="info">
      只改这个渠道的地址、名称或 Key；已添加的模型保留，Key 留空表示沿用已保存的。
    </UiAlert>

    <UiForm :model="form" layout="vertical">
      <UiFormItem label="名称" extra="只在面板里显示，留空时用地址代替。">
        <UiInput v-model="form.name" placeholder="例如 DeepSeek / 内网网关" :max-length="64" />
      </UiFormItem>
      <UiFormItem label="协议" required>
        <UiSelect v-model="form.kind" :options="kindOptions" />
      </UiFormItem>
      <UiFormItem label="API 地址" required>
        <div class="field-stack">
          <UiInput v-model="form.base_url" placeholder="https://api.deepseek.com/v1" />
          <p class="hint">{{ baseHint }}</p>
        </div>
      </UiFormItem>
      <UiFormItem label="API Key" :required="!channel">
        <UiInputPassword
          v-model="form.key"
          :placeholder="channel ? '留空沿用已保存的 Key' : 'sk-...（Ollama 可留空）'"
          autocomplete="off"
        />
      </UiFormItem>
      <!-- One label per control: the checkbox list and the manual input used to
           share one "模型" label, so neither got an accessible name. -->
      <UiFormItem
        v-if="modelCandidates.length"
        label="上游模型"
        extra="点「测试连接」获取；勾选后保存渠道时一起添加。"
      >
        <div class="model-list">
          <UiCheckbox
            v-for="name in modelCandidates"
            :key="name"
            :model-value="picked.includes(name)"
            @update:model-value="(v) => toggleModel(name, Boolean(v))"
          >
            <span class="mono">{{ name }}</span>
          </UiCheckbox>
        </div>
      </UiFormItem>

      <UiFormItem
        label="手动添加模型"
        :extra="`将添加 ${toAdd.length} 个模型；第一个模型会自动设为当前模型。`"
      >
        <UiInput v-model="manualModel" placeholder="多个用逗号或换行分隔" allow-clear />
      </UiFormItem>
    </UiForm>

    <UiAlert v-if="probe" :type="probe.ok ? 'success' : 'error'">{{ probe.text }}</UiAlert>

    <template #footer>
      <div class="actions">
        <UiButton :loading="testing" :disabled="!baseOk || busy" @click="runTest">测试连接</UiButton>
        <div class="actions-right">
          <UiButton @click="close">取消</UiButton>
          <UiButton type="primary" :loading="busy" :disabled="!canSubmit" @click="submit">
            保存
          </UiButton>
        </div>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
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

.hint {
  margin: var(--sp-4) 0 0;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.field-stack {
  display: flex;
  flex-direction: column;
  flex: 1 1 100%;
  min-width: 0;
}

.model-list {
  display: flex;
  max-height: var(--size-200);
  flex-direction: column;
  gap: var(--sp-4);
  overflow: auto;
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}
</style>
