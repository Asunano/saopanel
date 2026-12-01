// Global command catalog. The palette, the topbar shortcut menu and the tests
// all read this one list, so a command can never exist in the UI without a
// matching route or action. Nothing here mutates business state.

export type PaletteGroup = '常用操作' | '页面'
export type PaletteAction = 'refresh' | 'theme' | 'logout'

export interface PaletteModule {
  title: string
  path: string
  group: string
  icon?: string
  enabled?: boolean
}

export interface PaletteCommand {
  id: string
  title: string
  group: PaletteGroup
  description: string
  icon: string
  kind: 'route' | 'action'
  path?: string
  action?: PaletteAction
  keywords: string[]
}

const ACTIONS: PaletteCommand[] = [
  {
    id: 'action-refresh',
    title: '刷新当前页',
    group: '常用操作',
    description: '重新挂载当前页面并重新读取数据',
    icon: 'refresh',
    kind: 'action',
    action: 'refresh',
    keywords: ['refresh', 'reload', '刷新', '重载'],
  },
  {
    id: 'route-terminal',
    title: '打开终端',
    group: '常用操作',
    description: '进入管理员 root shell',
    icon: 'terminal',
    kind: 'route',
    path: '/terminal',
    keywords: ['terminal', 'shell', '控制台', '终端'],
  },
  {
    id: 'route-logs',
    title: '打开日志',
    group: '常用操作',
    description: '查看实时日志、查询与审计',
    icon: 'logs',
    kind: 'route',
    path: '/logs',
    keywords: ['logs', 'audit', '日志', '审计'],
  },
  {
    id: 'route-security',
    title: '打开安全',
    group: '常用操作',
    description: '查看安全总览、防火墙与 SSH',
    icon: 'shield',
    kind: 'route',
    path: '/security',
    keywords: ['security', 'firewall', '安全', '防火墙'],
  },
  {
    id: 'action-theme',
    title: '切换主题',
    group: '常用操作',
    description: '在浅色与深色之间切换',
    icon: 'theme',
    kind: 'action',
    action: 'theme',
    keywords: ['theme', 'dark', 'light', '主题', '深色', '浅色'],
  },
  {
    id: 'action-logout',
    title: '退出登录',
    group: '常用操作',
    description: '结束当前面板会话',
    icon: 'logout',
    kind: 'action',
    action: 'logout',
    keywords: ['logout', 'sign out', '退出', '注销'],
  },
]

function compact(value: string): string {
  return value.toLowerCase().replace(/[\s\-_/]+/g, '')
}

function fuzzyScore(value: string, needle: string): number {
  const text = compact(value)
  const query = compact(needle)
  if (!query) return 1
  if (text === query) return 1000
  if (text.startsWith(query)) return 800 - text.length
  const at = text.indexOf(query)
  if (at >= 0) return 600 - at - text.length / 100

  let cursor = 0
  let previous = -1
  let score = 0
  for (const char of query) {
    const next = text.indexOf(char, cursor)
    if (next < 0) return -1
    score += Math.max(1, 40 - (next - previous - 1))
    previous = next
    cursor = next + 1
  }
  return 200 + score
}

function scoreCommand(command: PaletteCommand, tokens: string[]): number {
  const fields = [
    command.title,
    command.group,
    command.description,
    command.path ?? '',
    ...command.keywords,
  ]
  let total = 0
  for (const token of tokens) {
    let best = -1
    for (const field of fields) best = Math.max(best, fuzzyScore(field, token))
    if (best < 0) return -1
    total += best
  }
  return total
}

export function buildPaletteCommands(modules: PaletteModule[]): PaletteCommand[] {
  const pages: PaletteCommand[] = modules
    .filter((module) => module.enabled !== false && module.path)
    .map((module) => ({
      id: `page-${module.path.replace(/[^\w-]+/g, '-')}`,
      title: module.title,
      group: '页面',
      description: module.group,
      icon: module.icon || 'apps',
      kind: 'route',
      path: module.path,
      keywords: [module.group, module.path],
    }))
  return [...ACTIONS, ...pages]
}

export function filterCommands(
  commands: PaletteCommand[],
  query: string,
): PaletteCommand[] {
  const tokens = query.trim().split(/\s+/).filter(Boolean)
  if (!tokens.length) return commands.slice()
  return commands
    .map((command, index) => ({ command, index, score: scoreCommand(command, tokens) }))
    .filter((row) => row.score >= 0)
    .sort((a, b) => b.score - a.score || a.index - b.index)
    .map((row) => row.command)
}
