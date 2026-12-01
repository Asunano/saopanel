<script setup lang="ts">
// Desktop history column. A thin wrapper so the page does not carry layout
// details for a list it only routes events to.

import HistoryList from './HistoryList.vue'
import type { ConversationSummary } from '../../../api/ai'

defineProps<{
  conversations: ConversationSummary[]
  activeId?: string
  loading?: boolean
  error?: string
}>()

const emit = defineEmits<{
  select: [id: string]
  remove: [id: string]
  'new-chat': []
}>()
</script>

<template>
  <aside class="history-pane" aria-label="历史对话">
    <HistoryList
      :conversations="conversations"
      :active-id="activeId"
      :loading="loading"
      :error="error"
      @select="emit('select', $event)"
      @remove="emit('remove', $event)"
      @new-chat="emit('new-chat')"
    />
  </aside>
</template>

<style scoped>
.history-pane {
  display: flex;
  flex: 0 0 240px;
  width: 240px;
  min-height: 0;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
  background: var(--color-bg-1);
}

@media (max-width: 1024px) {
  .history-pane {
    display: none;
  }
}
</style>
