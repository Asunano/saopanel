export const STATUS_TONES = ['success', 'warning', 'danger', 'neutral', 'info'] as const

export type StatusTone = (typeof STATUS_TONES)[number]

export function isStatusTone(value: unknown): value is StatusTone {
  return typeof value === 'string' && (STATUS_TONES as readonly string[]).includes(value)
}

// Arco tag colours for the tones above. A status label is an Arco <a-tag>
// reached through UiTag, so the tone vocabulary is translated to the library's
// own colour names here, beside the union itself. A value outside the union
// falls back to the neutral colour rather than to no colour at all.
const STATUS_COLORS: Record<StatusTone, 'green' | 'orange' | 'red' | 'arcoblue' | 'gray'> = {
  success: 'green',
  warning: 'orange',
  danger: 'red',
  info: 'arcoblue',
  neutral: 'gray',
}

export function statusColor(tone: StatusTone): 'green' | 'orange' | 'red' | 'arcoblue' | 'gray' {
  return isStatusTone(tone) ? STATUS_COLORS[tone] : 'gray'
}
