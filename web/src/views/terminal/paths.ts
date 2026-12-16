// The terminal view dials the panel's same-origin WebSocket. An agent ticket
// publishes /v1/terminal (the panel mounts that under /api), while a legacy
// container ticket already carries /api/terminal/ws. Mapping here keeps both
// shapes working without a second socket implementation.
export function terminalWSPath(path?: string): string {
  const raw = (path ?? '').trim()
  const trimmed = raw.split(/[?#]/, 1)[0]
  if (!trimmed) return '/api/v1/terminal'
  if (trimmed.startsWith('/api/')) return trimmed
  return trimmed.startsWith('/') ? `/api${trimmed}` : `/api/${trimmed}`
}
