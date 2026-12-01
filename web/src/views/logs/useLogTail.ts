// One SSE tail per page. The server sends `event: lines` frames with
// {offset, lines}; offset is the file position to resume at, so pausing a file
// source and resuming appends only what was missed. Journal sources ignore the
// offset, so a resume re-reads the tail instead of pretending to resume.
import { ref } from 'vue'
import { tailUrl } from '../../api/logs'

export type TailState = 'idle' | 'connecting' | 'live' | 'paused' | 'error'

interface TailFrame {
  offset?: number
  lines?: string[]
}

const MAX_FAILURES = 3

export function useLogTail(maxLines = 500) {
  const lines = ref<string[]>([])
  const state = ref<TailState>('idle')
  const error = ref('')
  const lastOffset = ref(0)

  let source = ''
  let stream: EventSource | null = null
  let failures = 0
  let disposed = false

  function append(frame: TailFrame): void {
    if (typeof frame.offset === 'number' && frame.offset > 0) lastOffset.value = frame.offset
    const incoming = frame.lines ?? []
    if (!incoming.length) return
    lines.value.push(...incoming)
    if (lines.value.length > maxLines) {
      lines.value.splice(0, lines.value.length - maxLines)
    }
  }

  function close(): void {
    stream?.close()
    stream = null
  }

  function open(offset: number): void {
    if (!source || disposed) return
    close()
    state.value = 'connecting'
    error.value = ''
    failures = 0
    stream = new EventSource(tailUrl(source, offset))
    stream.addEventListener('lines', (event) => {
      try {
        append(JSON.parse((event as MessageEvent).data) as TailFrame)
        state.value = 'live'
        failures = 0
      } catch {
        error.value = '日志流返回了无法解析的数据帧'
      }
    })
    stream.onopen = () => {
      state.value = 'live'
      error.value = ''
      failures = 0
    }
    stream.onerror = () => {
      failures += 1
      state.value = 'error'
      error.value =
        failures >= MAX_FAILURES
          ? '日志流多次连接失败，请检查日志源或重新登录后重试'
          : '日志流已断开，正在重连…'
      if (failures >= MAX_FAILURES) close()
    }
  }

  function start(nextSource: string): void {
    close()
    source = nextSource
    lines.value = []
    lastOffset.value = 0
    error.value = ''
    state.value = 'idle'
    if (source) open(0)
  }

  function pause(): void {
    close()
    state.value = 'paused'
    error.value = ''
  }

  function resume(): void {
    if (!source || disposed) return
    if (lastOffset.value > 0) {
      open(lastOffset.value)
      return
    }
    lines.value = []
    open(0)
  }

  function clear(): void {
    lines.value = []
  }

  function reconnect(): void {
    if (!source || disposed) return
    lines.value = []
    lastOffset.value = 0
    open(0)
  }

  function dispose(): void {
    disposed = true
    close()
    state.value = 'idle'
  }

  return { lines, state, error, lastOffset, start, pause, resume, clear, reconnect, dispose }
}
