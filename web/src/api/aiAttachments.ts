// P9-6 chat attachments: the browser half of the chunked upload.
//
// The file never enters the chat body. init asks the panel to create the
// attachment on the node, chunks are streamed straight to the pinned node, and
// complete returns the metadata row. A message then carries `attachment_ids`.
//
// The upload is pinned to the node the composer started on: the panel returns
// node_id, and a later turn on another node is refused with a clear error rather
// than reading a path that does not exist there.

import { ApiError, notifyUnauthorized, request } from '../api'
import { activeNodeId } from '../composables/useNodeContext'

export interface AiAttachment {
  id: string
  session_id: string
  node_id: string
  filename: string
  mime: string
  size: number
  sha256: string
  storage_path: string
  status: 'uploading' | 'ready'
  upload_id?: string
  created_by: string
  created_at: number
  updated_at: number
  expires_at: number
}

/** AttachmentRef is what a chat item keeps: enough to render the chip. */
export interface AttachmentRef {
  id: string
  filename: string
  mime: string
  size: number
  node_id?: string
}

interface ChunkAnswer {
  ok?: boolean
  error?: { code?: string; message?: string; msg?: string }
}

interface AttachmentInit {
  session_id: string
  attachment: AiAttachment
  upload_id: string
  chunk_size: number
  chunks: number
}

export interface UploadResult {
  attachment: AiAttachment
  sessionId: string
}

/** initAttachment creates the node-side directory and the upload session. */
async function initAttachment(
  file: File,
  sessionId: string,
  signal?: AbortSignal,
): Promise<{ sessionId: string; init: AttachmentInit }> {
  const body = await request<{
    session_id: string
    attachment: AiAttachment
    upload_id: string
    chunk_size: number
    chunks: number
  }>(
    '/api/ai/attachments',
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        session_id: sessionId || undefined,
        node_id: activeNodeId() || undefined,
        filename: file.name,
        mime: file.type || 'application/octet-stream',
        size: file.size,
      }),
      signal,
    },
    30_000,
  )
  return { sessionId: body.session_id, init: body }
}

/** putChunk sends one index, retrying once on a transport/5xx failure. */
async function putChunk(
  id: string,
  index: number,
  blob: Blob,
  onProgress: (loaded: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  let lastError: unknown = null
  for (let attempt = 0; attempt < 2; attempt += 1) {
    try {
      await putChunkOnce(id, index, blob, onProgress, signal)
      return
    } catch (error) {
      lastError = error
      if (signal?.aborted) throw error
      if (error instanceof ApiError && error.status !== 0 && error.status < 500) throw error
    }
  }
  throw lastError ?? new ApiError(0, 'network_error', '上传分片失败')
}

function putChunkOnce(
  id: string,
  index: number,
  blob: Blob,
  onProgress: (loaded: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal?.aborted) {
      reject(new ApiError(0, 'cancelled', '已取消上传'))
      return
    }
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', `/api/ai/attachments/${encodeURIComponent(id)}/chunks/${index}`)
    xhr.withCredentials = true
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    const onAbort = () => xhr.abort()
    signal?.addEventListener('abort', onAbort, { once: true })
    const cleanup = () => signal?.removeEventListener('abort', onAbort)
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(event.loaded)
    }
    xhr.onabort = () => {
      cleanup()
      reject(new ApiError(0, 'cancelled', '已取消上传'))
    }
    xhr.onerror = () => {
      cleanup()
      reject(new ApiError(0, 'network_error', '上传连接中断'))
    }
    xhr.onload = () => {
      cleanup()
      if (xhr.status === 401) {
        notifyUnauthorized()
        reject(new ApiError(401, 'unauthenticated', 'login required'))
        return
      }
      let body: ChunkAnswer | null = null
      try {
        body = JSON.parse(xhr.responseText) as ChunkAnswer
      } catch {
        body = null
      }
      if (xhr.status >= 200 && xhr.status < 300 && body?.ok) {
        resolve()
        return
      }
      reject(
        new ApiError(
          xhr.status,
          body?.error?.code ?? 'internal',
          body?.error?.message ?? body?.error?.msg ?? `上传分片失败（HTTP ${xhr.status}）`,
        ),
      )
    }
    xhr.send(blob)
  })
}

/** uploadAttachment runs init → chunks → complete; cancel removes the session. */
export async function uploadAttachment(
  file: File,
  sessionId: string,
  onProgress?: (percent: number) => void,
  signal?: AbortSignal,
): Promise<UploadResult> {
  const { sessionId: adopted, init } = await initAttachment(file, sessionId, signal)
  try {
    for (let index = 0; index < init.chunks; index += 1) {
      if (signal?.aborted) throw new ApiError(0, 'cancelled', '已取消上传')
      const start = index * init.chunk_size
      const end = Math.min(start + init.chunk_size, file.size)
      await putChunk(
        init.attachment.id,
        index,
        file.slice(start, end),
        (loaded) => {
          if (!onProgress || file.size <= 0) return
          onProgress(Math.min(99, Math.round(((start + loaded) / file.size) * 100)))
        },
        signal,
      )
    }
    const done = await request<{ attachment: AiAttachment }>(
      `/api/ai/attachments/${encodeURIComponent(init.attachment.id)}/complete`,
      { method: 'POST', signal },
      60_000,
    )
    onProgress?.(100)
    return { attachment: done.attachment, sessionId: adopted }
  } catch (error) {
    // A session that stopped holds staging space until its 24h expiry; cancel it
    // on every terminal path. A cancel of a committed session is a harmless 404.
    void cancelAttachment(init.attachment.id)
    throw error
  }
}

/** cancelAttachment deletes a pending or ready attachment (and its node file). */
export async function cancelAttachment(id: string): Promise<void> {
  await request<unknown>(`/api/ai/attachments/${encodeURIComponent(id)}`, { method: 'DELETE' }, 30_000)
}

/** listAttachments returns a conversation's attachments, oldest first. */
export async function listAttachments(sessionId: string): Promise<AiAttachment[]> {
  const body = await request<{ attachments?: AiAttachment[] }>(
    `/api/ai/conversations/${encodeURIComponent(sessionId)}/attachments`,
    {},
    15_000,
  )
  return body.attachments ?? []
}

/** toRef narrows a row to the chip shape a user bubble keeps. */
export function toRef(a: AiAttachment): AttachmentRef {
  return { id: a.id, filename: a.filename, mime: a.mime, size: a.size, node_id: a.node_id }
}

/** formatBytes renders a size for the chip; 0 is an empty file, not unknown. */
export function formatBytes(size: number): string {
  if (!Number.isFinite(size) || size < 0) return '—'
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  if (size < 1024 * 1024 * 1024) return `${(size / 1024 / 1024).toFixed(1)} MB`
  return `${(size / 1024 / 1024 / 1024).toFixed(2)} GB`
}
