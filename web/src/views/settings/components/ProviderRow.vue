<script setup lang="ts">
// One model row: what it is, where it points, whether it is the one the
// assistant uses, and the three actions the page offers. The base URL is the
// only long field, so it truncates instead of wrapping the layout.

import { computed } from 'vue'
import { UiButton, UiPopconfirm, UiSwitch, UiTag } from '../../../components/ui'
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

// The client only speaks the OpenAI-compatible API. An old anthropic row may
// stay in the table, but it cannot be enabled or given a new key; only delete.
// The same applies to a row whose stored URL fails the server's /v1 rule.
const supported = computed(() => props.provider.kind === 'openai' || props.provider.kind === 'ollama')
const urlValid = computed(() => props.provider.base_url_valid !== false)
const usable = computed(() => supported.value && urlValid.value)

const paramsLabel = computed(() => {
  const thinking = props.provider.thinking === 'on'
    ? '思考开'
    : props.provider.thinking === 'off' ? '思考关' : '思考默认'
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
</script>

<template>
  <div class="provider-row">
    <div class="main">
      <div class="line">
        <UiTag size="small">{{ kindLabel }}</UiTag>
        <span class="model">{{ provider.model }}</span>
        <UiTag v-if="active" color="arcoblue" size="small">当前使用</UiTag>
        <UiTag v-if="!supported" color="red" size="small">不支持，仅可删除</UiTag>
        <UiTag v-if="!urlValid" color="red" size="small">地址不合规，仅可停用/删除</UiTag>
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
        @change="onToggle"
      />
      <UiButton size="small" :disabled="busy || !usable" @click="emit('params')">参数</UiButton>
      <UiButton size="small" :disabled="busy || !usable" @click="emit('rekey')">改 Key</UiButton>
      <UiPopconfirm
        content="删除后该模型立即不可用，已保存的 Key 也会删除。"
        @ok="emit('remove')"
      >
        <UiButton size="small" status="danger" :disabled="busy">删除</UiButton>
      </UiPopconfirm>
    </div>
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
  border-radius: 8px;
  background: var(--color-bg-1);
}

.main {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
  gap: var(--sp-4);
}

.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.model {
  font-size: var(--fs-body);
  font-weight: 600;
  color: var(--color-text-1);
}

.base {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.key {
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.bad {
  font-size: var(--fs-hint);
  color: rgb(var(--danger-6));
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
