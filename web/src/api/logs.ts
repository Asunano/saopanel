export interface LogSource {
  id: string
  title: string
  kind: 'file' | 'journal'
  path?: string
  unit?: string
  site_id?: string
  stream?: 'access' | 'error'
}

export interface LogCounter {
  value: string
  count: number
}

export interface LogHour {
  hour: string
  requests: number
  bytes: number
}

export interface LogSummary {
  source: string
  window: number
  lines: number
  status: Record<string, number>
  top_urls: LogCounter[]
  top_ips: LogCounter[]
  hours: LogHour[]
  user_agents: LogCounter[]
}

async function read<T>(response: Response): Promise<T> {
  if (!response.ok) {
    let message = response.statusText
    try {
      const body = (await response.json()) as { error?: { msg?: string } }
      message = body.error?.msg ?? message
    } catch {
      // Keep the HTTP status text when the response is not JSON.
    }
    throw new Error(message)
  }
  return (await response.json()) as T
}

export async function listLogSources(): Promise<LogSource[]> {
  const body = await read<{ sources: LogSource[] }>(await fetch('/api/logs/sources'))
  return body.sources ?? []
}

export async function getLogSummary(source: string, window = 4 * 1024 * 1024): Promise<LogSummary> {
  const query = new URLSearchParams({ source, window: String(window) })
  return read<LogSummary>(await fetch(`/api/logs/summary?${query}`))
}
