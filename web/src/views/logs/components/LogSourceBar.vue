<script setup lang="ts">
import { computed } from 'vue'
import type { LogSource } from '../../../api/logs'
import {
  Toolbar,
  UiButton,
  UiInput,
  UiSelect,
  UiTag,
  statusColor,
  type StatusTone,
} from '../../../components/ui'
import { kindLabel, sourceLabel, streamLabel } from '../format'
import type { TailState } from '../useLogTail'

const props = withDefaults(
  defineProps<{
    sources: LogSource[]
    modelValue: string
    loading?: boolean
    filter?: string
    tailState?: TailState
  }>(),
  { loading: false, filter: '', tailState: 'idle' },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'update:filter', value: string): void
  (e: 'refresh'): void
  (e: 'toggle-pause'): void
  (e: 'reconnect'): void
}>()

const options = computed(() =>
  props.sources.map((source) => ({ label: sourceLabel(source), value: source.id })),
)
const current = computed(
  () => props.sources.find((source) => source.id === props.modelValue) ?? null,
)
const stateText = computed(() => {
  if (props.tailState === 'live') return '实时'
  if (props.tailState === 'paused') return '已暂停'
  if (props.tailState === 'error') return '已断线'
  if (props.tailState === 'connecting') return '连接中'
  return '未连接'
})
const stateTone = computed<StatusTone>(() => {
  if (props.tailState === 'live') return 'success'
  if (props.tailState === 'error') return 'danger'
  if (props.tailState === 'paused') return 'warning'
  return 'neutral'
})

function onChange(value: unknown) {
  emit('update:modelValue', String(value ?? ''))
}

function onFilter(value: string) {
  emit('update:filter', value)
}
</script>

<template>
  <Toolbar aria-label="日志源与尾部工具">
    <template #start>
      <div class="source-select" role="group" aria-label="日志源">
        <span class="source-label hint">日志源</span>
        <UiSelect
          :model-value="modelValue"
          class="source-picker"
          :options="options"
          :disabled="loading || !options.length"
          placeholder="选择日志源"
          @change="onChange"
        />
      </div>
      <UiButton size="small" :loading="loading" @click="emit('refresh')">刷新源</UiButton>
    </template>
    <template #context>
      <UiTag size="small" :color="statusColor(stateTone)">{{ stateText }}</UiTag>
      <template v-if="current">
        <UiTag size="small" color="gray">
          {{ `${kindLabel(current.kind)}${current.stream ? ` · ${streamLabel(current.stream)}` : ''}` }}
        </UiTag>
        <span v-if="current.site_id" class="hint">站点 {{ current.site_id }}</span>
        <code class="detail hint mono" :title="current.path || current.unit">
          {{ current.path || current.unit }}
        </code>
      </template>
    </template>
    <template #end>
      <UiInput
        :model-value="filter"
        class="tail-filter"
        placeholder="过滤尾部"
        allow-clear
        @update:model-value="onFilter"
      />
      <UiButton
        size="small"
        :disabled="tailState === 'idle' || tailState === 'connecting'"
        @click="emit('toggle-pause')"
      >
        {{ tailState === 'paused' ? '继续' : '暂停' }}
      </UiButton>
      <UiButton
        size="small"
        :disabled="tailState === 'idle' || tailState === 'connecting'"
        @click="emit('reconnect')"
      >
        重连
      </UiButton>
    </template>
  </Toolbar>
</template>

<style scoped>
.source-select {
  display: flex;
  width: var(--size-300);
  max-width: 100%;
  align-items: center;
  gap: var(--sp-8);
}

.source-label {
  flex: 0 0 auto;
  white-space: nowrap;
}

.tail-filter {
  width: var(--size-140);
}

.source-picker {
  min-width: 0;
  flex: 1;
}

.detail {
  max-width: var(--size-260);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 900px) {
  .source-select {
    width: auto;
    flex: 1 1 var(--size-220);
  }

  .tail-filter {
    width: auto;
    min-width: var(--size-140);
    flex: 1 1 var(--size-140);
  }

  .detail {
    max-width: 100%;
  }
}
</style>
