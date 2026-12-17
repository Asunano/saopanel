<script setup lang="ts">
// Redis DB strip: the shared UiPageTabs (UiTabs + UiTabPane under the hood)
// owns the tablist roles, roving tabindex, arrow/Home/End keys and Arco's
// overflow scrolling. Only the DB index/badge mapping is local.
import { computed } from 'vue'
import { UiPageTabs } from '../../../../components/ui'

const props = defineProps<{
  tabs: { index: number; keys: number }[]
  modelValue: number
}>()
const emit = defineEmits<{ (e: 'update:modelValue', index: number): void }>()

const items = computed(() =>
  props.tabs.map((db) => ({
    key: String(db.index),
    title: `DB${db.index}`,
    badge: db.keys,
    tone: 'neutral' as const,
  })),
)
const activeKey = computed(() => String(props.modelValue))

function select(key: string | number) {
  const index = Number(key)
  if (!Number.isInteger(index) || index === props.modelValue) return
  emit('update:modelValue', index)
}
</script>

<template>
  <UiPageTabs
    class="db-tabs"
    :items="items"
    :active-key="activeKey"
    aria-label="Redis 数据库"
    :panels="false"
    size="small"
    @update:active-key="select"
  />
</template>

<style scoped>
.db-tabs {
  width: 100%;
  min-width: 0;
  max-width: 100%;
}
</style>
