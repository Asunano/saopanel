import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { reportError, toast } from '../../components/ui'
import { updateModel, type Provider } from '../../api/ai'
import { useChatStream } from '../../composables/useChatStream'
import { useChatAttachments } from '../../composables/useChatAttachments'
import { useAiHistory } from '../../composables/useAiHistory'
import { useAiProviders } from '../../composables/useAiProviders'
import { activeNodeId, currentNode, nodeState } from '../../composables/useNodeContext'
import {
  accessModeOption,
  resetAccessMode,
  setAccessMode as persistAccessMode,
  useAiModes,
  type AccessMode,
} from '../../composables/aiModes'
import type { ApprovalScope } from '../../types/ai'
import { offlineBannerFor } from './offline'

export function useAiChatPage() {
  const {
    providers, providerState, providerMessage, ready, usable, forbidden,
    currentProvider, refreshProviders,
  } = useAiProviders()
  const chat = useChatStream(() => currentProvider.value?.id ?? '')
  const files = useChatAttachments()
  const history = useAiHistory()
  const { accessMode, applyConversationMode } = useAiModes()
  const router = useRouter()
  const showHistory = ref(false)
  const showContext = ref(false)
  const showSettings = ref(false)
  const draft = ref('')
  const thread = ref<{ scrollToEnd: (force?: boolean) => void } | null>(null)
  // needsSetup is the "no usable model yet" guide. A permission problem is not
  // setup, and it is not retryable, so it is shown as a banner instead.
  const needsSetup = computed(
    () => !ready.value && !forbidden.value && chat.items.value.length === 0,
  )
  const headerModel = computed(() => {
    if (!ready.value || !currentProvider.value) return ''
    if (chat.modelProvider.value !== currentProvider.value.id) return currentProvider.value.model
    return chat.model.value || currentProvider.value.model
  })
  const modelLabel = computed(() => headerModel.value || '未配置')
  const nodeLabel = computed(
    () => currentNode.value?.name || nodeState.nodeId || '自动（最近活跃）',
  )
  const offlineBanner = computed(() =>
    offlineBannerFor(providerState.value, chat.items.value.length > 0, Boolean(chat.banner.value)),
  )
  const visibleBanner = computed(() => chat.banner.value ?? offlineBanner.value)
  const bannerActionLabel = computed(() => {
    switch (visibleBanner.value?.action) {
      case 'settings':
        return visibleBanner.value.settingsLabel || '去配置'
      case 'retry':
        return '重试'
      case 'login':
        return '去登录'
      default:
        return ''
    }
  })
  const latestTools = computed(() =>
    chat.items.value
      .filter((item) => item.role === 'tool')
      .slice(-4)
      .reverse(),
  )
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
  // P9-6: attachments pin the message to the node they were uploaded to. A
  // mismatch is shown before sending, not reported by a failing tool call.
  const attachmentNode = computed(() => files.nodes.value[0] ?? '')
  const attachmentMismatch = computed(
    () => !!attachmentNode.value && !!activeNodeId() && attachmentNode.value !== activeNodeId(),
  )
  const attachmentNodeLabel = computed(() => {
    if (!attachmentNode.value) return ''
    return attachmentNode.value === activeNodeId() ? nodeLabel.value : attachmentNode.value
  })
  const canSend = computed(() => chat.canSend.value && files.canSend.value && !attachmentMismatch.value)
  const modeLabel = computed(() => accessModeOption(accessMode.value).label)
  // The plan-grant counter: a running total, never a dialog.
  const grantNote = computed(() => {
    const used = chat.grantUsed.value
    if (!used || used.count <= 0) return ''
    const plan = used.planId ? `计划 ${used.planId}` : '本轮计划'
    return `已自动放行 ${used.count} 次（${plan}${used.remaining > 0 ? `，剩余 ${used.remaining} 次` : ''}）`
  })
  const placeholder = computed(() => {
    if (!ready.value) return '先在「模型」里配一个模型'
    if (chat.state.value === 'waiting_approval') return '等待你确认上面的写操作…'
    if (chat.busy.value) return '正在回答，可以随时停止'
    return modelLabel.value ? `给 ${modelLabel.value} 发送消息` : '描述问题，或让 AI 去查…'
  })

  // Another tab saved this conversation: say so once, instead of letting the
  // browser snapshot overwrite it.
  watch(
    () => history.conflict.value,
    () => {
      const message = history.consumeConflict()
      if (message) toast.warning(message)
    },
  )

  watch(
    () => chat.pending.value,
    (pending) => {
      if (!pending) return
      showHistory.value = false
      showContext.value = false
    },
  )

  // History saves once per completed live turn, not on every terminal state:
  // restoring a transcript, stopping or failing a turn must not rewrite the
  // server draft with a browser snapshot. The turn counters live in the stream
  // (module scope), so a turn that finished while this page was not mounted is
  // still saved when the operator comes back; turnSaved catches up only after
  // the server took the transcript.
  watch(
    () => chat.turnDone.value,
    () => {
      void saveFinishedTurn()
    },
    { immediate: true },
  )

  async function saveFinishedTurn() {
    if (chat.turnSaved.value >= chat.turnDone.value) return
    if (chat.state.value !== 'done') return
    const sessionId = chat.sessionId.value
    if (!sessionId || !chat.items.value.length) return
    const turn = chat.turnDone.value
    const model = chat.model.value || currentProvider.value?.model || ''
    // The provider that produced the answer, not the one the operator picked
    // afterwards: the conversation row names the model it was written with.
    const provider = chat.modelProvider.value || currentProvider.value?.id || ''
    const saved = await history.save(
      sessionId,
      chat.items.value,
      model,
      provider,
      accessMode.value,
    )
    if (saved) chat.markTurnSaved(turn)
  }

  async function submit() {
    if (!ready.value || forbidden.value) return
    const text = draft.value
    if (!text.trim() || !canSend.value) return
    // take() empties the ready queue; the ids travel with this message and the
    // files stay on the node until they expire or the conversation is deleted.
    const { refs } = files.take()
    draft.value = ''
    await chat.send(text, refs)
    thread.value?.scrollToEnd(true)
  }

  // addFiles starts one upload per file. The session id is adopted from the
  // first answer so a first message with an attachment joins the right chat.
  function addFiles(list: FileList) {
    void files.add(list, () => chat.sessionId.value, (id) => chat.adoptSession(id))
  }

  function removeAttachment(key: string) {
    void files.remove(key)
  }

  function retryAttachment(key: string) {
    void files.retry(key, () => chat.sessionId.value, (id) => chat.adoptSession(id))
  }

  // Fill only; focusing is the composer's job (it owns the textarea).
  function fill(example: string) {
    draft.value = example
  }

  // Thinking and effort are per-model settings; the composer edits them in
  // place, so the change applies to the next turn without opening a dialog.
  async function setThinking(value: 'auto' | 'on' | 'off') {
    const provider = currentProvider.value
    if (!provider) return
    try {
      await updateModel(provider.id, { thinking: value })
      await refreshProviders()
    } catch (e) {
      reportError(e, '更新思考模式失败')
    }
  }

  async function setEffort(value: string) {
    const provider = currentProvider.value
    if (!provider) return
    try {
      await updateModel(provider.id, { reasoning_effort: value })
      await refreshProviders()
    } catch (e) {
      reportError(e, '更新思考强度失败')
    }
  }

  // Switching the model is a write to the single-enabled rule: the server
  // disables the other models, then the header and the next turn follow.
  async function selectModel(provider: Provider) {
    if (provider.id === currentProvider.value?.id) return
    try {
      await updateModel(provider.id, { enabled: true })
      await refreshProviders()
    } catch (e) {
      reportError(e, '切换模型失败')
    }
  }

  async function newChat() {
    if (chat.busy.value) return
    resetAccessMode()
    files.clear()
    history.resetActive()
    showHistory.value = false
    showContext.value = false
    chat.clear()
    thread.value?.scrollToEnd(true)
  }

  async function openHistory(id: string) {
    if (chat.busy.value) return
    const conversation = await history.open(id)
    if (!conversation) return
    files.clear()
    // A conversation keeps its own mode; the operator's last pick is restored
    // by 新对话, not here.
    applyConversationMode(conversation.access_mode)
    chat.restore({
      sessionId: conversation.id,
      items: conversation.items,
      model: conversation.model,
      provider: conversation.provider,
      status: conversation.status,
      // Optional on the wire: absent means nothing is waiting.
      pendingApproval: conversation.pending_approval,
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

  async function decide(decision: 'approve' | 'deny', scope: ApprovalScope = 'call') {
    await chat.decide(decision, scope)
    thread.value?.scrollToEnd(true)
  }

  // The operator picked a mode in the composer: apply it now, remember it for
  // the next conversation, and the next chat request carries it.
  function chooseMode(mode: AccessMode) {
    persistAccessMode(mode)
  }

  async function answerRestored(decision: 'approve' | 'deny') {
    await chat.decideRevived(decision)
    thread.value?.scrollToEnd(true)
  }

  function stopChat() {
    chat.stop()
  }

  function goSettings() {
    void router.push({ path: '/ai', query: { tab: 'models' } })
  }

  function goLogin() {
    void router.push('/login')
  }

  async function afterModelSettings() {
    await refreshProviders()
  }

  function openHistoryDrawer() {
    showContext.value = false
    showHistory.value = true
  }

  function openContextDrawer() {
    showHistory.value = false
    showContext.value = true
  }

  function closeDrawers() {
    showHistory.value = false
    showContext.value = false
  }

  function actOnBanner() {
    switch (visibleBanner.value?.action) {
      case 'settings':
        goSettings()
        break
      case 'login':
        goLogin()
        break
      case 'retry':
        void chat.retry()
        break
      default:
        break
    }
  }

  function flushDraft() {
    chat.saveDraftNow()
  }

  function onVisibility() {
    if (document.visibilityState === 'hidden') flushDraft()
  }

  onMounted(async () => {
    // Restore before providers/history settle so a reloaded in-flight answer is
    // visible immediately instead of flashing the welcome screen.
    const restored = chat.restoreDraft()
    window.addEventListener('beforeunload', flushDraft)
    window.addEventListener('pagehide', flushDraft)
    document.addEventListener('visibilitychange', onVisibility)
    await Promise.all([refreshProviders(), history.refresh()])

    // The server draft is authoritative: if this session has a streaming or
    // interrupted transcript, reopen it even when localStorage was cleared.
    let session = chat.sessionId.value
    if (!session && !chat.items.value.length) {
      const latest = history.conversations.value.find(
        (item) =>
          (item.status === 'streaming' || item.status === 'interrupted') &&
          Date.now() - Number(item.updated_at) < 15 * 60 * 1000,
      )
      session = latest?.id ?? ''
    }
    if (!session) return
    const summary = history.conversations.value.find((item) => item.id === session)
    // A restored draft already carries its session id (X-AI-Session); the
    // server may still hold a fuller or terminal transcript for it, whether
    // the stream ended as streaming, interrupted or done. Without a local
    // draft, only a live/interrupted session is worth reopening.
    const serverHasSession =
      summary?.status === 'streaming' ||
      summary?.status === 'interrupted' ||
      summary?.status === 'done'
    const shouldOpen =
      restored && !!chat.sessionId.value
        ? serverHasSession
        : !restored && (summary?.status === 'streaming' || summary?.status === 'interrupted')
    if (!shouldOpen) return
    const server = await history.open(session)
    if (!server) return
    if (server.items.length >= chat.items.value.length) {
      // The server draft is the source of truth: it contains the deltas of
      // the last 350ms before the reload that localStorage never flushed.
      chat.restore({
        sessionId: server.id,
        items: server.items,
        model: server.model,
        provider: server.provider,
        status: server.status,
      })
    } else {
      // Local is longer (the last debounce window was flushed); keep its
      // content and only make sure the session id is bound.
      chat.adoptSession(server.id)
    }
  })

  onBeforeUnmount(() => {
    flushDraft()
    window.removeEventListener('beforeunload', flushDraft)
    window.removeEventListener('pagehide', flushDraft)
    document.removeEventListener('visibilitychange', onVisibility)
  })

  return {
    chat, history, files, router, showHistory, showContext, showSettings, draft, thread,
    canSend, attachmentNodeLabel, attachmentMismatch,
    addFiles, removeAttachment, retryAttachment,
    needsSetup, headerModel, modelLabel,
    nodeLabel, visibleBanner, bannerActionLabel, latestTools, liveStatus, placeholder,
    accessMode, modeLabel, grantNote,
    providerState, providerMessage, ready, usable, forbidden, providers, currentProvider,
    submit, fill,
    selectModel, setThinking, setEffort, newChat, openHistory, removeHistory, decide,
    chooseMode, answerRestored,
    stopChat, goSettings,
    goLogin, afterModelSettings, openHistoryDrawer, openContextDrawer, closeDrawers,
    actOnBanner,
  }
}
