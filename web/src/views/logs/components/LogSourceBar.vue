<script setup lang="ts">
import { computed } from 'vue'
import type { LogSource } from '../../../api/logs'
import { StatusTag, Toolbar, UiButton, UiInput, UiSelect, type StatusTone } from '../../../components/ui'
import { kindLabel, sourceLabel, streamLabel } from '../format'
import type { TailState } from '../useLogTail'

const props = withDefaults(
  defineProps<{
    sources: LogSource[]
    modelValue: string
    loading?: boolean
    filter?: string
    tailState?: TailState
    following?: boolean
  }>(),
  { loading: false, filter: '', tailState: 'idle', following: true },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'update:filter', value: string): void
  (e: 'refresh'): void
  (e: 'toggle-pause'): void
  (e: 'toggle-follow'): void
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
      <div class="source-select">
        <span class="source-label">日志源</span>
        <UiSelect
          :model-value="modelValue"
          class="source-picker"
          :options="options"
          :disabled="loading || !options.length"
          placeholder="选择日志源"
          aria-label="日志源"
          @change="onChange"
        />
      </div>
      <UiButton size="small" :loading="loading" @click="emit('refresh')">刷新源</UiButton>
    </template>
    <template #context>
      <StatusTag :tone="stateTone" :text="stateText" dot />
      <template v-if="current">
        <StatusTag tone="neutral" :text="kindLabel(current.kind)" />
        <StatusTag v-if="current.stream" tone="neutral" :text="streamLabel(current.stream)" />
        <span v-if="current.site_id" class="hint">站点 {{ current.site_id }}</span>
        <code class="detail" :title="current.path || current.unit">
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
        :aria-pressed="following"
        :class="{ active: following }"
        @click="emit('toggle-follow')"
      >
        {{ following ? '取消跟随' : '跟随尾部' }}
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
  width: 320px;
  max-width: 100%;
  align-items: center;
  gap: var(--sp-8);
}

.source-label {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

.tail-filter {
  width: 160px;
}

.source-picker,
.tail-filter {
  background: var(--color-bg-2);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
}

.source-picker {
  min-width: 0;
  flex: 1;
}

.detail {
  max-width: 260px;
  overflow: hidden;
  color: var(--color-text-3);
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.active {
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 900px) {
  .source-select,
  .tail-filter {
    width: 100%;
  }

  .detail {
    max-width: 100%;
  }
}
</style>
