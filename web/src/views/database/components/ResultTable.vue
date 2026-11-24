<script setup lang="ts">
import { computed } from 'vue'
import { UiEmpty, UiTable, UiTag } from '../../../components/ui'
import type { DatabaseResult } from '../../../api/database'

const props = defineProps<{ result: DatabaseResult }>()

const columns = computed(() =>
  props.result.columns.map((name) => ({
    title: name,
    dataIndex: name,
  })),
)

function cell(value: unknown): string {
  if (value === null || value === undefined) return 'NULL'
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}
</script>

<template>
  <div class="result">
    <div class="meta">
      <UiTag size="small">{{ result.returned_rows }} 行</UiTag>
      <UiTag size="small">{{ result.returned_bytes }} 字节</UiTag>
      <UiTag size="small">{{ result.duration_ms }} ms</UiTag>
      <UiTag v-if="result.truncated" size="small" color="orange">已截断</UiTag>
      <UiTag
        v-for="col in result.redacted_columns ?? []"
        :key="col"
        size="small"
        color="gray"
      >
        脱敏：{{ col }}
      </UiTag>
    </div>

    <UiTable
      v-if="result.columns.length"
      :columns="columns"
      :data="result.rows"
      :pagination="false"
      row-key="id"
      size="small"
      :scroll="{ x: 'max-content' }"
    >
      <template v-for="col in result.columns" :key="col" #[col]="{ record }">
        <span class="cell">{{ cell(record[col]) }}</span>
      </template>
    </UiTable>
    <UiEmpty v-else description="没有返回列" />
  </div>
</template>

<style scoped>
.result {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.cell {
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
