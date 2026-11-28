<script setup lang="ts">
// The chat page. All state lives in useChatStream; this file lays it out,
// checks whether a model exists, and keeps the scroll honest. The model check
// is what lets the page say "configure one" in Chinese instead of forwarding a
// provider_not_configured string from the backend.

import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { PageHeader, PageShell, UiButton, UiTextarea, toast } from '../../components/ui'
import ApprovalModal from '../../components/ai/ApprovalModal.vue'
import ChatThread from './components/ChatThread.vue'
import HistoryPanel from './components/HistoryPanel.vue'
import HistoryModal from './components/HistoryModal.vue'
import AiHeaderActions from './components/AiHeaderActions.vue'
import ModelSettingsModal from './components/ModelSettingsModal.vue'
import { useChatStream } from '../../composables/useChatStream'
import { useAiHistory } from '../../composables/useAiHistory'
import { useAiProviders } from '../../composables/useAiProviders'
import { offlineBannerFor } from './offline'
import { shortcutPrompts } from './shortcuts'

const { providerState, providerMessage, ready, currentProvider, refreshProviders } = useAiProviders()
const chat = useChatStream(() => currentProvider.value?.id ?? '')
const history = useAiHistory()
const router = useRouter()

const showHistory = ref(false)
const showSettings = ref(false)
const draft = ref('')
const thread = ref<{ scrollToEnd: (force?: boolean) => void } | null>(null)
const draftInput = ref<{ $el?: HTMLTextAreaElement; focus?: () => void } | null>(null)
const composing = ref(false)
const historyModalWidth = computed(() =>
  typeof window !== 'undefined' && window.innerWidth < 520 ? '92vw' : 420,
)

const needsSetup = computed(() => !ready.value && chat.items.value.length === 0)
// The cached answer model is only valid for the provider that produced it.
// A provider switch, an empty list or a failed list must not keep an old label.
const headerModel = computed(() => {
  if (!ready.value || !currentProvider.value) return ''
  if (chat.modelProvider.value !== currentProvider.value.id) return currentProvider.value.model
  return chat.model.value || currentProvider.value.model
})
// A frozen transcript still gets a visible explanation when no model works.
const offlineBanner = computed(() =>
  offlineBannerFor(providerState.value, chat.items.value.length > 0, Boolean(chat.banner.value)),
)
const visibleBanner = computed(() => chat.banner.value ?? offlineBanner.value)
watch(visibleBanner, (banner) => {
  if (!banner) return
  // Chat failures are transient notices, not a fixed block above the thread.
  // The transcript keeps its full height; the next send is one click away in
  // the normal composer below it.
  const text = `${banner.title}：${banner.message}`
  if (banner.kind === 'settings') toast.warning(text)
  else toast.error(text)
})
// The thread is not a live region: only this hidden line is, and only for the
// three transitions a screen reader actually needs.
const liveStatus = computed(() => {
  switch (chat.state.value) {
    case 'connecting':
      return '正在连接模型'
    case 'error':
      return chat.banner.value?.title ?? '请求失败'
    case 'done':
      return '回答完成'
    default:
      return ''
  }
})

const placeholder = computed(() => {
  if (!ready.value) return '先在设置里配一个模型'
  if (chat.state.value === 'waiting_approval') return '等待你确认上面的写操作…'
  if (chat.busy.value) return '正在回答，可以随时停止'
  return '描述你的问题，或直接让 AI 去查（Enter 发送，Shift+Enter 换行）'
})

async function submit() {
  if (!ready.value) return
  const text = draft.value
  if (!text.trim() || !chat.canSend.value) return
  draft.value = ''
  await chat.send(text)
  thread.value?.scrollToEnd(true)
}

function fill(example: string) {
  draft.value = example
  nextTick(() => {
    const input = draftInput.value
    const target = input?.$el ?? (input as unknown as HTMLTextAreaElement | null)
    target?.focus()
  })
}

function onKeydown(event: KeyboardEvent) {
  if (event.key !== 'Enter' || event.shiftKey) return
  if (event.isComposing || composing.value) return
  event.preventDefault()
  void submit()
}

async function newChat() {
  if (chat.busy.value) return
  history.resetActive()
  showHistory.value = false
  chat.clear()
  thread.value?.scrollToEnd(true)
}

async function openHistory(id: string) {
  if (chat.busy.value) return
  const conversation = await history.open(id)
  if (!conversation) return
  chat.restore({
    sessionId: conversation.id,
    items: conversation.items,
    model: conversation.model,
    provider: conversation.provider,
  })
  showHistory.value = false
  await nextTick()
  thread.value?.scrollToEnd(true)
}

async function removeHistory(id: string) {
  if (chat.busy.value) return
  const removed = await history.remove(id)
  if (!removed) return
  if (chat.sessionId.value === id) {
    chat.clear()
    thread.value?.scrollToEnd(true)
  }
}

// History is saved when the stream reaches a terminal state. A waiting
// approval is deliberately not saved: reopening it would show a card whose
// one-shot approval has already expired.
watch(
  () => chat.state.value,
  (state) => {
    if (state !== 'done' && state !== 'error' && state !== 'idle') return
    const sessionId = chat.sessionId.value
    if (!sessionId || !chat.items.value.length) return
    const model = chat.model.value || currentProvider.value?.model || ''
    const provider = currentProvider.value?.id ?? ''
    void history.save(sessionId, chat.items.value, model, provider)
  },
)

async function decide(decision: 'approve' | 'deny') {
  await chat.decide(decision)
  thread.value?.scrollToEnd(true)
}

function stopChat() {
  chat.stop()
}

function goSettings() {
  void router.push('/settings#ai')
}

async function afterModelSettings() {
  await refreshProviders()
}

function goLogin() {
  void router.push('/login')
}

onMounted(async () => {
  await Promise.all([refreshProviders(), history.refresh()])
})
</script>

<template>
  <PageShell class="ai-page">
    <PageHeader title="AI助手" description="让它查、让它改；每一次写操作都要你点头。">
      <template #extra>
        <AiHeaderActions
          :model="headerModel"
          :has-items="chat.items.value.length > 0"
          :busy="chat.busy.value"
          @history="showHistory = true"
          @settings="showSettings = true"
          @new-chat="newChat"
        />
      </template>
    </PageHeader>

    <div class="chat-body">
      <p class="sr-status" aria-live="polite">{{ liveStatus }}</p>
      <div class="chat-main">
        <HistoryPanel
          :conversations="history.conversations.value"
          :active-id="history.activeId.value"
          :loading="history.loading.value"
          :error="history.error.value"
          @select="openHistory"
          @remove="removeHistory"
          @new-chat="newChat"
        />
        <ChatThread
          ref="thread"
          :items="chat.items.value"
          :state="chat.state.value"
          :stopped="chat.stopped.value"
          :ready="ready"
          :needs-setup="needsSetup"
          :provider-state="providerState"
          :provider-message="providerMessage"
          @settings="goSettings"
          @recheck="refreshProviders"
          @login="goLogin"
          @pick="fill"
        />
      </div>

      <div class="composer">
        <div v-if="ready" class="shortcuts" aria-label="快捷指令">
          <span class="shortcuts-label">快捷</span>
          <UiButton
            v-for="shortcut in shortcutPrompts"
            :key="shortcut.label"
            size="mini"
            :disabled="chat.busy.value || chat.state.value === 'waiting_approval'"
            @click="fill(shortcut.prompt)"
          >
            {{ shortcut.label }}
          </UiButton>
        </div>
        <p v-if="chat.pending.value?.tool" class="approval-hint">
          AI 正在等待你批准 <code>{{ chat.pending.value.tool }}</code>
        </p>
        <UiTextarea
          ref="draftInput"
          v-model="draft"
          aria-label="消息内容"
          allow-clear
          :placeholder="placeholder"
          :disabled="!ready || chat.state.value === 'waiting_approval'"
          :auto-size="{ minRows: 2, maxRows: 6 }"
          @keydown="onKeydown"
          @compositionstart="composing = true"
          @compositionend="composing = false"
        />
        <div class="buttons">
          <span class="hint">Enter 发送 · Shift+Enter 换行</span>
          <div class="send-group">
            <UiButton
              v-if="chat.busy.value"
              status="danger"
              aria-label="停止回答"
              @click="stopChat"
            >
              停止
            </UiButton>
            <UiButton
              type="primary"
              :disabled="!ready || !chat.canSend.value || !draft.trim()"
              aria-label="发送消息"
              @click="submit"
            >
              发送
            </UiButton>
          </div>
        </div>
      </div>
    </div>

    <HistoryModal
      :visible="showHistory"
      :width="historyModalWidth"
      :conversations="history.conversations.value"
      :active-id="history.activeId.value"
      :loading="history.loading.value"
      :error="history.error.value"
      @close="showHistory = false"
      @select="openHistory"
      @remove="removeHistory"
      @new-chat="newChat"
    />

    <ModelSettingsModal
      :visible="showSettings"
      :provider="currentProvider"
      @update:visible="showSettings = $event"
      @saved="afterModelSettings"
    />

    <ApprovalModal
      :visible="!!chat.pending.value"
      :tool="chat.pending.value?.tool ?? ''"
      :args="chat.pending.value?.args ?? '{}'"
      :args-bytes="chat.pending.value?.argsBytes ?? 0"
      :roots="chat.pending.value?.roots ?? []"
      :risk="chat.pending.value?.risk ?? 'write'"
      :busy="chat.approvalBusy.value"
      @decide="decide"
    />
  </PageShell>
</template>

<style scoped>
.ai-page {
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.chat-body {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
  min-height: 0;
  gap: var(--sp-8);
}

.chat-main {
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  gap: var(--sp-12);
}

.sr-status {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}

.composer {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.shortcuts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.shortcuts-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.approval-hint {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.buttons {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.send-group {
  display: flex;
  flex: none;
  gap: var(--sp-8);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 900px) {
  .chat-main { gap: 0; }
}
</style>
