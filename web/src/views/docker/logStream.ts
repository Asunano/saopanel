// Pure cursor/backoff rules for the container log follow. Keeping them out of
// the Vue hook lets the web test runner exercise the resume contract without a
// DOM, a fake fetch or a Docker daemon.

export interface StreamCursorLine {
  text: string
  ts?: string
}

// Docker prefixes a line with an RFC3339Nano timestamp and one space when
// timestamps=1. The zone is normally Z, but accept an offset too.
const LOG_TIMESTAMP_RE =
  /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})) ([\s\S]*)$/

// Bounded reconnect backoff: five attempts cover a proxy restart, and the cap
// keeps a longer outage from turning into a busy loop.
export const RECONNECT_DELAYS_MS = [1_000, 2_000, 4_000, 8_000, 15_000] as const
export const MAX_RECONNECTS = RECONNECT_DELAYS_MS.length

export function reconnectDelay(attempt: number): number {
  if (!Number.isFinite(attempt) || attempt <= 0) return RECONNECT_DELAYS_MS[0]
  const index = Math.min(Math.floor(attempt), RECONNECT_DELAYS_MS.length - 1)
  return RECONNECT_DELAYS_MS[index]
}

export function splitLogTimestamp(raw: string): { ts: string; text: string } {
  const match = LOG_TIMESTAMP_RE.exec(raw)
  if (!match) return { ts: '', text: raw }
  return { ts: match[1], text: match[2] }
}

// Docker's since filter includes the boundary line itself. On a resume the
// agent replays from the last timestamp, so the first line can be exactly the
// one already rendered. Only an identical (timestamp, text) pair is dropped: a
// different line at the same nanosecond is real output and must be kept.
export function isRepeatedBoundary(
  last: StreamCursorLine | undefined,
  next: StreamCursorLine,
): boolean {
  return !!last && !!next.ts && last.ts === next.ts && last.text === next.text
}
