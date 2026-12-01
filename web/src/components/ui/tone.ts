export const STATUS_TONES = ['success', 'warning', 'danger', 'neutral', 'info'] as const

export type StatusTone = (typeof STATUS_TONES)[number]

export function isStatusTone(value: unknown): value is StatusTone {
  return typeof value === 'string' && (STATUS_TONES as readonly string[]).includes(value)
}
