<script setup lang="ts">
// The chat page. All state lives in useChatStream; this file only lays it out
// and keeps the scroll honest, which is what lets the view stay inside the
// 400-line / 200-line script budget without hiding logic in the template.

import { computed, nextTick, ref, watch } from 'vue'
import { PageHeader, PageShell, UiAlert, UiButton, UiSkeleton, UiTextarea } from '../../components/ui'
import ApprovalModal from '../../components/ai/ApprovalModal.vue'
import ChatMessage from '../../components/ai/ChatMessage.vue'
import ToolCallCard from '../../components/ai/ToolCallCard.vue'
import { useChatStream } from '../../composables/useChatStream'

const chat = useChatStream()
const draft = ref('')
const scroller = ref<HTMLElement | null>(null)
const atBottom = ref(true)

const examples = [
  '读一下 /var/log/saopanel/panel.log 最近 20 行',
  '这台机器的负载怎么样？有没有异常服务？',
  '把 /var/www/demo/index.html 改成 hello',
]

const placeholder = computed(() => {
  if (chat.state.value === 'waiting_approval') return '等待你确认上面的写操作…'
  if (chat.busy.value) return '正在回答，可以随时停止'
  return '描述你的问题，或直接让 AI 去查（Enter 发送，Shift+Enter 换行）'
})

const bannerColour = computed(() => (chat.banner.value?.kind === 'fatal' ? 'error' : 'warning'))

// Only follow the stream when the reader is already at the bottom: yanking the
// viewport while someone scrolls back through a log is worse than a missed line.
function onScroll() {
  const el = scroller.value
  if (!el) return
  atBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 48
}

function scrollToEnd(force = false) {
  const el = scroller.value
  if (!el || (!force && !atBottom.value)) return
  el.scrollTop = el.scrollHeight
}

watch(
  () => chat.items.value.length,
  () => nextTick(() => scrollToEnd()),
)
watch(
  () => chat.items.value[chat.items.value.length - 1]?.text,
  () => nextTick(() => scrollToEnd()),
)
watch(scroller, () => nextTick(() => scrollToEnd(true)))

async function submit() {
  const text = draft.value
  if (!text.trim() || !chat.canSend.value) return
  draft.value = ''
  await chat.send(text)
  await nextTick()
  scrollToEnd(true)
}

async function pick(example: string) {
  draft.value = example
  await submit()
}

async function decide(decision: 'approve' | 'deny') {
  await chat.decide(decision)
  await nextTick()
  scrollToEnd(true)
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    void submit()
  }
}
</script>

<template>
  <PageShell>
    <PageHeader title="AI助手" description="让它查、让它改；每一次写操作都要你点头。" />

    <UiAlert v-if="chat.banner.value" :type="bannerColour" :title="chat.banner.value.message">
      <template v-if="chat.banner.value.kind === 'settings'" #action>
        <UiButton size="mini" @click="$router.push('/settings')">去设置填 Key</UiButton>
      </template>
    </UiAlert>

    <div ref="scroller" class="thread" @scroll="onScroll">
      <div v-if="chat.items.value.length === 0" class="empty">
        <p class="lead">还没有对话。可以这样开始：</p>
        <UiButton v-for="example in examples" :key="example" long @click="pick(example)">
          {{ example }}
        </UiButton>
      </div>

      <template v-for="item in chat.items.value" :key="item.id">
        <ToolCallCard
          v-if="item.role === 'tool'"
          :name="item.name ?? ''"
          :args="item.args ?? '{}'"
          :risk="item.risk ?? 'read'"
          :status="item.status ?? 'proposed'"
          :result="item.text"
        />
        <ChatMessage v-else :role="item.role" :text="item.text" />
      </template>

      <div v-if="chat.state.value === 'connecting'" class="pending">
        <UiSkeleton :animation="true" />
        <UiSkeleton :animation="true" />
      </div>
      <span v-else-if="chat.state.value === 'streaming'" class="cursor">▍</span>
    </div>

    <div class="composer">
      <UiTextarea
        v-model="draft"
        :placeholder="placeholder"
        :disabled="chat.state.value === 'waiting_approval'"
        :auto-size="{ minRows: 2, maxRows: 6 }"
        @keydown="onKeydown"
      />
      <div class="buttons">
        <UiButton v-if="chat.busy.value" status="danger" @click="chat.stop()">停止</UiButton>
        <UiButton type="primary" :disabled="!chat.canSend.value || !draft.trim()" @click="submit">
          发送
        </UiButton>
      </div>
    </div>

    <ApprovalModal
      :visible="!!chat.pending.value"
      :tool="chat.pending.value?.tool ?? ''"
      :args="chat.pending.value?.args ?? '{}'"
      :roots="chat.pending.value?.roots ?? []"
      @decide="decide"
    />
  </PageShell>
</template>

<style scoped>
.thread {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  min-height: 320px;
  max-height: 60vh;
  overflow-y: auto;
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-1);
}

.empty {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  align-items: flex-start;
}

.lead {
  margin: 0;
  font-size: var(--fs-body);
  color: var(--color-text-3);
}

.cursor {
  align-self: flex-start;
  color: var(--color-text-3);
  animation: blink 1s step-end infinite;
}

.pending {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.composer {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.buttons {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}

@keyframes blink {
  50% {
    opacity: 0;
  }
}
</style>
