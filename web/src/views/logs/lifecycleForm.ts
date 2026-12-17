// Validation mirrors internal/config.NormalizeLogLifecycle ranges and folder
// rules before the PUT reaches the agent.

export function integerRangeError(
  value: unknown,
  min: number,
  max: number,
  label: string,
): string {
  const raw = typeof value === 'string' ? value.trim() : value === undefined || value === null ? '' : String(value)
  if (raw === '') return `请输入${label}`
  const number = Number(raw)
  if (!Number.isInteger(number)) return `${label}必须是整数`
  if (number < min || number > max) return `${label}必须在 ${min}..${max} 之间`
  return ''
}

export function lifecycleDirs(raw: unknown): string[] {
  const text = typeof raw === 'string' ? raw : ''
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
}

export function lifecycleDirsError(raw: unknown): string {
  const dirs = lifecycleDirs(raw)
  if (dirs.length === 0) return ''
  if (dirs.length > 32) return '目录最多 32 个'
  for (const dir of dirs) {
    if (!dir.startsWith('/')) return `目录必须是绝对路径：${dir}`
    if (/[\u0000-\u001f\u007f]/.test(dir)) return `目录不能包含控制字符：${dir}`
    if (dir.split('/').includes('..')) return `目录不能包含 .. 段：${dir}`
  }
  return ''
}
