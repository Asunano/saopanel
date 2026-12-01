// Pure keyboard and byte helpers for the terminal view. No DOM dependency:
// node's test runner imports this file directly.

export interface KeyLike {
  key: string
  ctrlKey: boolean
  metaKey: boolean
  altKey: boolean
  shiftKey: boolean
}

const ctrlMap: Record<string, string> = {
  c: '\x03',
  d: '\x04',
  z: '\x1a',
  l: '\x0c',
  a: '\x01',
  e: '\x05',
  u: '\x15',
  k: '\x0b',
  w: '\x17',
  r: '\x12',
}

// keySequence converts one browser keydown into the bytes a PTY expects.
// Ctrl+C is the interrupt byte, arrows are the usual CSI sequences and a
// printable key is sent verbatim. Modified shortcuts that the browser needs
// (Ctrl+Shift+C, Cmd+C) are left alone.
export function keySequence(e: KeyLike): string | null {
  if (e.metaKey) return null
  if (e.ctrlKey && e.shiftKey) return null
  if (e.ctrlKey) return ctrlMap[e.key.toLowerCase()] ?? null
  switch (e.key) {
    case 'Enter':
      return '\r'
    case 'Backspace':
      return '\x7f'
    case 'Tab':
      return '\t'
    case 'Escape':
      return '\x1b'
    case 'ArrowUp':
      return '\x1b[A'
    case 'ArrowDown':
      return '\x1b[B'
    case 'ArrowRight':
      return '\x1b[C'
    case 'ArrowLeft':
      return '\x1b[D'
    case 'Home':
      return '\x1b[H'
    case 'End':
      return '\x1b[F'
    case 'Insert':
      return '\x1b[2~'
    case 'Delete':
      return '\x1b[3~'
    case 'PageUp':
      return '\x1b[5~'
    case 'PageDown':
      return '\x1b[6~'
  }
  if (e.key.length === 1 && !e.altKey) return e.key
  return null
}

// stripAnsi removes the common CSI/OSC sequences. The view is deliberately a
// text terminal, not a full VT emulator; dropping colours keeps the output
// readable without pretending to implement screen addressing.
export function stripAnsi(text: string): string {
  return text
    .replace(/\x1b\][^\x07]*(?:\x07|\x1b\\)/g, '')
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '')
    .replace(/\x1b[@-_]/g, '')
}

// appendTerminal applies the two control characters that matter for a simple
// shell transcript: \r returns to the start of the line and \b erases one
// character. The buffer is capped so a noisy command cannot grow it forever.
export function appendTerminal(buffer: string, chunk: string, limit = 200_000): string {
  const lines = buffer.split('\n')
  let line = lines.pop() ?? ''
  let col = line.length
  for (const ch of stripAnsi(chunk)) {
    if (ch === '\n') {
      lines.push(line)
      line = ''
      col = 0
    } else if (ch === '\r') {
      col = 0
    } else if (ch === '\b') {
      if (col > 0) {
        line = line.slice(0, col - 1) + line.slice(col)
        col -= 1
      }
    } else {
      line = col < line.length ? line.slice(0, col) + ch + line.slice(col + 1) : line + ch
      col += 1
    }
  }
  lines.push(line)
  const joined = lines.join('\n')
  return joined.length > limit ? joined.slice(joined.length - limit) : joined
}

export function encodeBase64(text: string): string {
  const bytes = new TextEncoder().encode(text)
  let binary = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return btoa(binary)
}

export function decodeBase64(data: string): string {
  const binary = atob(data)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i)
  return new TextDecoder().decode(bytes)
}
