<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiSkeleton, toast } from '../../../components/ui'
import ApprovalModal from '../../../components/ai/ApprovalModal.vue'
import ChatThread from './ChatThread.vue'
import ChatHeader from './ChatHeader.vue'
import ChatComposer from './ChatComposer.vue'
import HistoryPanel from './HistoryPanel.vue'
import HistoryList from './HistoryList.vue'
import ChatDrawer from './ChatDrawer.vue'
import ChatContextPanel from './ChatContextPanel.vue'
import ModelSettingsModal from './ModelSettingsModal.vue'
import { useAiChatPage } from '../useAiChatPage'
import { nodeState } from '../../../composables/useNodeContext'

const {
  chat, history, files, showHistory, showContext, showSettings, draft, thread,
  needsSetup, headerModel, modelLabel, nodeLabel, visibleBanner,
  bannerActionLabel, latestTools, liveStatus, placeholder, providerState,
  providerMessage, ready, providers, currentProvider, submit, fill, selectModel,
  setThinking, setEffort, newChat, openHistory, removeHistory, decide, stopChat,
  goSettings, goLogin, canSend, attachmentNodeLabel, attachmentMismatch,
  accessMode, grantNote, chooseMode, answerRestored,
  addFiles, removeAttachment, retryAttachment,
  afterModelSettings, openHistoryDrawer, openContextDrawer, closeDrawers, actOnBanner,
} = useAiChatPage()

const panel = ref<HTMLElement | null>(null)
const composer = ref<InstanceType<typeof ChatComposer> | null>(null)
const panelWidth = ref(0)
const viewportWidth = ref(typeof window === 'undefined' ? 1920 : window.innerWidth)
const showHistoryPane = computed(
  () => viewportWidth.value > 1360 && panelWidth.value >= 1100,
)
const recent = computed(() => history.conversations.value.slice(0, 3))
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
    if (files.ready.value.length > 0) {
      const pinned = files.ready.value[0]?.nodeId || ''
      if (pinned && pinned !== label) {
        toast.warning(`已有附件上传在节点 ${pinned}；切到 ${label} 后需要先移除或重新上传附件。`)
      }
    }
    if (chat.items.value.length > 0) {
      toast.warning(`工具执行目标已切换为 ${label}，本对话后续工具调用都在该节点执行。`)
    }
  },
)

// The empty state fills the prompt; focus is the composer's job, so a tap puts
// the cursor at the end of the text instead of leaving it on a button.
function pickPrompt(text: string) {
  fill(text)
  void nextTick(() => composer.value?.focus())
}

function openConversation(id: string) {
  void openHistory(id)
  void nextTick(() => composer.value?.focus())
}
</script>

<template>
  <section ref="panel" class="chat-panel">
    <div class="chat-body">
      <p class="sr-status" aria-live="polite">{{ liveStatus }}</p>
      <div class="chat-main" :class="{ 'has-history': showHistoryPane }">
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
        <div class="chat-column">
          <ChatHeader
            :node="nodeLabel"
            :busy="chat.busy.value"
            @history="openHistoryDrawer"
            @context="openContextDrawer"
            @new-chat="newChat"
            @manage-models="goSettings"
          />
          <UiSkeleton
            v-if="history.loading.value && !chat.items.value.length"
            class="chat-skeleton"
            :animation="true"
            :rows="4"
          />
          <ChatThread
            v-else
            ref="thread"
            :items="chat.items.value"
            :state="chat.state.value"
            :stopped="chat.stopped.value"
            :ready="ready"
            :needs-setup="needsSetup"
            :provider-state="providerState"
            :provider-message="providerMessage"
            :recent="recent"
            :show-recent="!showHistoryPane"
            @settings="goSettings"
            @recheck="afterModelSettings"
            @login="goLogin"
            @pick="pickPrompt"
            @open-history="openConversation"
            @history="openHistoryDrawer"
          />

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

          <div v-if="attachmentMismatch" class="chat-alert">
            <UiAlert type="warning" title="附件不在当前节点">
              附件固定在上传时的节点 {{ attachmentNodeLabel }}，当前执行节点不同。
              请切回该节点，或移除附件后在当前节点重新上传。
            </UiAlert>
          </div>

          <ChatComposer
            ref="composer"
            v-model="draft"
            :ready="ready"
            :busy="chat.busy.value"
            :can-send="canSend"
            :attachments="files.items.value"
            :attachment-node-label="attachmentNodeLabel"
            :can-attach="ready"
            :placeholder="placeholder"
            :access-mode="accessMode"
            :grant-note="grantNote"
            :restored-approval="chat.revived.value"
            :approval-tool="chat.pending.value?.tool ?? ''"
            :providers="providers"
            :current-id="currentProvider?.id ?? ''"
            :model-label="modelLabel"
            :thinking="currentProvider?.thinking ?? 'auto'"
            :effort="currentProvider?.reasoning_effort ?? ''"
            @submit="submit"
            @stop="stopChat"
            @select="selectModel"
            @thinking="setThinking"
            @effort="setEffort"
            @more="showSettings = true"
            @manage="goSettings"
            @attach="addFiles"
            @remove-attachment="removeAttachment"
            @retry-attachment="retryAttachment"
            @access-mode="chooseMode"
            @approve-restored="answerRestored('approve')"
            @deny-restored="answerRestored('deny')"
          />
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

    <ChatDrawer :visible="showContext" title="执行面板" @close="closeDrawers">
      <ChatContextPanel
        :model="headerModel"
        :node="nodeLabel"
        :pending="chat.pending.value"
        :tools="latestTools"
      />
    </ChatDrawer>

    <ModelSettingsModal
      :visible="showSettings"
      :model="currentProvider"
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
      :plan="chat.pending.value?.plan ?? null"
      :mode="accessMode"
      @decide="decide"
    />
  </section>
</template>

<style scoped src="./AiChatTab.css"></style>
