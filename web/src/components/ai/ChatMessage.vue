<script setup lang="ts">
// One bubble. Roles differ by alignment and label only; there is no bespoke
// theme here, which is what keeps a chat page looking like the rest of the panel.

import { ref } from 'vue'
import { UiButton } from '../ui'
import ChatText from './ChatText.vue'
import { copyText } from './copy'

const props = defineProps<{ role: 'user' | 'assistant'; text: string }>()

const state = ref<'' | '已复制' | '复制失败'>('')

async function copyAll() {
  state.value = (await copyText(props.text)) ? '已复制' : '复制失败'
  setTimeout(() => {
    state.value = ''
  }, 1500)
}
</script>

<template>
  <div class="bubble" :class="role">
    <span class="who">{{ role === 'user' ? '你' : 'AI' }}</span>
    <div class="text">
      <ChatText v-if="role === 'assistant'" :text="text" />
      <p v-else class="plain">{{ text }}</p>
    </div>
    <div v-if="role === 'assistant'" class="foot">
      <UiButton type="text" size="mini" @click="copyAll">
        {{ state || '复制全文' }}
      </UiButton>
    </div>
  </div>
</template>

<style scoped>
.bubble {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  max-width: 72%;
  min-width: 0;
}

.bubble.user {
  align-self: flex-end;
  align-items: flex-end;
}

.bubble.assistant {
  align-self: flex-start;
  width: 100%;
  max-width: 100%;
}

/* The final answer is the transcript's content, not a grey chat blob. User
   messages keep the bubble; assistant prose reads like the panel itself. */
.bubble.assistant .text {
  width: 100%;
  min-width: 0;
  padding: 0;
  background: transparent;
}

.who {
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.text {
  min-width: 0;
  padding: var(--sp-8) var(--sp-12);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-2);
  color: var(--color-text-1);
  font-size: var(--fs-body);
  word-break: break-word;
}

.plain {
  margin: 0;
  line-height: 1.6;
  white-space: pre-wrap;
}

.foot {
  display: flex;
  gap: var(--sp-4);
}

@media (max-width: 720px) {
  .bubble {
    max-width: 100%;
  }
}
</style>
