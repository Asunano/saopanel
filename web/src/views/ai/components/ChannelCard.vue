<script setup lang="ts">
// One channel and the models behind it. The key is shown once per channel;
// each model row carries only its own knobs and the single "current" switch.
import { computed, ref } from 'vue'
import {
  UiButton,
  UiCard,
  UiSwitch,
  UiTag,
  UiTypedConfirm,
} from '../../../components/ui'
import type { AiChannel, AiModel } from '../../../api/ai'

const props = defineProps<{
  channel: AiChannel
  activeId: string
  busy: boolean
}>()

const emit = defineEmits<{
  (e: 'add-models'): void
  (e: 'edit'): void
  (e: 'remove'): void
  (e: 'params', model: AiModel): void
  (e: 'toggle', model: AiModel, enabled: boolean): void
  (e: 'remove-model', model: AiModel): void
}>()

const removeChannel = ref(false)
const removeModel = ref<AiModel | null>(null)

const kindLabel = computed(() =>
  props.channel.kind === 'ollama' ? 'Ollama' : 'OpenAI 兼容',
)
const host = computed(() => {
  try {
    return new URL(props.channel.base_url).host
  } catch {
    return props.channel.base_url
  }
})
const title = computed(() => props.channel.name || host.value)
const canUse = computed(
  () => props.channel.base_url_valid && (props.channel.kind === 'openai' || props.channel.kind === 'ollama'),
)

function paramsLabel(model: AiModel): string {
  const thinking =
    model.thinking === 'on' ? '思考开' : model.thinking === 'off' ? '思考关' : '思考默认'
  const efforts: Record<string, string> = {
    low: '低', medium: '中', high: '高', xhigh: '超级', max: '极高',
  }
  const effort = efforts[model.reasoning_effort] ?? ''
  const context = model.context_tokens
    ? `${Math.round(model.context_tokens / 1024)}k`
    : '默认'
  const output = model.max_output_tokens || '默认'
  return `${thinking}${effort ? ` · ${effort}` : ''} · 上下文 ${context} · 输出 ${output}`
}

function confirmRemoveChannel() {
  removeChannel.value = false
  emit('remove')
}

function confirmRemoveModel() {
  const model = removeModel.value
  removeModel.value = null
  if (model) emit('remove-model', model)
}
</script>

<template>
  <!-- A channel is nested inside the model section's card, so it keeps Arco's
       bordered card: the hairline is what separates two bg-2 surfaces. -->
  <UiCard class="channel" flush>
    <div class="channel-body">
      <header class="head">
        <div class="identity">
          <div class="line">
            <span class="name">{{ title }}</span>
            <UiTag size="small" color="gray">{{ kindLabel }}</UiTag>
            <UiTag v-if="!channel.base_url_valid" size="small" color="red">地址不合规</UiTag>
            <UiTag v-else-if="channel.models.length === 0" size="small" color="orange">还没有模型</UiTag>
          </div>
          <div class="meta">
            <span class="mono">{{ channel.base_url }}</span>
            <span>Key {{ channel.key || '（无 Key）' }}</span>
          </div>
        </div>
        <div class="head-actions">
          <UiButton size="small" :disabled="busy || !canUse" @click="emit('add-models')">
            获取模型
          </UiButton>
          <UiButton size="small" :disabled="busy" @click="emit('edit')">编辑</UiButton>
          <UiButton size="small" status="danger" :disabled="busy" @click="removeChannel = true">
            删除
          </UiButton>
        </div>
      </header>

      <div v-if="channel.models.length === 0" class="empty">
        <span class="hint">还没有模型。点“获取模型”从上游列表多选，或手动填写模型名。</span>
      </div>

      <ul v-else class="models">
        <li v-for="model in channel.models" :key="model.id" class="model-row">
          <div class="model-main">
            <div class="line">
              <span class="model-name mono">{{ model.model }}</span>
              <span v-if="model.display_name" class="display">{{ model.display_name }}</span>
              <UiTag v-if="model.id === activeId" size="small" color="arcoblue">当前使用</UiTag>
            </div>
            <div class="hint">{{ paramsLabel(model) }}</div>
          </div>
          <div class="model-actions">
            <UiSwitch
              :model-value="model.enabled"
              :disabled="busy"
              size="small"
              :aria-label="`启用 ${model.model}`"
              @change="emit('toggle', model, Boolean($event))"
            />
            <UiButton size="mini" :disabled="busy" @click="emit('params', model)">参数</UiButton>
            <UiButton size="mini" status="danger" :disabled="busy" @click="removeModel = model">
              删除
            </UiButton>
          </div>
        </li>
      </ul>

      <UiTypedConfirm
        v-model:visible="removeChannel"
        title="删除渠道"
        :expected="title"
        :description="`删除渠道会同时删除它下面的 ${channel.models.length} 个模型；Key 也会一起删除，且不可恢复。`"
        confirm-label="删除渠道"
        danger
        :busy="busy"
        @confirm="confirmRemoveChannel"
      />
      <UiTypedConfirm
        :visible="!!removeModel"
        title="删除模型"
        :expected="removeModel?.model || ''"
        :description="`删除 ${removeModel?.model || ''} 后该模型立即不可用；渠道和 Key 保留。`"
        confirm-label="删除模型"
        danger
        :busy="busy"
        @confirm="confirmRemoveModel"
        @cancel="removeModel = null"
      />
    </div>
  </UiCard>
</template>

<style scoped>
.channel {
  min-width: 0;
}

.channel-body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-12);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.identity {
  display: flex;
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

.name {
  font-size: var(--fs-body);
  font-weight: 600;
  color: var(--color-text-1);
}

.meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.head-actions,
.model-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.models {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.model-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.model-main {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.model-name {
  font-size: var(--fs-body);
  color: var(--color-text-1);
}

.display {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.empty {
  padding: var(--sp-12);
  border: 1px dashed var(--color-border-2);
  border-radius: var(--border-radius-medium);
  text-align: center;
}

@media (max-width: 720px) {
  .head-actions,
  .model-actions {
    width: 100%;
  }
}
</style>
