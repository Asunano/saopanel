// Durable chat history for the assistant page. The server owns the title and
// timestamps; this composable owns the sidebar list and the save-on-terminal
// call. Keeping it separate from useChatStream means a failed history request
// never touches a live answer.

import { ref } from 'vue'
import {
  AiRequestError,
  conflictUpdatedAt,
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
// The updated_at this tab loaded. It travels back as `base_updated_at` so a
// second tab's save is a 409 instead of a silent overwrite.
const baseUpdatedAt = ref(0)
// Set when the server refused a save as stale; the page turns it into a toast.
const conflict = ref('')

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

// uniqueCardIds renumbers a repeated card id before it reaches the server. A
// wire card id is only unique inside one loop session, so a transcript that
// spans a session restart can hold two tool cards with the same cardId; saving
// both makes the stored transcript ambiguous when it is reopened. Pure, so the
// collision is testable without a browser.
export function uniqueCardIds<T extends { role: string; cardId?: string }>(
  items: readonly T[],
): T[] {
  const seen = new Set<string>()
  return items.map((item) => {
    const cardId = item.cardId
    if (item.role !== 'tool' || !cardId) return item
    if (!seen.has(cardId)) {
      seen.add(cardId)
      return item
    }
    let n = 2
    let next = `${cardId}~dup${n}`
    while (seen.has(next)) {
      n += 1
      next = `${cardId}~dup${n}`
    }
    seen.add(next)
    return { ...item, cardId: next }
  })
}

// The server stores one item per bubble and refuses a transcript whose tool
// card has no name or call id, or whose text is longer than 64 KiB runes
// (internal/modules/ai/history_http.go, normalizeHistoryItems). One such card
// fails the whole PUT, so the browser drops what cannot be stored and clamps
// the oversized text instead of losing the whole conversation.
const MAX_ITEM_RUNES = 64 * 1024

function clampText(text: string): string {
  if (!text) return text
  const runes = [...text]
  if (runes.length <= MAX_ITEM_RUNES) return text
  console.warn(`[ai] clamped a transcript item to ${MAX_ITEM_RUNES} runes before saving`)
  return runes.slice(0, MAX_ITEM_RUNES).join('')
}

// saveableItems is the last gate before the PUT: it removes the cards the
// server would reject and clamps the text it would refuse. Pure, so the rule
// is testable without a browser.
export function saveableItems<T extends { role: string; text: string; name?: string; callId?: string }>(
  items: readonly T[],
): T[] {
  const out: T[] = []
  for (const item of items) {
    if (item.role === 'tool' && (!item.name?.trim() || !item.callId?.trim())) {
      console.warn(
        `[ai] dropped an unstorable tool card from the saved transcript: ${item.name || item.callId || '(unnamed)'}`,
      )
      continue
    }
    out.push({ ...item, text: clampText(item.text) })
  }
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

// save writes the whole transcript for a session. The caller owns "when": only
// a live turn that reached done saves, so restoring history never rewrites the
// server's draft with a browser snapshot. It reports whether the server took
// the transcript, so the caller can retry a failed save.
async function save(
  sessionId: string,
  items: ChatItem[],
  model: string,
  provider: string,
  accessMode = '',
): Promise<boolean> {
  if (!sessionId || items.length === 0) return false
  const trimmed = uniqueCardIds(saveableItems(compact(items)))
  try {
    const stored = await saveConversation(sessionId, {
      title: titleOf(items),
      model,
      provider,
      ...(accessMode ? { access_mode: accessMode } : {}),
      ...(baseUpdatedAt.value > 0 ? { base_updated_at: baseUpdatedAt.value } : {}),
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
        attachments: item.attachments,
      })),
    })
    activeId.value = sessionId
    conflict.value = ''
    // The saved row names the version this tab now holds, so the next save
    // compares against it instead of a stale base.
    const savedAt = Number(stored?.updated_at) || 0
    if (savedAt > 0) baseUpdatedAt.value = savedAt
    await refresh()
    if (savedAt <= 0) {
      const summary = conversations.value.find((item) => item.id === sessionId)
      if (summary) baseUpdatedAt.value = Number(summary.updated_at) || baseUpdatedAt.value
    }
    return true
  } catch (err) {
    if (err instanceof AiRequestError && err.code === 'conversation_conflict') {
      // Another tab won the race. Never retry blindly: re-read the server's
      // version (its updated_at is the one that counts) and let the operator
      // see what changed.
      const reported = conflictUpdatedAt(err)
      try {
        const latest = await getConversation(sessionId)
        baseUpdatedAt.value = Number(latest.updated_at) || reported || 0
      } catch {
        if (reported) baseUpdatedAt.value = reported
      }
      await refresh()
      conflict.value = '该对话已被其他标签页更新，已重新读取最新内容'
      return false
    }
    // Saving is best effort: the answer is already in front of the operator.
    error.value = err instanceof Error ? err.message : '保存历史对话失败'
    return false
  }
}

async function open(id: string): Promise<ConversationDetail | null> {
  error.value = ''
  try {
    const conversation = await getConversation(id)
    activeId.value = id
    baseUpdatedAt.value = Number(conversation.updated_at) || 0
    conflict.value = ''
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
  baseUpdatedAt.value = 0
  conflict.value = ''
}

/** The page shows the conflict once, then clears it. */
function consumeConflict(): string {
  const message = conflict.value
  conflict.value = ''
  return message
}

export function useAiHistory() {
  return {
    conversations,
    loading,
    error,
    activeId,
    conflict,
    baseUpdatedAt,
    refresh,
    save,
    open,
    remove,
    resetActive,
    consumeConflict,
  }
}
