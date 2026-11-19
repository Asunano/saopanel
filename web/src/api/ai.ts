// The AI endpoints, and the only place that talks to them.
//
// EventSource cannot POST, and both endpoints need a body (a message, an
// approval decision) plus an AbortSignal, so the stream is read from
// fetch's ReadableStream and framed by hand. One parser, two methods.
//
// A non-2xx answer arrives as JSON (503 ai_unavailable, 409
// provider_not_configured, 422 args_invalid) and is thrown as AiRequestError so
// the view can show a banner instead of an empty answer.

export interface AiEvent {
  name: string
  data: Record<string, unknown>
}

export class AiRequestError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message)
  }
}

/** One request, streamed. Yields every SSE frame until the server closes. */
async function* stream(path: string, body: unknown, signal?: AbortSignal): AsyncGenerator<AiEvent> {
  const response = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  })
  if (!response.ok) throw await failure(response)
  if (!response.body) throw new AiRequestError(response.status, 'no_stream', '响应没有可读取的流')

  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      let cut = buffer.indexOf('\n\n')
      while (cut >= 0) {
        const frame = parseFrame(buffer.slice(0, cut))
        buffer = buffer.slice(cut + 2)
        if (frame) yield frame
        cut = buffer.indexOf('\n\n')
      }
    }
  } finally {
    reader.releaseLock()
  }
}

function parseFrame(raw: string): AiEvent | null {
  let name = 'message'
  const data: string[] = []
  for (const line of raw.split('\n')) {
    if (line.startsWith(':')) continue // heartbeat comment
    if (line.startsWith('event: ')) name = line.slice(7).trim()
    else if (line.startsWith('data: ')) data.push(line.slice(6))
  }
  if (data.length === 0) return null
  try {
    return { name, data: JSON.parse(data.join('\n')) as Record<string, unknown> }
  } catch {
    return { name, data: { raw: data.join('\n') } }
  }
}

async function failure(response: Response): Promise<AiRequestError> {
  let code = `http_${response.status}`
  let message = response.statusText || '请求失败'
  try {
    const body = (await response.json()) as { error?: { code?: string; msg?: string } }
    if (body.error?.code) code = body.error.code
    if (body.error?.msg) message = body.error.msg
  } catch {
    // A proxy answered with HTML; the status is all we have.
  }
  return new AiRequestError(response.status, code, message)
}

/** Start (or continue) a conversation. */
export function startChat(message: string, sessionId: string | undefined, signal?: AbortSignal) {
  return stream('/api/ai/chat', { message, session_id: sessionId }, signal)
}

/** Answer a pending approval; the same stream continues the turn. */
export function approve(approvalId: string, decision: 'approve' | 'deny', signal?: AbortSignal) {
  return stream('/api/ai/approve', { approval_id: approvalId, decision }, signal)
}
