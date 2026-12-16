// One container log view: a follow SSE stream with bounded display, a snapshot
// fallback for a backend without the stream route, and the plain-text download.
// The server demultiplexes stdout and stderr, so a line keeps its channel and
// the view can mark stderr without guessing from the text.
//
// The follow stream resumes instead of restarting. Every line carries the
// daemon's RFC3339Nano timestamp (the view always asks timestamps=1 and strips
// the prefix when the operator turned timestamps off), so a pause or a dropped
// connection reconnects with ?since=<last timestamp>. The agent replays from
// that point; the view drops the one boundary line the inclusive cursor
// repeats, then appends only what it had not rendered. Without a cursor (a
// stream that never produced a line) resuming uses tail=0, which can leave a
// gap but cannot duplicate anything; that is the documented fallback.
//
// A stream that ends in `event: end` is the container exiting: the view stops.
// Any other close (proxy idle timeout, network error, `event: error`) retries
// with a bounded exponential backoff, unless the operator paused, closed the
// follow or closed the modal.

import { computed, onBeforeUnmount, ref } from 'vue'
import { containerLogsStreamUrl, describeDockerError, getContainerLogs } from '../../api/docker'
import {
  MAX_RECONNECTS,
  isRepeatedBoundary,
  reconnectDelay,
  splitLogTimestamp,
} from './logStream'

export interface ContainerLogLine {
  stream: 'stdout' | 'stderr'
  text: string
  /** Daemon timestamp, kept even when the view hides the prefix. */
  ts?: string
  truncated?: boolean
}

export type ContainerLogState =
  | 'idle'
  | 'connecting'
  | 'live'
  | 'reconnecting'
  | 'paused'
  | 'ended'
  | 'error'
  | 'snapshot'

// A display cap, not a server one: the agent bounds each frame, the panel
// bounds the browser's memory.
const MAX_LINES = 2000
const MAX_CHARS = 512 * 1024

export class LogStreamUnsupportedError extends Error {}

export interface StreamOptions {
  tail: number
  timestamps: boolean
  append?: boolean
  /** Resume after the line with this daemon timestamp (exclusive dedupe). */
  since?: string
}

type StreamOutcome = 'ended' | 'error' | 'closed' | 'aborted' | 'fatal'
type FrameOutcome = 'log' | 'ignore' | 'end' | 'error'

export function useContainerLogs() {
  const lines = ref<ContainerLogLine[]>([])
  const state = ref<ContainerLogState>('idle')
  const error = ref('')
  const dropped = ref(0)
  const truncated = ref(false)
  const streamSupported = ref(true)
  // Every line this view ever rendered, including the ones the display cap
  // already dropped. A watcher must use this, not lines.length: once the cap
  // is reached the length stays constant while the buffer keeps turning over.
  const received = ref(0)
  // The last daemon timestamp this view rendered. Reconnect/pause sends it as
  // ?since=; empty means "no cursor yet" (start from the live edge).
  const cursor = ref('')
  const bytes = computed(() => lines.value.reduce((sum, line) => sum + line.text.length + 1, 0))

  let chars = 0
  let controller: AbortController | null = null
  let generation = 0
  let retryTimer: ReturnType<typeof setTimeout> | null = null
  let retryResolve: (() => void) | null = null
  let retryAttempt = 0
  // active survives pause (resume needs the id and the timestamp preference);
  // stop() clears it when the view is closed or follow is turned off.
  let active: { id: string; showTimestamps: boolean } | null = null

  function resetBuffer(): void {
    lines.value = []
    chars = 0
    dropped.value = 0
    received.value = 0
    truncated.value = false
  }

  function append(incoming: ContainerLogLine[], dedupe: boolean): void {
    if (!incoming.length) return
    for (const line of incoming) {
      if (dedupe) {
        dedupe = false
        if (isRepeatedBoundary(lines.value[lines.value.length - 1], line)) continue
      }
      lines.value.push(line)
      chars += line.text.length + 1
      received.value += 1
      if (line.ts) cursor.value = line.ts
    }
    while (lines.value.length > MAX_LINES || (chars > MAX_CHARS && lines.value.length > 1)) {
      const removed = lines.value.shift()
      if (!removed) break
      chars -= removed.text.length + 1
      dropped.value += 1
    }
  }

  function abort(): void {
    controller?.abort()
    controller = null
  }

  function newController(): AbortController {
    abort()
    controller = new AbortController()
    return controller
  }

  function cancelRetry(): void {
    if (retryTimer) clearTimeout(retryTimer)
    retryTimer = null
    const resolve = retryResolve
    retryResolve = null
    resolve?.()
  }

  function stop(next: ContainerLogState = 'idle'): void {
    abort()
    generation += 1
    cancelRetry()
    active = null
    state.value = next
  }

  // pause keeps the session: only the socket and any pending retry go away.
  function pause(): void {
    if (!active) return
    abort()
    generation += 1
    cancelRetry()
    state.value = 'paused'
  }

  async function start(id: string, opts: StreamOptions): Promise<void> {
    cancelRetry()
    abort()
    generation += 1
    const generationAtStart = generation
    if (!opts.append) {
      resetBuffer()
      cursor.value = opts.since ?? ''
    }
    error.value = ''
    state.value = opts.append ? 'reconnecting' : 'connecting'
    active = { id, showTimestamps: opts.timestamps }
    retryAttempt = 0
    const showTimestamps = opts.timestamps
    let tail = opts.tail
    let since = opts.since ?? ''
    let dedupe = !!opts.append && !!since
    for (;;) {
      if (generationAtStart !== generation) return
      const current = newController()
      const outcome = await connect(current, generationAtStart, id, tail, since, showTimestamps, dedupe)
      if (generationAtStart !== generation || outcome === 'aborted') return
      if (outcome === 'ended') {
        state.value = 'ended'
        return
      }
      if (outcome === 'fatal') {
        state.value = 'error'
        throw new Error(error.value)
      }
      if (retryAttempt >= MAX_RECONNECTS) {
        state.value = 'error'
        if (!error.value) error.value = '日志流已断开，自动重连失败'
        return
      }
      state.value = 'reconnecting'
      const delay = reconnectDelay(retryAttempt)
      retryAttempt += 1
      await waitRetry(delay)
      if (generationAtStart !== generation) return
      tail = 0
      since = cursor.value
      dedupe = !!since
    }
  }

  async function resume(): Promise<void> {
    const session = active
    if (!session) return
    await start(session.id, {
      tail: 0,
      timestamps: session.showTimestamps,
      append: true,
      since: cursor.value || undefined,
    })
  }

  // connect opens one SSE response and consumes it. Unsupported is fatal and
  // asks the modal for its snapshot fallback; a 4xx (other than 429) is a
  // policy/argument failure that retrying cannot fix. Everything else is a
  // close the reconnect loop owns.
  async function connect(
    current: AbortController,
    generationAtStart: number,
    id: string,
    tail: number,
    since: string,
    showTimestamps: boolean,
    dedupe: boolean,
  ): Promise<StreamOutcome> {
    let response: Response
    try {
      response = await fetch(
        containerLogsStreamUrl(id, {
          tail,
          // Always ask for timestamps: the prefix is the resume cursor. It is
          // stripped from the rendered text when showTimestamps is false.
          timestamps: true,
          follow: true,
          since: since || undefined,
        }),
        {
          headers: { Accept: 'text/event-stream' },
          credentials: 'same-origin',
          signal: current.signal,
        },
      )
    } catch (e) {
      if (current.signal.aborted || generationAtStart !== generation) return 'aborted'
      error.value = describeDockerError(e)
      return 'closed'
    }
    if (!response.ok) {
      const failure = await readFailure(response)
      if (current.signal.aborted || generationAtStart !== generation) return 'aborted'
      if (isUnsupported(response.status, failure.code)) {
        streamSupported.value = false
        throw new LogStreamUnsupportedError(failure.message)
      }
      error.value = `${failure.code}: ${failure.message}`
      if (response.status >= 400 && response.status < 500 && response.status !== 429) {
        return 'fatal'
      }
      return 'closed'
    }
    if (!response.body) {
      error.value = '日志流没有可读取的响应体'
      return 'closed'
    }
    state.value = 'live'
    error.value = ''
    return consume(response.body, generationAtStart, current, showTimestamps, dedupe)
  }

  async function consume(
    body: ReadableStream<Uint8Array>,
    generationAtStart: number,
    current: AbortController,
    showTimestamps: boolean,
    dedupe: boolean,
  ): Promise<StreamOutcome> {
    const reader = body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    try {
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        if (generationAtStart !== generation) return 'aborted'
        buffer += decoder.decode(value, { stream: true })
        let cut = buffer.indexOf('\n\n')
        while (cut >= 0) {
          const frame = buffer.slice(0, cut)
          buffer = buffer.slice(cut + 2)
          const outcome = handleFrame(frame, showTimestamps, dedupe)
          dedupe = false
          if (outcome === 'end') return 'ended'
          if (outcome === 'error') return 'error'
          cut = buffer.indexOf('\n\n')
        }
      }
      return 'closed'
    } catch (e) {
      if (current.signal.aborted || generationAtStart !== generation) return 'aborted'
      error.value = describeDockerError(e)
      return 'error'
    } finally {
      reader.releaseLock()
    }
  }

  function handleFrame(raw: string, showTimestamps: boolean, dedupe: boolean): FrameOutcome {
    let event = 'message'
    const data: string[] = []
    for (const line of raw.split('\n')) {
      if (line.startsWith(':')) continue
      if (line.startsWith('event: ')) event = line.slice(7).trim()
      else if (line.startsWith('data: ')) data.push(line.slice(6))
    }
    if (event === 'end') {
      state.value = 'ended'
      return 'end'
    }
    if (event === 'error') {
      const payload = parse(data.join('\n'))
      state.value = 'error'
      error.value = formatError(payload)
      return 'error'
    }
    if (event !== 'log' || !data.length) return 'ignore'
    const payload = parse(data.join('\n'))
    if (!payload || typeof payload.line !== 'string') return 'ignore'
    const line = toLogLine(payload, showTimestamps)
    append([line], dedupe)
    // A rendered line proves the reconnect worked; the next failure starts a
    // fresh backoff budget instead of inheriting an old one.
    retryAttempt = 0
    return 'log'
  }

  async function loadSnapshot(id: string, tail: number, timestamps: boolean): Promise<void> {
    abort()
    generation += 1
    active = null
    const generationAtStart = generation
    const request = newController()
    resetBuffer()
    cursor.value = ''
    error.value = ''
    state.value = 'connecting'
    try {
      const result = await getContainerLogs(id, tail, timestamps)
      if (generationAtStart !== generation) return
      const rows = result.logs ? result.logs.split('\n') : []
      if (rows.length && rows[rows.length - 1] === '') rows.pop()
      append(rows.map((text) => ({ stream: 'stdout' as const, text })), false)
      truncated.value = result.truncated
      state.value = 'snapshot'
    } catch (e) {
      if (request.signal.aborted || generationAtStart !== generation) return
      state.value = 'error'
      error.value = describeDockerError(e)
    } finally {
      if (controller === request) controller = null
    }
  }

  function clear(): void {
    resetBuffer()
    cursor.value = ''
    error.value = ''
    if (state.value === 'ended' || state.value === 'error') state.value = 'idle'
  }

  function download(name: string): void {
    const text = lines.value
      .map((line) => (line.stream === 'stderr' ? `[stderr] ${line.text}` : line.text))
      .join('\n')
    const blob = new Blob([text ? `${text}\n` : ''], { type: 'text/plain;charset=utf-8' })
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = `${name || 'container'}-logs-${new Date().toISOString().replace(/[:.]/g, '-')}.log`
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 0)
  }

  function waitRetry(ms: number): Promise<void> {
    return new Promise((resolve) => {
      retryResolve = resolve
      retryTimer = setTimeout(() => {
        retryTimer = null
        retryResolve = null
        resolve()
      }, ms)
    })
  }

  onBeforeUnmount(() => {
    stop('idle')
  })

  return {
    lines,
    state,
    error,
    dropped,
    received,
    truncated,
    bytes,
    cursor,
    streamSupported,
    start,
    resume,
    loadSnapshot,
    pause,
    stop,
    clear,
    download,
  }
}

function toLogLine(payload: Record<string, unknown>, showTimestamps: boolean): ContainerLogLine {
  const raw = typeof payload.line === 'string' ? payload.line : ''
  const split = splitLogTimestamp(raw)
  const ts = typeof payload.ts === 'string' && payload.ts ? payload.ts : split.ts
  return {
    stream: payload.stream === 'stderr' ? 'stderr' : 'stdout',
    text: showTimestamps ? raw : split.text,
    ts: ts || undefined,
    truncated: payload.truncated === true,
  }
}

async function readFailure(response: Response): Promise<{ code: string; message: string }> {
  try {
    const body = (await response.json()) as { error?: { code?: string; message?: string } }
    return {
      code: body.error?.code ?? `http_${response.status}`,
      message: body.error?.message ?? `HTTP ${response.status}`,
    }
  } catch {
    return { code: `http_${response.status}`, message: `HTTP ${response.status}` }
  }
}

function isUnsupported(status: number, code: string): boolean {
  // A 404 for the route itself means an older backend; a 404 for the container
  // is a real error and must reach the operator. The BFF/agent code tells them
  // apart, so the status alone is not enough.
  if (status === 405 || status === 501) return true
  return code === 'docker_unsupported' || code === 'not_found' || code === 'method_not_allowed'
}

function parse(raw: string): Record<string, unknown> | null {
  try {
    return JSON.parse(raw) as Record<string, unknown>
  } catch {
    return null
  }
}

function formatError(payload: Record<string, unknown> | null): string {
  if (!payload) return '日志流返回了无法解析的错误'
  const code = typeof payload.code === 'string' ? payload.code : 'docker_error'
  const message = typeof payload.message === 'string' ? payload.message : '日志流已中断'
  return `${code}: ${message}`
}
