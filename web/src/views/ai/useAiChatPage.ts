import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { reportError } from '../../components/ui'
import { updateModel, type Provider } from '../../api/ai'
import { useChatStream } from '../../composables/useChatStream'
import { useAiHistory } from '../../composables/useAiHistory'
import { useAiProviders } from '../../composables/useAiProviders'
import { currentNode, nodeState } from '../../composables/useNodeContext'
import { offlineBannerFor } from './offline'

export function useAiChatPage() {
  const {
    providers, providerState, providerMessage, ready, currentProvider, refreshProviders,
  } = useAiProviders()
  const chat = useChatStream(() => currentProvider.value?.id ?? '')
  const history = useAiHistory()
  const router = useRouter()
  const showHistory = ref(false)
  const showContext = ref(false)
  const showSettings = ref(false)
  const draft = ref('')
  const thread = ref<{ scrollToEnd: (force?: boolean) => void } | null>(null)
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
    if (!ready.value) return '先在「模型」里配一个模型'
    if (chat.state.value === 'waiting_approval') return '等待你确认上面的写操作…'
    if (chat.busy.value) return '正在回答，可以随时停止'
    return modelLabel.value ? `给 ${modelLabel.value} 发送消息` : '描述问题，或让 AI 去查…'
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

  onMounted(async () => {
    await Promise.all([refreshProviders(), history.refresh()])
  })

  return {
    chat, history, router, showHistory, showContext, showSettings, draft, thread,
    historyModalWidth, needsSetup, headerModel, modelLabel,
    nodeLabel, visibleBanner, bannerActionLabel, latestTools, liveStatus, placeholder,
    providerState, providerMessage, ready, providers, currentProvider, submit, fill,
    selectModel, setThinking, setEffort, newChat, openHistory, removeHistory, decide,
    stopChat, goSettings,
    goLogin, afterModelSettings, openHistoryDrawer, openContextDrawer, closeDrawers,
    actOnBanner,
  }
}
