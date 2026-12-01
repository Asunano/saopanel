<script setup lang="ts">
// Source picker plus the metadata an operator needs to tell two logs apart.
import { computed } from 'vue'
import type { LogSource } from '../../../api/logs'
import { UiButton, UiCard, UiSelect, UiTag } from '../../../components/ui'
import { kindLabel, sourceLabel, streamLabel } from '../format'

const props = defineProps<{
  sources: LogSource[]
  modelValue: string
  loading?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'refresh'): void
}>()

const options = computed(() =>
  props.sources.map((source) => ({ label: sourceLabel(source), value: source.id })),
)
const current = computed(
  () => props.sources.find((source) => source.id === props.modelValue) ?? null,
)

function onChange(value: unknown) {
  emit('update:modelValue', String(value ?? ''))
}
</script>

<template>
  <UiCard :bordered="false">
    <div class="source-bar">
      <div class="field">
        <span class="hint">日志源</span>
        <div class="source-select">
          <UiSelect
            :model-value="modelValue"
            :options="options"
            :disabled="loading || !options.length"
            @change="onChange"
          />
        </div>
      </div>
      <UiButton size="small" :loading="loading" @click="emit('refresh')">刷新列表</UiButton>
      <template v-if="current">
        <UiTag size="small" color="gray">{{ kindLabel(current.kind) }}</UiTag>
        <UiTag v-if="current.stream" size="small" color="gray">
          {{ streamLabel(current.stream) }}
        </UiTag>
        <span v-if="current.site_id" class="hint">站点 {{ current.site_id }}</span>
        <code v-if="current.path || current.unit" class="detail">
          {{ current.path || current.unit }}
        </code>
      </template>
    </div>
  </UiCard>
</template>

<style scoped>
.source-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.source-select {
  width: 280px;
  max-width: 100%;
}

.detail {
  color: var(--color-text-3);
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
