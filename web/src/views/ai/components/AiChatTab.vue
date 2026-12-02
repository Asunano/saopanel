<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiPopconfirm,
  UiTextarea,
  toast,
} from '../../../components/ui'
import ApprovalModal from '../../../components/ai/ApprovalModal.vue'
import ChatThread from './ChatThread.vue'
import HistoryPanel from './HistoryPanel.vue'
import HistoryList from './HistoryList.vue'
import ChatDrawer from './ChatDrawer.vue'
import ChatContextPanel from './ChatContextPanel.vue'
import ModelSettingsModal from './ModelSettingsModal.vue'
import { useAiChatPage } from '../useAiChatPage'
import { nodeState } from '../../../composables/useNodeContext'

const {
  chat, history, showHistory, showContext, showSettings, draft, thread, draftInput,
  composing, needsSetup, headerModel, modelLabel, nodeLabel, visibleBanner,
  bannerActionLabel, latestTools, liveStatus, placeholder, providerState,
  providerMessage, ready, currentProvider, submit, fill, onKeydown, newChat,
  openHistory, removeHistory, decide, stopChat, goSettings, goLogin,
  afterModelSettings, openHistoryDrawer, openContextDrawer, closeDrawers, actOnBanner,
} = useAiChatPage()

const panel = ref<HTMLElement | null>(null)
const panelWidth = ref(0)
const viewportWidth = ref(typeof window === 'undefined' ? 1920 : window.innerWidth)
const showHistoryPane = computed(
  () => viewportWidth.value > 1440 && panelWidth.value >= 1200,
)
const showContextPane = computed(
  () => viewportWidth.value > 1200 && panelWidth.value >= 1000,
)
let resizeObserver: ResizeObserver | null = null

function measurePanel() {
  if (panel.value) panelWidth.value = panel.value.clientWidth
}

function onResize() {
  viewportWidth.value = window.innerWidth
  measurePanel()
}

onMounted(() => {
  window.addEventListener('resize', onResize)
  measurePanel()
  if (!panel.value || typeof ResizeObserver === 'undefined') return
  resizeObserver = new ResizeObserver((entries) => {
    panelWidth.value = entries[0]?.contentRect.width ?? 0
  })
  resizeObserver.observe(panel.value)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  resizeObserver?.disconnect()
  resizeObserver = null
})

watch(showHistoryPane, (visible) => {
  if (visible) showHistory.value = false
})

watch(showContextPane, (visible) => {
  if (visible) showContext.value = false
})

watch(
  () => nodeState.epoch,
  () => {
    const label = nodeLabel.value
    if (chat.busy.value) {
      toast.warning(`执行节点已切换为 ${label}；进行中的回答仍在原节点执行，下一条消息使用新节点。`)
      return
    }
    if (chat.state.value === 'waiting_approval') {
      toast.warning(`执行节点已切换为 ${label}；当前审批仍会在发起时选择的节点执行。`)
      return
    }
    if (chat.items.value.length > 0) {
      toast.warning(`工具执行目标已切换为 ${label}，本对话后续工具调用都在该节点执行。`)
    }
  },
)
</script>

<template>
  <section ref="panel" class="chat-panel">
    <header class="chat-toolbar">
      <div class="chat-facts">
        <span class="fact"><span class="fact-label">模型</span>{{ modelLabel }}</span>
        <span class="fact"><span class="fact-label">执行节点</span>{{ nodeLabel }}</span>
      </div>
      <div class="chat-actions">
        <UiButton v-if="!showHistoryPane" size="small" @click="openHistoryDrawer">
          历史
        </UiButton>
        <UiButton v-if="!showContextPane" size="small" @click="openContextDrawer">
          上下文
        </UiButton>
        <UiButton size="small" :disabled="!currentProvider" @click="showSettings = true">
          参数
        </UiButton>
        <UiPopconfirm
          v-if="chat.items.value.length"
          content="清空当前对话，开始新会话？"
          @ok="newChat"
        >
          <UiButton size="small" :disabled="chat.busy.value">新对话</UiButton>
        </UiPopconfirm>
        <UiButton v-else size="small" :disabled="chat.busy.value" @click="newChat">
          新对话
        </UiButton>
      </div>
    </header>

    <div class="chat-body">
      <p class="sr-status" aria-live="polite">{{ liveStatus }}</p>
      <div
        class="chat-main"
        :class="{
          'has-history': showHistoryPane,
          'has-context': showContextPane,
        }"
      >
        <HistoryPanel
          v-if="showHistoryPane"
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
          @recheck="afterModelSettings"
          @login="goLogin"
          @pick="fill"
        />
        <ChatContextPanel
          v-if="showContextPane"
          class="context-column"
          :model="headerModel"
          :node="nodeLabel"
          :pending="chat.pending.value"
          :tools="latestTools"
        />
      </div>

      <div v-if="visibleBanner" class="chat-alert">
        <UiAlert
          :type="visibleBanner.kind === 'settings' ? 'warning' : 'error'"
          :title="visibleBanner.title"
        >
          {{ visibleBanner.message }}
          <template v-if="bannerActionLabel" #action>
            <UiButton size="small" @click="actOnBanner">{{ bannerActionLabel }}</UiButton>
          </template>
        </UiAlert>
      </div>

      <div class="composer">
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

    <ChatDrawer :visible="showHistory" title="历史对话" @close="closeDrawers">
      <HistoryList
        :conversations="history.conversations.value"
        :active-id="history.activeId.value"
        :loading="history.loading.value"
        :error="history.error.value"
        compact-header
        @select="openHistory"
        @remove="removeHistory"
        @new-chat="newChat"
      />
    </ChatDrawer>

    <ChatDrawer :visible="showContext" title="对话上下文" @close="closeDrawers">
      <ChatContextPanel
        :model="headerModel"
        :node="nodeLabel"
        :pending="chat.pending.value"
        :tools="latestTools"
      />
    </ChatDrawer>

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
      :node="chat.pending.value?.node ?? ''"
      :busy="chat.approvalBusy.value"
      @decide="decide"
    />
  </section>
</template>

<style scoped src="./AiChatTab.css"></style>
