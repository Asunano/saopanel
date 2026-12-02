<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  RowActions,
  StatusTag,
  UiSwitch,
  UiTypedConfirm,
  type RowActionItem,
} from '../../../components/ui'
import type { Provider } from '../../../api/ai'

const props = defineProps<{
  provider: Provider
  active: boolean
  busy: boolean
}>()

const emit = defineEmits<{
  (e: 'toggle', enabled: boolean): void
  (e: 'params'): void
  (e: 'rekey'): void
  (e: 'remove'): void
}>()

const removeConfirm = ref(false)
const kindLabel = computed(() => {
  switch (props.provider.kind) {
    case 'openai':
      return 'OpenAI 兼容'
    case 'anthropic':
      return 'Anthropic'
    case 'ollama':
      return 'Ollama'
    default:
      return props.provider.kind
  }
})

const supported = computed(
  () => props.provider.kind === 'openai' || props.provider.kind === 'ollama',
)
const urlValid = computed(() => props.provider.base_url_valid !== false)
const usable = computed(() => supported.value && urlValid.value)
const expected = computed(() => props.provider.model || props.provider.id)
const actions = computed<RowActionItem[]>(() => [
  { key: 'params', label: '参数', disabled: props.busy || !usable.value },
  { key: 'rekey', label: '改 Key', disabled: props.busy || !usable.value },
  {
    key: 'remove',
    label: '删除',
    danger: true,
    disabled: props.busy,
    dividerBefore: true,
  },
])
const paramsLabel = computed(() => {
  const thinking =
    props.provider.thinking === 'on'
      ? '思考开'
      : props.provider.thinking === 'off'
        ? '思考关'
        : '思考默认'
  const effortLabels: Record<string, string> = {
    low: '低',
    medium: '中',
    high: '高',
    xhigh: '超级',
    max: '极高',
  }
  const effort = effortLabels[props.provider.reasoning_effort] ?? ''
  const context = props.provider.context_tokens
    ? `${Math.round(props.provider.context_tokens / 1024)}k`
    : '默认'
  const output = props.provider.max_output_tokens || '默认'
  return `${thinking}${effort ? ` · ${effort}` : ''} · 上下文 ${context} · 输出 ${output}`
})

function onToggle(value: string | number | boolean) {
  emit('toggle', Boolean(value))
}

function onAction(key: string) {
  if (key === 'params') emit('params')
  else if (key === 'rekey') emit('rekey')
  else if (key === 'remove') removeConfirm.value = true
}

function remove() {
  removeConfirm.value = false
  emit('remove')
}
</script>

<template>
  <div class="provider-row">
    <div class="main">
      <div class="line">
        <StatusTag tone="neutral" :text="kindLabel" />
        <span class="model">{{ provider.model }}</span>
        <StatusTag v-if="active" tone="info" text="当前使用" dot />
        <StatusTag v-if="!supported" tone="danger" text="不支持，仅可删除" />
        <StatusTag v-if="!urlValid" tone="danger" text="地址不合规，仅可停用/删除" />
      </div>
      <div class="base" :title="provider.base_url">{{ provider.base_url }}</div>
      <div v-if="!urlValid" class="bad">该地址不带合法的 /v1；不能启用，也不能改 Key。</div>
      <div class="key">Key {{ provider.key || '（无 Key）' }}</div>
      <div class="key">{{ paramsLabel }}</div>
    </div>
    <div class="actions">
      <UiSwitch
        :model-value="provider.enabled"
        :disabled="busy || !usable"
        size="small"
        :aria-label="`启用 ${provider.model}`"
        @change="onToggle"
      />
      <RowActions :actions="actions" menu-label="模型更多操作" @action="onAction" />
    </div>

    <UiTypedConfirm
      v-model:visible="removeConfirm"
      title="删除模型"
      :expected="expected"
      :description="`删除 ${provider.model} 后该模型立即不可用，已保存的 Key 也会删除。`"
      confirm-label="删除模型"
      danger
      :busy="busy"
      @confirm="remove"
    />
  </div>
</template>

<style scoped>
.provider-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-1);
}

.main {
  display: flex;
  flex: 1;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.model {
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 600;
}

.base {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.key {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.bad {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

@media (max-width: 720px) {
  .actions {
    width: 100%;
  }
}
</style>
