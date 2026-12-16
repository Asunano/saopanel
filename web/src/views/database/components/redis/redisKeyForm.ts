// Parsing and validation for the Redis add/edit dialog. Keeping the line
// grammar out of the SFC lets the component stay within the script budget and
// keeps the read-back and write-forward formats symmetric.
import type { RedisFieldValue, RedisKeyInput, RedisKeyType, RedisValue } from '../../../../api/redis'

export const REDIS_KEY_TYPE_OPTIONS: { label: string; value: RedisKeyType }[] = [
  { label: 'String', value: 'string' },
  { label: 'Hash', value: 'hash' },
  { label: 'List', value: 'list' },
  { label: 'Set', value: 'set' },
  { label: 'Sorted Set', value: 'zset' },
]

export const REDIS_KEY_TYPES: RedisKeyType[] = ['string', 'hash', 'list', 'set', 'zset']

export const REDIS_TTL_OPTIONS = [
  { label: '永久', value: 'forever' },
  { label: '60 秒', value: '60' },
  { label: '1 小时', value: '3600' },
  { label: '1 天', value: '86400' },
  { label: '自定义秒数', value: 'custom' },
]

export const REDIS_TTL_MAX = 315360000

export const VALUE_PLACEHOLDER: Record<RedisKeyType, string> = {
  string: '输入字符串值（可为空）',
  hash: '每行一个 field=value，例如 name=alice',
  list: '每行一个元素，例如 first',
  set: '每行一个元素，例如 first',
  zset: '每行一个 member=score，例如 alice=10',
}

export const VALUE_HINT: Record<RedisKeyType, string> = {
  string: '支持多行文本；可以为空。',
  hash: '按第一个 = 分割；空行忽略；至少 1 行。',
  list: '每行一个元素；空行忽略；至少 1 行。',
  set: '每行一个元素；空行忽略；至少 1 行。',
  zset: 'member 与 score 用最后一个 = 分割；score 必须为数字；至少 1 行。',
}

export function keyTypeLabel(type: string): string {
  const labels: Record<string, string> = {
    string: 'String',
    hash: 'Hash',
    list: 'List',
    set: 'Set',
    zset: 'Sorted Set',
    stream: 'Stream',
  }
  return labels[type] ?? type
}

export function keyNameIssue(name: string): string {
  if (!name) return '请输入键名'
  if (/[\u0000-\u001f\u007f]/.test(name)) return '键名不能包含控制字符'
  if (new TextEncoder().encode(name).length > 1024) return '键名不能超过 1024 字节'
  return ''
}

export function parseTtl(option: string, custom: string): { value: number; issue: string } {
  if (option === 'forever') return { value: 0, issue: '' }
  if (option === 'custom') {
    const raw = custom.trim()
    if (!/^\d+$/.test(raw)) return { value: NaN, issue: '请输入 1 到 315360000 之间的整数秒数' }
    const seconds = Number(raw)
    if (seconds < 1 || seconds > REDIS_TTL_MAX) {
      return { value: NaN, issue: '有效期需在 1 到 315360000 秒之间' }
    }
    return { value: seconds, issue: '' }
  }
  const seconds = Number(option)
  if (!Number.isFinite(seconds) || seconds < 1 || seconds > REDIS_TTL_MAX) {
    return { value: NaN, issue: '有效期无效' }
  }
  return { value: seconds, issue: '' }
}

type ValueFields = Partial<Pick<RedisKeyInput, 'value' | 'hash' | 'list' | 'set' | 'zset'>>

export function parseKeyValue(
  type: RedisKeyType,
  text: string,
): { data: ValueFields; issue: string } {
  const lines = text.split(/\r?\n/)
  if (type === 'string') return { data: { value: text }, issue: '' }
  if (type === 'hash') {
    const hash: RedisFieldValue[] = []
    for (const line of lines) {
      if (line.trim() === '') continue
      const index = line.indexOf('=')
      if (index <= 0) return { data: {}, issue: 'Hash 每行需为 field=value，字段名不能为空' }
      const field = line.slice(0, index)
      if (!field.trim()) return { data: {}, issue: 'Hash 字段名不能为空' }
      hash.push({ field, value: line.slice(index + 1) })
    }
    if (!hash.length) return { data: {}, issue: 'Hash 至少需要一行 field=value' }
    return { data: { hash }, issue: '' }
  }
  if (type === 'list' || type === 'set') {
    const items = lines.filter((line) => line.trim() !== '')
    if (!items.length) {
      const label = type === 'list' ? 'List' : 'Set'
      return { data: {}, issue: `${label} 至少需要一行元素` }
    }
    return type === 'list'
      ? { data: { list: items }, issue: '' }
      : { data: { set: items }, issue: '' }
  }
  const zset: { member: string; score: number }[] = []
  for (const line of lines) {
    if (line.trim() === '') continue
    const index = line.lastIndexOf('=')
    if (index <= 0) {
      return { data: {}, issue: 'Sorted Set 每行需为 member=score，member 不能为空' }
    }
    const member = line.slice(0, index)
    if (!member.trim()) return { data: {}, issue: 'Sorted Set member 不能为空' }
    const rawScore = line.slice(index + 1).trim()
    const score = Number(rawScore)
    if (rawScore === '' || !Number.isFinite(score)) {
      return { data: {}, issue: 'Sorted Set 的 score 必须为数字' }
    }
    zset.push({ member, score })
  }
  if (!zset.length) return { data: {}, issue: 'Sorted Set 至少需要一行 member=score' }
  return { data: { zset }, issue: '' }
}

export function valueText(value: RedisValue): string {
  switch (value.type) {
    case 'string':
      return value.value ?? ''
    case 'hash':
      return (value.hash ?? []).map((item) => `${item.field}=${item.value}`).join('\n')
    case 'list':
      return (value.list ?? []).join('\n')
    case 'set':
      return (value.set ?? []).join('\n')
    case 'zset':
      return (value.zset ?? []).map((item) => `${item.member}=${item.score}`).join('\n')
    default:
      return ''
  }
}

export function ttlFromValue(ttl: number): { option: string; custom: string } {
  if (!Number.isFinite(ttl) || ttl <= 0) return { option: 'forever', custom: '' }
  if (ttl === 60 || ttl === 3600 || ttl === 86400) {
    return { option: String(ttl), custom: '' }
  }
  return { option: 'custom', custom: String(ttl) }
}
