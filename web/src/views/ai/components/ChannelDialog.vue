<script setup lang="ts">
// Add or edit a channel: one endpoint and one key. Models are added on the
// channel card afterwards, either from the upstream list or by hand.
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
  reportError,
  toast,
} from '../../../components/ui'
import {
  AiRequestError,
  fetchChannelModels,
  saveChannel,
  type AiChannel,
} from '../../../api/ai'
import { baseUrlHint, baseUrlOk } from './baseUrl'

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

const title = computed(() => (props.channel ? '编辑渠道' : '添加模型提供商'))
const baseOk = computed(() => baseUrlOk(form.value.base_url))
const baseHint = computed(() => baseUrlHint(form.value.base_url))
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
    form.value = channel
      ? { name: channel.name, kind: channel.kind, base_url: channel.base_url, key: '' }
      : { name: '', kind: 'openai', base_url: '', key: '' }
  },
)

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
          base_url: form.value.base_url.trim(),
          key: form.value.key.trim() || undefined,
        })
      : await fetchChannelModels({ id: props.channel?.id })
    probe.value = models.length
      ? { ok: true, text: `连接成功：上游返回 ${models.length} 个模型` }
      : { ok: false, text: '连接成功，但上游没有返回模型；可以手动添加模型名' }
  } catch (e) {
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
      base_url: form.value.base_url.trim(),
      key: form.value.key.trim() || undefined,
    })
    toast.success(props.channel ? '渠道已更新' : '渠道已添加')
    emit('saved', channel)
    saved = true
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
        <UiInput v-model="form.name" placeholder="例如 DeepSeek / 内网网关" maxlength="64" />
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
</style>
