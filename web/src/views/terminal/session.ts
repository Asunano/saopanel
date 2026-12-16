import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '../../api'
import {
  appendTerminal,
  decodeBase64,
  encodeBase64,
  keySequence,
} from './input'
import { terminalWSPath } from './paths'

export type Status = 'idle' | 'connecting' | 'connected' | 'closed' | 'error'

export interface OpenedFrame {
  type: 'opened'
  user: string
  root: boolean
  shell: string
  cols: number
  rows: number
  /** Set for a container session; empty for the host shell. */
  target?: string
  /** Resolved host working directory; empty for a container session. */
  cwd?: string
}

export interface ServerFrame {
  type: string
  data?: string
  target?: string
  code?: string
  message?: string
  reason?: string
  exit_code?: number
  user?: string
  shell?: string
  root?: boolean
  cwd?: string
  cols?: number
  rows?: number
}

export function reasonText(reason?: string): string {
  switch (reason) {
    case 'idle_timeout':
      return '空闲 10 分钟自动断开'
    case 'lifetime_timeout':
      return '达到 30 分钟会话上限'
    case 'client_closed':
      return '你已断开'
    case 'browser_disconnected':
      return '页面连接已关闭'
    case 'node_offline':
    case 'link_closed':
      return '节点 agent 已离线'
    case 'terminal_backpressure':
      return '输出积压超过 256KB'
    case '':
    case undefined:
      return '会话已结束'
    default:
      return `会话已结束：${reason}`
  }
}

export interface SessionTicket {
  ticket: string
  ws_path: string
}

/**
 * The ticket source. The host terminal asks the terminal module; a container
 * terminal asks the docker module, which checks the allowlist first.
 */
export type SessionOpener = () => Promise<SessionTicket>

export function useTerminalSession(opener?: SessionOpener) {
  const status = ref<Status>('idle')
  const error = ref('')
  const notice = ref('')
  const output = ref('')
  const opened = ref<OpenedFrame | null>(null)
  const cols = ref(80)
  const rows = ref(24)
  const outputEl = ref<HTMLElement | null>(null)
  const inputEl = ref<HTMLTextAreaElement | null>(null)

  let ws: WebSocket | null = null
  let observer: ResizeObserver | null = null
  let resizeTimer: number | undefined
  let unmounted = false
  let composing = false

  const statusText = computed(() => {
    switch (status.value) {
      case 'connecting':
        return '连接中'
      case 'connected':
        return '已连接'
      case 'closed':
        return '已断开'
      case 'error':
        return '失败'
      default:
        return '未连接'
    }
  })

  const statusColor = computed(() => {
    if (status.value === 'connected') return 'green'
    if (status.value === 'error') return 'red'
    if (status.value === 'connecting') return 'orange'
    return 'gray'
  })

  const sessionLine = computed(() => {
    const o = opened.value
    if (!o) return '尚未建立会话'
    const host = o.target || 'node'
    const where = o.cwd && !o.target ? `${host}:${o.cwd}` : host
    return `${o.user}@${where} · ${o.shell} · ${o.cols}×${o.rows}`
  })

  const atLogin = computed(() => status.value === 'idle' && !output.value)

  function closeSocket() {
    if (ws) {
      ws.onopen = null
      ws.onmessage = null
      ws.onerror = null
      ws.onclose = null
      try {
        ws.close()
      } catch {
        // already closed
      }
    }
    ws = null
  }

  async function connect() {
    if (status.value === 'connecting' || status.value === 'connected') return
    closeSocket()
    status.value = 'connecting'
    error.value = ''
    notice.value = ''
    output.value = ''
    opened.value = null
    try {
      const ticket = opener ? await opener() : await api.terminalSession()
      if (unmounted) return
      openSocket(terminalWSPath(ticket.ws_path), ticket.ticket)
    } catch (e) {
      status.value = 'error'
      error.value = e instanceof Error ? e.message : '无法创建终端票据'
    }
  }

  function openSocket(path: string, ticket: string) {
    const scheme = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    const url = `${scheme}//${window.location.host}${path}?ticket=${encodeURIComponent(ticket)}`
    const socket = new WebSocket(url)
    ws = socket
    socket.onopen = () => sendResize()
    socket.onmessage = (event) => onServerFrame(String(event.data))
    socket.onerror = () => {
      if (status.value === 'connecting') {
        status.value = 'error'
        error.value = 'WebSocket 连接失败'
      }
    }
    socket.onclose = () => {
      if (status.value === 'connected' || status.value === 'connecting') {
        status.value = 'closed'
        notice.value = reasonText('browser_disconnected')
      }
      ws = null
    }
  }

  function onServerFrame(raw: string) {
    let frame: ServerFrame
    try {
      frame = JSON.parse(raw) as ServerFrame
    } catch {
      return
    }
    if (frame.type === 'opened') {
      opened.value = {
        type: 'opened',
        user: frame.user ?? 'unknown',
        root: Boolean(frame.root),
        shell: frame.shell ?? 'shell',
        cols: frame.cols ?? cols.value,
        rows: frame.rows ?? rows.value,
        target: frame.target ?? '',
        cwd: frame.cwd ?? '',
      }
      status.value = 'connected'
      focusTerminal()
      sendResize()
      return
    }
    if (frame.type === 'output' && frame.data) {
      output.value = appendTerminal(output.value, decodeBase64(frame.data))
      scrollToBottom()
      return
    }
    if (frame.type === 'exit') {
      status.value = 'closed'
      notice.value = reasonText(frame.reason)
      closeSocket()
      return
    }
    if (frame.type === 'error') {
      status.value = 'error'
      error.value = frame.message || frame.code || '终端发生错误'
      closeSocket()
    }
  }

  function disconnect() {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'close' }))
    }
    status.value = 'closed'
    notice.value = reasonText('client_closed')
    closeSocket()
  }

  function sendText(text: string) {
    if (!text || !ws || ws.readyState !== WebSocket.OPEN) return
    ws.send(JSON.stringify({ type: 'input', data: encodeBase64(text) }))
  }

  function measure() {
    const el = outputEl.value
    if (!el) return
    const style = window.getComputedStyle(el)
    const size = Number.parseFloat(style.fontSize) || 14
    const nextCols = Math.max(20, Math.min(500, Math.floor(el.clientWidth / (size * 0.62))))
    const nextRows = Math.max(5, Math.min(300, Math.floor(el.clientHeight / (size * 1.45))))
    if (nextCols === cols.value && nextRows === rows.value) return
    cols.value = nextCols
    rows.value = nextRows
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'resize', cols: nextCols, rows: nextRows }))
    }
  }

  function sendResize() {
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    measure()
    ws.send(JSON.stringify({ type: 'resize', cols: cols.value, rows: rows.value }))
  }

  function onKeydown(event: KeyboardEvent) {
    if (composing) return
    const seq = keySequence(event)
    if (seq === null) return
    event.preventDefault()
    sendText(seq)
  }

  function onPaste(event: ClipboardEvent) {
    const text = event.clipboardData?.getData('text')
    if (!text) return
    event.preventDefault()
    sendText(text)
  }

  function onCompositionStart() {
    composing = true
  }

  function onCompositionEnd(event: CompositionEvent) {
    composing = false
    sendText(event.data)
    focusTerminal()
  }

  function focusTerminal() {
    inputEl.value?.focus({ preventScroll: true })
  }

  function scrollToBottom() {
    void nextTick(() => {
      const el = outputEl.value
      if (el) el.scrollTop = el.scrollHeight
    })
  }

  function scheduleMeasure() {
    window.clearTimeout(resizeTimer)
    resizeTimer = window.setTimeout(measure, 120)
  }

  function clearOutput() {
    output.value = ''
    focusTerminal()
  }

  onMounted(() => {
    observer = new ResizeObserver(scheduleMeasure)
    if (outputEl.value) observer.observe(outputEl.value)
    scheduleMeasure()
  })

  onBeforeUnmount(() => {
    unmounted = true
    observer?.disconnect()
    observer = null
    window.clearTimeout(resizeTimer)
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'close' }))
    }
    closeSocket()
  })

  return {
    status, error, notice, output, opened, cols, rows, outputEl, inputEl,
    statusText, statusColor, sessionLine, atLogin,
    connect, disconnect, sendResize, onKeydown, onPaste,
    onCompositionStart, onCompositionEnd, focusTerminal, clearOutput,
  }
}
