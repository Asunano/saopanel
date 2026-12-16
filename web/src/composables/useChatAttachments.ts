// The composer's attachment queue (P9-6). Module-scope on purpose: switching to
// settings and back must not abort an upload or drop a ready file.
//
// Each item is one of: uploading (with percent), ready (server id + node) or
// failed (retryable while the File is still in memory). Sending clears the queue;
// the ids travel with that one message.

import { computed, ref } from 'vue'
import {
  cancelAttachment,
  uploadAttachment,
  type AttachmentRef,
} from '../api/aiAttachments'
import type { ChatItem } from './useChatStream'

export type ComposerAttachmentStatus = 'uploading' | 'ready' | 'failed'

export interface ComposerAttachment {
  key: string
  /** Server id; empty until init answers. */
  id: string
  filename: string
  mime: string
  size: number
  status: ComposerAttachmentStatus
  percent: number
  nodeId: string
  error: string
  file?: File
  controller?: AbortController
}

const items = ref<ComposerAttachment[]>([])
let counter = 0

function nextKey(): string {
  counter += 1
  return `a${counter}`
}

const ready = computed(() => items.value.filter((item) => item.status === 'ready'))
const uploading = computed(() => items.value.filter((item) => item.status === 'uploading'))
const canSend = computed(() => items.value.every((item) => item.status !== 'uploading'))
const nodes = computed(() => {
  const out = new Set<string>()
  for (const item of ready.value) if (item.nodeId) out.add(item.nodeId)
  return [...out]
})

export function useChatAttachments() {
  // add uploads one file after another. Sequential on purpose: a first message
  // with two attachments must not mint two conversations, and the first answer
  // is what tells the panel which session the batch belongs to.
  async function add(files: FileList | File[], sessionId: () => string, adopt: (id: string) => void) {
    for (const file of Array.from(files)) {
      const item: ComposerAttachment = {
        key: nextKey(), id: '', filename: file.name, mime: file.type || 'application/octet-stream',
        size: file.size, status: 'uploading', percent: 0, nodeId: '', error: '', file,
      }
      items.value.push(item)
      // eslint-disable-next-line no-await-in-loop
      await run(item, sessionId, adopt)
    }
  }

  async function run(item: ComposerAttachment, sessionId: () => string, adopt: (id: string) => void) {
    const controller = new AbortController()
    item.controller = controller
    item.status = 'uploading'
    item.percent = 0
    item.error = ''
    try {
      const result = await uploadAttachment(
        item.file as File,
        sessionId(),
        (percent) => {
          item.percent = percent
        },
        controller.signal,
      )
      item.id = result.attachment.id
      item.nodeId = result.attachment.node_id
      item.size = result.attachment.size
      item.mime = result.attachment.mime
      item.percent = 100
      item.status = 'ready'
      item.file = undefined
      adopt(result.sessionId)
    } catch (error) {
      if (controller.signal.aborted) {
        removeByKey(item.key)
        return
      }
      item.status = 'failed'
      item.error = error instanceof Error ? error.message : '上传失败'
    } finally {
      item.controller = undefined
    }
  }

  async function retry(key: string, sessionId: () => string, adopt: (id: string) => void) {
    const item = items.value.find((one) => one.key === key)
    if (!item || item.status !== 'failed' || !item.file) return
    await run(item, sessionId, adopt)
  }

  // remove deletes a ready/failed item; a ready one also removes the node file
  // so the operator's "x" is not a lie about disk usage.
  async function remove(key: string) {
    const item = items.value.find((one) => one.key === key)
    if (!item) return
    if (item.status === 'uploading') {
      item.controller?.abort()
      if (item.id) void cancelAttachment(item.id).catch(() => undefined)
    } else if (item.id) {
      void cancelAttachment(item.id).catch(() => undefined)
    }
    removeByKey(key)
  }

  function removeByKey(key: string) {
    const index = items.value.findIndex((one) => one.key === key)
    if (index >= 0) items.value.splice(index, 1)
  }

  // take returns the ids for one message and empties the queue. The attachment
  // stays on the node until it expires or the conversation is deleted.
  function take(): { ids: string[]; refs: AttachmentRef[] } {
    const readyItems = ready.value.slice()
    const refs = readyItems.map((item) => ({
      id: item.id, filename: item.filename, mime: item.mime, size: item.size, node_id: item.nodeId,
    }))
    items.value = items.value.filter((item) => item.status !== 'ready')
    return { ids: refs.map((ref) => ref.id), refs }
  }

  function clear() {
    for (const item of items.value) {
      if (item.status === 'uploading') {
        item.controller?.abort()
        if (item.id) void cancelAttachment(item.id).catch(() => undefined)
      }
    }
    items.value = []
  }

  return { items, ready, uploading, canSend, nodes, add, retry, remove, take, clear }
}

/** attachmentsOf narrows a chat item's refs for rendering. */
export function attachmentsOf(item: ChatItem): AttachmentRef[] {
  return item.attachments ?? []
}
