// The three access modes of the assistant, and the operator's last choice.
//
// The mode is a property of the conversation on the server (PUT/GET carry
// `access_mode`), but the selector lives in the composer, so the choice has to
// survive a reload and apply to the very next `POST /api/ai/chat`. One
// module-scope ref does that: the page, the composer and the stream all read
// the same value, and localStorage only remembers what the operator picked.
//
// Pure functions at the bottom take an explicit Storage so the rules (default,
// normalisation, persistence) are testable without a browser.

import { ref } from 'vue'

export type AccessMode = 'read' | 'workspace' | 'full'

export const ACCESS_MODE_STORAGE_KEY = 'saopanel.ai.access_mode.v1'

/** Mode 2 is the narrow middle ground the panel can actually enforce. */
export const DEFAULT_ACCESS_MODE: AccessMode = 'workspace'

export interface AccessModeOption {
  value: AccessMode
  /** Button text: short enough for three of them in one row. */
  label: string
  /** One line for the selector's aria description. */
  summary: string
  /** The tooltip: what this mode can and cannot do. */
  detail: string
}

export const ACCESS_MODES: readonly AccessModeOption[] = [
  {
    value: 'read',
    label: '仅查看',
    summary: '只能读，不执行任何写操作',
    detail:
      '仅查看：只能读取信息（主机状态、站点、日志、文件内容）。任何写操作会被直接拒绝，不会弹审批。',
  },
  {
    value: 'workspace',
    label: '站点与文件',
    summary: '只能改站点根目录、站点配置和日志',
    detail:
      '站点与文件：可以建站、改站点根目录文件、站点配置和日志；不能装软件、改系统服务、SSH/防火墙，也不能操作数据库。',
  },
  {
    value: 'full',
    label: '完全权限',
    summary: '可执行全部写操作，破坏性仍逐次确认',
    detail:
      '完全权限：可以执行全部写操作（含装软件、改系统服务、SSH/防火墙、数据库）；破坏性操作仍会逐次确认。',
  },
]

interface StorageLike {
  getItem(key: string): string | null
  setItem(key: string, value: string): void
}

export function isAccessMode(value: unknown): value is AccessMode {
  return value === 'read' || value === 'workspace' || value === 'full'
}

/** normalizeAccessMode never throws: an unknown wire value falls back. */
export function normalizeAccessMode(
  value: unknown,
  fallback: AccessMode = DEFAULT_ACCESS_MODE,
): AccessMode {
  return isAccessMode(value) ? value : fallback
}

export function accessModeOption(mode: AccessMode): AccessModeOption {
  return ACCESS_MODES.find((item) => item.value === mode) ?? ACCESS_MODES[1]
}

export function accessModeLabel(mode: AccessMode | string): string {
  return isAccessMode(mode) ? accessModeOption(mode).label : ''
}

function browserStorage(): StorageLike | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage
  } catch {
    // Private mode can throw on access; the selector still works in memory.
    return null
  }
}

export function readStoredAccessMode(target: StorageLike | null = browserStorage()): AccessMode {
  if (!target) return DEFAULT_ACCESS_MODE
  try {
    return normalizeAccessMode(target.getItem(ACCESS_MODE_STORAGE_KEY))
  } catch {
    return DEFAULT_ACCESS_MODE
  }
}

export function writeStoredAccessMode(
  mode: AccessMode,
  target: StorageLike | null = browserStorage(),
): void {
  if (!target) return
  try {
    target.setItem(ACCESS_MODE_STORAGE_KEY, mode)
  } catch {
    // A quota failure must not break the selector.
  }
}

// The mode the next chat request will carry. Module scope for the same reason
// the transcript lives there: navigating to settings and back must not reset it.
export const accessMode = ref<AccessMode>(readStoredAccessMode())

/** An operator pick: applies now and is remembered for the next conversation. */
export function setAccessMode(mode: AccessMode): void {
  accessMode.value = mode
  writeStoredAccessMode(mode)
}

/** A conversation's saved mode: applies now, without overwriting the pick. */
export function applyConversationMode(mode: unknown): void {
  if (isAccessMode(mode)) accessMode.value = mode
}

/** A new conversation starts from the operator's remembered pick. */
export function resetAccessMode(): void {
  accessMode.value = readStoredAccessMode()
}

export function useAiModes() {
  return {
    accessMode,
    modes: ACCESS_MODES,
    setAccessMode,
    applyConversationMode,
    resetAccessMode,
    accessModeLabel,
  }
}
