<script setup lang="ts">
// Add a model, or change one model's key. The "change key" mode deliberately
// submits the same kind/base_url/model triple, because the backend upserts on
// that triple: an editable Base URL or model name would create a second row
// instead of updating the one the operator clicked.

import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  UiSelect,
  UiSwitch,
  reportError, toast,
} from '../../../components/ui'
import { AiRequestError, saveProvider, testProvider, type Provider } from '../../../api/ai'
import { baseUrlHint, baseUrlOk } from '../baseUrl'

const props = defineProps<{
  visible: boolean
  mode: 'add' | 'rekey'
  provider?: Provider | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved', provider: Provider): void
}>()

const form = ref({ kind: 'openai', base_url: '', model: '', key: '', enabled: true })
const busy = ref(false)
const testing = ref(false)
const probe = ref<{ ok: boolean; text: string } | null>(null)

// The client speaks one protocol only, so these are the only two kinds the
// form offers: an OpenAI-compatible endpoint, or Ollama's compatible face.
const kindOptions = [
  { label: 'OpenAI 兼容', value: 'openai' },
  { label: 'Ollama（OpenAI 兼容接口）', value: 'ollama' },
]

const title = computed(() => (props.mode === 'rekey' ? '改 Key' : '添加模型'))

// Same rule as internal/ai/endpoint, including the raw-text checks new URL()
// would otherwise normalize away. /V1, /v1/chat/completions and a trailing "?"
// are rejected here, not on the first turn.
const baseOk = computed(() => baseUrlOk(form.value.base_url))
const baseHint = computed(() => baseUrlHint(form.value.base_url))
const canSubmit = computed(() => {
  if (props.mode === 'rekey') return form.value.key.trim().length > 0
  return Boolean(form.value.kind) && baseOk.value && form.value.model.trim().length > 0
})
const canTest = computed(() => props.mode === 'rekey' || canSubmit.value)

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    busy.value = false
    probe.value = null
    if (props.mode === 'rekey' && props.provider) {
      form.value = {
        kind: props.provider.kind,
        base_url: props.provider.base_url,
        model: props.provider.model,
        key: '',
        enabled: props.provider.enabled,
      }
    } else {
      form.value = { kind: 'openai', base_url: '', model: '', key: '', enabled: true }
    }
  },
)

function failureText(e: unknown): string {
  return e instanceof AiRequestError ? e.message : e instanceof Error ? e.message : String(e)
}

// A rekey with a fresh key tests the fresh one; a rekey with an empty field
// tests what is stored. Neither path writes ai_providers.
async function runTest() {
  if (!canTest.value || testing.value) return
  testing.value = true
  probe.value = null
  try {
    if (props.mode === 'rekey' && props.provider) {
      const key = form.value.key.trim()
      const input = key
        ? { kind: props.provider.kind, base_url: props.provider.base_url, model: props.provider.model, key }
        : { id: props.provider.id }
      const out = await testProvider(input)
      probe.value = probeText(out)
    } else {
      const out = await testProvider({
        kind: form.value.kind,
        base_url: form.value.base_url.trim(),
        model: form.value.model.trim(),
        key: form.value.key.trim() || undefined,
      })
      probe.value = probeText(out)
    }
  } catch (e) {
    probe.value = { ok: false, text: `连接失败：${failureText(e)}` }
  } finally {
    testing.value = false
  }
}

function probeText(out: { ok: boolean; latency_ms?: number; code?: string; msg?: string }) {
  if (out.ok) return { ok: true, text: `连接成功，用时 ${out.latency_ms ?? 0} ms` }
  return { ok: false, text: `连接失败：${out.code ?? 'error'} ${out.msg ?? ''}`.trim() }
}

async function submit() {
  if (!canSubmit.value) return
  busy.value = true
  try {
    let saved: Provider
    if (props.mode === 'rekey' && props.provider) {
      saved = await saveProvider({
        id: props.provider.id,
        kind: props.provider.kind,
        base_url: props.provider.base_url,
        model: props.provider.model,
        key: form.value.key.trim(),
        enabled: props.provider.enabled,
      })
      toast.success('Key 已更新')
    } else {
      saved = await saveProvider({
        kind: form.value.kind,
        base_url: form.value.base_url.trim(),
        model: form.value.model.trim(),
        key: form.value.key.trim() || undefined,
        enabled: form.value.enabled,
      })
      toast.success('已保存模型')
    }
    emit('saved', saved)
    close()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

function close() {
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="520"
    :mask-closable="false"
    @cancel="close"
  >
    <UiAlert v-if="mode === 'rekey'" type="info">
      只更新这个模型的 Key；Base URL 和模型名保持不变，不会新增条目。
    </UiAlert>

    <UiForm :model="form" layout="vertical">
      <template v-if="mode === 'add'">
        <UiFormItem label="Kind" required>
          <UiSelect v-model="form.kind" :options="kindOptions" />
        </UiFormItem>
        <UiFormItem label="Base URL" required>
          <div class="field-stack">
            <UiInput v-model="form.base_url" placeholder="https://api.openai.com/v1" />
            <p class="hint">{{ baseHint }}</p>
          </div>
        </UiFormItem>
        <UiFormItem label="模型名" required>
          <UiInput v-model="form.model" placeholder="gpt-4o-mini" />
        </UiFormItem>
      </template>
      <template v-else>
        <UiFormItem label="模型">
          <span class="readonly">{{ provider?.model }}</span>
        </UiFormItem>
        <UiFormItem label="Base URL">
          <span class="readonly">{{ provider?.base_url }}</span>
        </UiFormItem>
      </template>

      <UiFormItem label="API Key" :required="mode === 'rekey'">
        <UiInputPassword
          v-model="form.key"
          :placeholder="mode === 'rekey' ? '填入新的 Key' : 'Ollama 可留空'"
          autocomplete="off"
        />
      </UiFormItem>
      <UiFormItem v-if="mode === 'add'" label="启用">
        <UiSwitch v-model="form.enabled" />
      </UiFormItem>
    </UiForm>

    <UiAlert v-if="probe" :type="probe.ok ? 'success' : 'error'">{{ probe.text }}</UiAlert>

    <template #footer>
      <div class="actions">
        <UiButton :loading="testing" :disabled="!canTest || busy" @click="runTest">测试连接</UiButton>
        <div class="actions-right">
          <UiButton @click="close">取消</UiButton>
          <UiButton type="primary" :loading="busy" :disabled="!canSubmit" @click="submit">
            {{ mode === 'rekey' ? '更新 Key' : '保存' }}
          </UiButton>
        </div>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.readonly {
  font-size: var(--fs-body);
  color: var(--color-text-2);
  word-break: break-all;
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

.hint {
  margin: var(--sp-4) 0 0;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

/* The Arco form content row is display:flex, so the hint would otherwise sit
   beside the input and overlap it on narrow screens. Stack them explicitly. */
.field-stack {
  display: flex;
  flex-direction: column;
  flex: 1 1 100%;
  min-width: 0;
}
</style>
