<script setup lang="ts">
// One turn. The user gets a compact bubble on the right; the assistant answers
// as prose under a small mark, because the answer is the page's content rather
// than a chat balloon. Copy lives under the answer, where a long reply is read
// to the end, and never moves the layout when the text changes.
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
  <div class="msg" :class="role">
    <span v-if="role === 'assistant'" class="avatar" aria-hidden="true">AI</span>
    <div class="body">
      <div class="bubble">
        <ChatText v-if="role === 'assistant'" :text="text" />
        <p v-else class="plain">{{ text }}</p>
      </div>
      <div v-if="role === 'assistant'" class="foot">
        <UiButton type="text" size="mini" @click="copyAll">
          {{ state || '复制' }}
        </UiButton>
      </div>
    </div>
  </div>
</template>

<style scoped>
.msg {
  display: flex;
  width: 100%;
  min-width: 0;
  gap: var(--sp-8);
}

.msg.assistant {
  align-items: flex-start;
}

.msg.user {
  justify-content: flex-end;
}

.avatar {
  display: grid;
  width: var(--control-height-sm);
  height: var(--control-height-sm);
  flex: none;
  place-items: center;
  border-radius: var(--border-radius-circle);
  background: rgba(var(--primary-6), 0.12);
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  font-weight: 700;
}

.body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.msg.assistant .body {
  flex: 1;
}

.msg.user .body {
  max-width: 78%;
  align-items: flex-end;
}

.bubble {
  min-width: 0;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  line-height: 1.7;
  word-break: break-word;
}

.msg.user .bubble {
  padding: var(--sp-8) var(--sp-12);
  border-radius: var(--border-radius-large);
  background: rgba(var(--primary-6), 0.1);
}

.plain {
  margin: 0;
  white-space: pre-wrap;
}

.foot {
  display: flex;
  gap: var(--sp-4);
  margin-top: calc(-1 * var(--sp-4));
}

@media (max-width: 720px) {
  .msg.user .body {
    max-width: 88%;
  }
}
</style>
