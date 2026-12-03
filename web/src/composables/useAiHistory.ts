// Durable chat history for the assistant page. The server owns the title and
// timestamps; this composable owns the sidebar list and the save-on-terminal
// call. Keeping it separate from useChatStream means a failed history request
// never touches a live answer.

import { ref } from 'vue'
import {
  deleteConversation,
  getConversation,
  listConversations,
  saveConversation,
  type ConversationDetail,
  type ConversationSummary,
} from '../api/ai'
import type { ChatItem } from './useChatStream'

const conversations = ref<ConversationSummary[]>([])
const loading = ref(false)
const error = ref('')
const activeId = ref('')

let refreshing: Promise<void> | null = null

function titleOf(items: ChatItem[]): string {
  const first = items.find((item) => item.role === 'user' && item.text.trim())
  if (!first) return '新对话'
  const text = first.text.replace(/\s+/g, ' ').trim()
  return text.length > 48 ? `${text.slice(0, 48)}…` : text
}

// compact keeps one save under the server's 768KB limit. It drops the oldest
// items first; the newest answer is what a person reopens for.
function compact(items: ChatItem[]): ChatItem[] {
  let out = items.slice(-120).map((item) => ({ ...item }))
  while (out.length > 1 && JSON.stringify(out).length > 700 * 1024) out = out.slice(1)
  return out
}

async function refresh(): Promise<void> {
  if (refreshing) return refreshing
  loading.value = true
  error.value = ''
  refreshing = (async () => {
    try {
      conversations.value = await listConversations(50)
    } catch (err) {
      error.value = err instanceof Error ? err.message : '读取历史对话失败'
    } finally {
      loading.value = false
      refreshing = null
    }
  })()
  return refreshing
}

async function save(sessionId: string, items: ChatItem[], model: string, provider: string) {
  if (!sessionId || items.length === 0) return
  const trimmed = compact(items)
  try {
    await saveConversation(sessionId, {
      title: titleOf(items),
      model,
      provider,
      items: trimmed.map((item) => ({
        id: item.id,
        role: item.role,
        text: item.text,
        startedAt: item.startedAt,
        endedAt: item.endedAt,
        cardId: item.cardId,
        callId: item.callId,
        name: item.name,
        args: item.args,
        argsBytes: item.argsBytes,
        argsTruncated: item.argsTruncated,
        risk: item.risk,
        status: item.status,
      })),
    })
    activeId.value = sessionId
    await refresh()
  } catch (err) {
    // Saving is best effort: the answer is already in front of the operator.
    error.value = err instanceof Error ? err.message : '保存历史对话失败'
  }
}

async function open(id: string): Promise<ConversationDetail | null> {
  error.value = ''
  try {
    const conversation = await getConversation(id)
    activeId.value = id
    return conversation
  } catch (err) {
    error.value = err instanceof Error ? err.message : '打开历史对话失败'
    return null
  }
}

async function remove(id: string): Promise<boolean> {
  try {
    await deleteConversation(id)
    if (activeId.value === id) activeId.value = ''
    await refresh()
    return true
  } catch (err) {
    error.value = err instanceof Error ? err.message : '删除历史对话失败'
    return false
  }
}

function resetActive(): void {
  activeId.value = ''
  error.value = ''
}

export function useAiHistory() {
  return {
    conversations,
    loading,
    error,
    activeId,
    refresh,
    save,
    open,
    remove,
    resetActive,
  }
}
