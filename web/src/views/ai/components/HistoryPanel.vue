<script setup lang="ts">
// Desktop history rail. A thin wrapper so the page does not carry layout
// details for a list it only routes events to. The rail's surface is Arco's
// card; only the column width and the fill chain are local.

import { UiCard } from '../../../components/ui'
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
  <UiCard class="history-pane" :bordered="false" flush fill>
    <aside class="history-pane-inner" aria-label="历史对话">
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
  </UiCard>
</template>

<style scoped>
/* Only the column's geometry is local: the card root is the surface, and the
   inner aside carries the fill chain the history list scrolls in. */
.history-pane {
  display: flex;
  flex: 0 0 var(--size-260);
  width: var(--size-260);
  min-height: 0;
  flex-direction: column;
}

.history-pane-inner {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  padding: var(--sp-12);
}
</style>
