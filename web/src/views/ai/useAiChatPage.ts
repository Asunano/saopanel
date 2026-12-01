import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useChatStream } from '../../composables/useChatStream'
import { useAiHistory } from '../../composables/useAiHistory'
import { useAiProviders } from '../../composables/useAiProviders'
import { currentNode, nodeState } from '../../composables/useNodeContext'
import { offlineBannerFor } from './offline'

export function useAiChatPage() {
  const { providerState, providerMessage, ready, currentProvider, refreshProviders } =
    useAiProviders()
  const chat = useChatStream(() => currentProvider.value?.id ?? '')
  const history = useAiHistory()
  const router = useRouter()
  const showHistory = ref(false)
  const showContext = ref(false)
  const showSettings = ref(false)
  const draft = ref('')
  const thread = ref<{ scrollToEnd: (force?: boolean) => void } | null>(null)
  const draftInput = ref<{ $el?: HTMLTextAreaElement; focus?: () => void } | null>(null)
  const composing = ref(false)
  const historyModalWidth = computed(() =>
    typeof window !== 'undefined' && window.innerWidth < 520 ? '92vw' : 420,
  )
  const needsSetup = computed(() => !ready.value && chat.items.value.length === 0)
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
  const placeholder = computed(() => {
    if (!ready.value) return '先在设置里配一个模型'
    if (chat.state.value === 'waiting_approval') return '等待你确认上面的写操作…'
    if (chat.busy.value) return '正在回答，可以随时停止'
    return '描述你的问题，或直接让 AI 去查（Enter 发送，Shift+Enter 换行）'
  })

  watch(
    () => chat.pending.value,
    (pending) => {
      if (!pending) return
      showHistory.value = false
      showContext.value = false
    },
  )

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
    showContext.value = false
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

  onMounted(async () => {
    await Promise.all([refreshProviders(), history.refresh()])
  })

  return {
    chat, history, router, showHistory, showContext, showSettings, draft, thread,
    draftInput, composing, historyModalWidth, needsSetup, headerModel, modelLabel,
    nodeLabel, visibleBanner, bannerActionLabel, latestTools, liveStatus, placeholder,
    providerState, providerMessage, ready, currentProvider, submit, fill, onKeydown,
    newChat, openHistory, removeHistory, decide, stopChat, goSettings, goLogin,
    afterModelSettings, openHistoryDrawer, openContextDrawer, closeDrawers, actOnBanner,
  }
}
