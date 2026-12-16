<script setup lang="ts">
// One turn. The user gets a compact bubble on the right; the assistant answers
// as prose under a small mark, because the answer is the page's content rather
// than a chat balloon. Copy lives under the answer, where a long reply is read
// to the end, and never moves the layout when the text changes.
import { ref } from 'vue'
import { UiButton, UiIcon } from '../ui'
import ChatText from './ChatText.vue'
import { copyText } from './copy'
import { formatBytes, type AttachmentRef } from '../../api/aiAttachments'

const props = defineProps<{
  role: 'user' | 'assistant'
  text: string
  // P9-6: the files that travelled with a user message.
  attachments?: AttachmentRef[]
}>()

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
    <span class="avatar" :class="role" aria-hidden="true">{{ role === 'assistant' ? 'AI' : '我' }}</span>
    <div class="body">
      <div class="bubble">
        <ChatText v-if="role === 'assistant'" :text="text" />
        <template v-else>
          <ul v-if="attachments?.length" class="attachments">
            <li v-for="file in attachments" :key="file.id" class="attachment">
              <UiIcon name="file-text" :size="13" />
              <span class="attachment-name" :title="file.filename">{{ file.filename }}</span>
              <span class="attachment-size">{{ formatBytes(file.size) }}</span>
            </li>
          </ul>
          <p class="plain">{{ text }}</p>
        </template>
      </div>
      <div v-if="role === 'assistant'" class="foot">
        <UiButton class="copy" type="text" size="mini" @click="copyAll">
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
  gap: var(--sp-12);
}

.msg.assistant {
  align-items: flex-start;
}

.msg.user {
  flex-direction: row-reverse;
  align-items: flex-start;
  justify-content: flex-start;
}

.avatar {
  display: grid;
  width: var(--sp-32);
  height: var(--sp-32);
  flex: none;
  place-items: center;
  border-radius: var(--border-radius-circle);
  font-size: var(--fs-hint);
  font-weight: 600;
  line-height: 1;
}

.avatar.assistant {
  background: rgba(var(--primary-6), 0.12);
  color: rgb(var(--primary-6));
}

.avatar.user {
  background: var(--color-fill-2);
  color: var(--color-text-2);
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
  max-width: 75%;
  align-items: flex-end;
}

.bubble {
  min-width: 0;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  line-height: 1.7;
  word-break: break-word;
}

.msg.assistant .bubble {
  width: 100%;
  padding: var(--sp-12) var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.msg.user .bubble {
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid rgba(var(--primary-6), 0.16);
  border-radius: var(--border-radius-large);
  border-bottom-right-radius: var(--border-radius-small);
  background: rgba(var(--primary-6), 0.1);
}

.attachments {
  display: flex;
  margin: 0 0 var(--sp-8);
  padding: 0;
  flex-direction: column;
  gap: var(--sp-4);
  list-style: none;
}

.attachment {
  display: flex;
  max-width: 100%;
  align-items: center;
  gap: var(--sp-4);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.attachment-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.attachment-size {
  flex: none;
  color: var(--color-text-3);
}

.plain {
  margin: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.foot {
  display: flex;
  gap: var(--sp-4);
  padding-left: var(--sp-4);
}

.copy {
  color: var(--color-text-3);
  opacity: 0.65;
  transition: opacity 0.15s ease;
}

.msg:hover .copy,
.msg:focus-within .copy {
  opacity: 1;
}

@media (hover: none) {
  .copy {
    opacity: 0.85;
  }
}

@media (max-width: 720px) {
  .msg {
    gap: var(--sp-8);
  }

  .avatar {
    width: var(--sp-24);
    height: var(--sp-24);
  }

  .msg.assistant .bubble {
    padding: var(--sp-12);
  }

  .msg.user .body {
    max-width: 86%;
  }
}
</style>
