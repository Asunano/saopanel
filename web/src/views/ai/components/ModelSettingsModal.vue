<script setup lang="ts">
// Model knobs that the OpenAI-compatible request can carry. They are saved on
// the provider, so they survive reloads and apply to the next model call.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  toast,
} from '../../../components/ui'
import { AiRequestError, saveProvider, type Provider } from '../../../api/ai'

const props = defineProps<{
  visible: boolean
  provider: Provider | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved', provider: Provider): void
}>()

const form = ref({
  thinking: 'auto' as Provider['thinking'],
  reasoning_effort: '',
  context_tokens: '0',
  max_output_tokens: '0',
})
const busy = ref(false)
const error = ref('')
const width = computed(() => (typeof window !== 'undefined' && window.innerWidth < 520 ? '92vw' : 520))

const thinkingOptions = [
  { label: '跟随模型', value: 'auto' },
  { label: '关闭', value: 'off' },
  { label: '开启', value: 'on' },
]
const effortOptions = [
  { label: '模型默认', value: '' },
  { label: '低', value: 'low' },
  { label: '中', value: 'medium' },
  { label: '高', value: 'high' },
  { label: '超级（xhigh）', value: 'xhigh' },
  { label: '极高（max）', value: 'max' },
]

const thinkingHint = computed(() => {
  switch (form.value.thinking) {
    case 'on':
      return '开启思考：请求发送 thinking.type=enabled；再按下方强度发送 reasoning_effort。'
    case 'off':
      return '关闭思考：请求发送 thinking.type=disabled，且不发送思考强度。'
    default:
      return '跟随模型：不发送开关，使用服务商默认。DeepSeek 默认开启。'
  }
})

function text(n: number): string {
  return String(n ?? 0)
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible || !props.provider) return
    error.value = ''
    busy.value = false
    form.value = {
      thinking: props.provider.thinking ?? 'auto',
      reasoning_effort: props.provider.reasoning_effort ?? '',
      context_tokens: text(props.provider.context_tokens),
      max_output_tokens: text(props.provider.max_output_tokens),
    }
  },
)

function close() {
  emit('update:visible', false)
}

function failureText(e: unknown): string {
  return e instanceof AiRequestError ? e.message : e instanceof Error ? e.message : String(e)
}

async function submit() {
  const provider = props.provider
  if (!provider || busy.value) return
  const contextTokens = Number(form.value.context_tokens || 0)
  const maxOutput = Number(form.value.max_output_tokens || 0)
  if (!Number.isInteger(contextTokens) || contextTokens < 0 || contextTokens > 1_000_000) {
    error.value = '上下文预算必须是 0–1000000 的整数'
    return
  }
  if (!Number.isInteger(maxOutput) || maxOutput < 0 || maxOutput > 384_000) {
    error.value = '输出上限必须是 0–384000 的整数'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const saved = await saveProvider({
      id: provider.id,
      kind: provider.kind,
      base_url: provider.base_url,
      model: provider.model,
      enabled: provider.enabled,
      thinking: form.value.thinking,
      reasoning_effort: form.value.reasoning_effort,
      context_tokens: contextTokens,
      max_output_tokens: maxOutput,
    })
    toast.success('模型参数已保存')
    emit('saved', saved)
    close()
  } catch (e) {
    error.value = failureText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="模型参数"
    :width="width"
    :footer="false"
    :mask-closable="false"
    @cancel="close"
  >
    <p v-if="provider" class="model-line">{{ provider.model }}</p>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiForm :model="form" layout="vertical">
      <UiFormItem label="思考模式">
        <div class="field">
          <UiSelect v-model="form.thinking" :options="thinkingOptions" />
          <p class="hint">{{ thinkingHint }}</p>
        </div>
      </UiFormItem>
      <UiFormItem label="思考强度">
        <div class="field">
          <UiSelect
            v-model="form.reasoning_effort"
            :options="effortOptions"
            :disabled="form.thinking === 'off'"
          />
          <p class="hint">对应 reasoning_effort；部分服务商使用 xhigh 表示超级档，另一些使用 max 表示最高档。关闭思考时不会发送。</p>
        </div>
      </UiFormItem>
      <UiFormItem label="上下文预算（tokens）">
        <div class="field">
          <UiInput v-model="form.context_tokens" type="number" min="0" max="1000000" />
          <p class="hint">0 使用面板默认（约 128k tokens）；只影响发给模型的对话历史，不改变模型窗口。</p>
        </div>
      </UiFormItem>
      <UiFormItem label="最大输出（tokens）">
        <div class="field">
          <UiInput v-model="form.max_output_tokens" type="number" min="0" max="384000" />
          <p class="hint">0 不限制，由服务商默认决定；对应 max_tokens。</p>
        </div>
      </UiFormItem>
    </UiForm>
    <p class="hint">保存后下一轮对话生效；正在回答的这一轮不会被中断。</p>
    <div class="actions">
      <UiButton @click="close">取消</UiButton>
      <UiButton type="primary" :loading="busy" @click="submit">保存参数</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.model-line {
  margin: 0 0 var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  word-break: break-all;
}

.field {
  display: flex;
  flex-direction: column;
  width: 100%;
  min-width: 0;
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
}
</style>
