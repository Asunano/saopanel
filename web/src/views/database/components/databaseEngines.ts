// The database page's three engines. The panel runs a single instance per
// engine: MariaDB and PostgreSQL are app-store programs, Redis is the colocated
// read-only runtime that used to live on its own page.
export type EngineKey = 'mariadb' | 'postgresql' | 'redis'
export type EngineStatus = 'running' | 'stopped' | 'not_installed'

export const ENGINE_ORDER: EngineKey[] = ['mariadb', 'postgresql', 'redis']

export const ENGINE_LABELS: Record<EngineKey, string> = {
  mariadb: 'MariaDB',
  postgresql: 'PostgreSQL',
  redis: 'Redis',
}

/** One query value as Vue Router types it (a repeatable query may be an array). */
export function queryEngine(value: unknown): EngineKey | null {
  const raw = Array.isArray(value) ? value[0] : value
  if (raw === 'mariadb' || raw === 'postgresql' || raw === 'redis') return raw
  return null
}

export function engineStatusLabel(status: EngineStatus): string {
  if (status === 'running') return '运行中'
  if (status === 'stopped') return '已停止'
  return '未安装'
}
