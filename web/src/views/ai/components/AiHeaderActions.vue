<script setup lang="ts">
// Header actions for the assistant. The model label, the phone-only history
// entry and the new-chat guard are one row; the page does not need to spell
// them out again.

import { UiButton, UiPopconfirm } from '../../../components/ui'

defineProps<{
  model: string
  hasItems: boolean
  busy: boolean
}>()

const emit = defineEmits<{
  history: []
  settings: []
  'new-chat': []
}>()
</script>

<template>
  <div class="header-actions">
    <span v-if="model" class="model" :title="model">当前模型：{{ model }}</span>
    <UiButton
      class="history-mobile-btn"
      size="small"
      aria-label="打开历史对话"
      @click="emit('history')"
    >
      历史
    </UiButton>
    <UiButton
      class="settings-btn"
      size="small"
      aria-label="编辑模型参数"
      :disabled="!model"
      @click="emit('settings')"
    >
      参数
    </UiButton>
    <UiPopconfirm
      v-if="hasItems"
      content="清空当前对话，开始新会话？"
      @ok="emit('new-chat')"
    >
      <UiButton size="small" :disabled="busy">新对话</UiButton>
    </UiPopconfirm>
    <UiButton v-else size="small" :disabled="busy" @click="emit('new-chat')">新对话</UiButton>
  </div>
</template>

<style scoped>
.header-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  width: 100%;
}

.model {
  flex: 1 1 120px;
  min-width: 0;
  overflow: hidden;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.history-mobile-btn {
  display: none;
}

@media (max-width: 900px) {
  .history-mobile-btn {
    display: inline-flex;
  }
}
</style>
