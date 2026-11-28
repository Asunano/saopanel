<script setup lang="ts">
// Mobile history sheet. The same HistoryList as the desktop column, inside
// the modal that the header's "历史" button opens.

import { UiModal } from '../../../components/ui'
import HistoryList from './HistoryList.vue'
import type { ConversationSummary } from '../../../api/ai'

defineProps<{
  visible: boolean
  width: number | string
  conversations: ConversationSummary[]
  activeId?: string
  loading?: boolean
  error?: string
}>()

const emit = defineEmits<{
  close: []
  select: [id: string]
  remove: [id: string]
  'new-chat': []
}>()
</script>

<template>
  <UiModal
    :visible="visible"
    title="历史对话"
    :footer="false"
    :width="width"
    @cancel="emit('close')"
  >
    <div class="history-modal-body">
      <HistoryList
        :conversations="conversations"
        :active-id="activeId"
        :loading="loading"
        :error="error"
        compact-header
        @select="emit('select', $event)"
        @remove="emit('remove', $event)"
        @new-chat="emit('new-chat')"
      />
    </div>
  </UiModal>
</template>

<style scoped>
.history-modal-body {
  display: flex;
  height: 60vh;
  min-height: 0;
}
</style>
