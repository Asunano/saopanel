<script setup lang="ts">
// A model's thinking, folded into one row: the collapsed line carries the live
// preview (the latest line of reasoning), so the operator can follow without the
// transcript filling with prose. Expanding shows the whole stream. This mirrors
// the DeepSeek "已深度思考（用时 N 秒）" row and ChatGPT's "Thought for Ns".
import { computed, nextTick, ref, watch } from 'vue'
import type { ChatItem } from '../../../composables/useChatStream'

const props = defineProps<{ item: ChatItem }>()

const open = ref(false)
const body = ref<HTMLElement | null>(null)

const streaming = computed(() => props.item.endedAt === undefined)
const seconds = computed(() => {
  const start = props.item.startedAt
  const end = props.item.endedAt
  if (!start || !end) return 0
  return Math.max(1, Math.round((end - start) / 1000))
})
const title = computed(() => {
  if (streaming.value) return '正在思考…'
  return seconds.value > 0
    ? `已深度思考（用时 ${seconds.value} 秒）`
    : '已深度思考'
})
// The last non-empty line is what the operator wants on the folded row: the
// current step while streaming, the conclusion of the thinking once it stops.
const preview = computed(() => {
  const lines = props.item.text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
  const last = lines[lines.length - 1] ?? ''
  return last.length > 100 ? `${last.slice(0, 100)}…` : last
})

function toggle() {
  open.value = !open.value
  if (open.value) void nextTick(scrollToEnd)
}

function scrollToEnd() {
  const el = body.value
  if (el) el.scrollTop = el.scrollHeight
}

watch(
  () => props.item.text,
  () => {
    if (open.value) void nextTick(scrollToEnd)
  },
)
</script>

<template>
  <div class="reasoning" :class="{ streaming }">
    <button
      type="button"
      class="head"
      :aria-expanded="open"
      :aria-label="`${title}${preview ? '：' + preview : ''}`"
      @click="toggle"
    >
      <span class="chev" :class="{ open }" aria-hidden="true">▸</span>
      <span class="title">{{ title }}</span>
      <span v-if="preview" class="preview">{{ preview }}</span>
      <span v-if="streaming" class="dots" aria-hidden="true"><i /><i /><i /></span>
    </button>
    <div v-show="open" ref="body" class="body">
      <p class="text">{{ item.text }}</p>
    </div>
  </div>
</template>

<style scoped>
/* A tonal strip inside the transcript rhythm: the thinking stream is quieter
   than an answer card, so it keeps a hairline border instead of elevation. */
.reasoning {
  width: 100%;
  min-width: 0;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

.head {
  display: flex;
  width: 100%;
  min-width: 0;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 0;
  border-radius: var(--border-radius-large);
  background: transparent;
  color: var(--color-text-2);
  font: inherit;
  font-size: var(--fs-hint);
  text-align: left;
  cursor: pointer;
}

.head:hover {
  color: var(--color-text-1);
}

.chev {
  flex: none;
  transition: transform 0.15s ease;
  color: var(--color-text-3);
}

.chev.open {
  transform: rotate(90deg);
}

.title {
  flex: none;
  font-weight: 600;
}

.streaming .title {
  color: rgb(var(--primary-6));
}

.preview {
  min-width: 0;
  overflow: hidden;
  color: var(--color-text-3);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dots {
  display: inline-flex;
  flex: none;
  gap: var(--sp-4);
  margin-left: auto;
}

.dots i {
  width: var(--sp-4);
  height: var(--sp-4);
  border-radius: var(--border-radius-circle);
  background: rgb(var(--primary-6));
  animation: pulse 1.2s ease-in-out infinite;
}

.dots i:nth-child(2) {
  animation-delay: 0.15s;
}

.dots i:nth-child(3) {
  animation-delay: 0.3s;
}

.body {
  max-height: var(--size-320);
  overflow: auto;
  padding: 0 var(--sp-12) var(--sp-12);
}

.text {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  line-height: 1.7;
  white-space: pre-wrap;
  word-break: break-word;
}

@keyframes pulse {
  0%, 60%, 100% { opacity: 0.3; transform: translateY(0); }
  30% { opacity: 1; transform: translateY(-2px); }
}

@media (max-width: 720px) {
  .preview {
    display: none;
  }
}
</style>
