<script setup lang="ts">
// A slim row above the transcript. The model and its parameters moved into the
// composer (where they apply to the next message); what remains here is the
// execution target and navigation: history, new chat, and a small overflow menu.
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { StatusTag, UiButton } from '../../../components/ui'

defineProps<{
  node: string
  busy: boolean
}>()

const emit = defineEmits<{
  (e: 'history'): void
  (e: 'context'): void
  (e: 'new-chat'): void
  (e: 'manage-models'): void
}>()

const moreOpen = ref(false)
const root = ref<HTMLElement | null>(null)

function toggleMore() {
  moreOpen.value = !moreOpen.value
}

function onDocumentClick(event: MouseEvent) {
  if (!root.value?.contains(event.target as Node)) moreOpen.value = false
}

function onKey(event: KeyboardEvent) {
  if (event.key === 'Escape') moreOpen.value = false
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onKey)
})
onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onKey)
})
</script>

<template>
  <header ref="root" class="chat-head">
    <div class="left">
      <span class="node-chip" :title="`工具执行节点：${node}`">
        <span class="node-label">节点</span>{{ node }}
      </span>
      <StatusTag v-if="busy" tone="info" text="回答中" dot />
    </div>
    <div class="right">
      <UiButton class="history-btn" size="small" @click="emit('history')">历史</UiButton>
      <UiButton size="small" type="primary" :disabled="busy" @click="emit('new-chat')">
        新对话
      </UiButton>
      <div class="more-wrap">
        <button
          type="button"
          class="more"
          aria-label="更多操作"
          :aria-expanded="moreOpen"
          @click="toggleMore"
        >
          ⋯
        </button>
        <div v-if="moreOpen" class="more-menu">
          <button type="button" class="menu-item" @click="emit('history'); moreOpen = false">
            历史对话
          </button>
          <button type="button" class="menu-item" @click="emit('context'); moreOpen = false">
            对话上下文
          </button>
          <button
            type="button"
            class="menu-item"
            @click="emit('manage-models'); moreOpen = false"
          >
            模型与渠道设置
          </button>
        </div>
      </div>
    </div>
  </header>
</template>

<style scoped src="./ChatHeader.css"></style>
