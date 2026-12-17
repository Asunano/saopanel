// Client mirror of the agent's ValidateWebhookURL (internal/metrics/validate.go).
// HTTPS is always allowed; plain HTTP is only allowed for a loopback endpoint,
// and userinfo/fragments are refused before the request is sent.

export function loopbackHost(host: string): boolean {
  const value = host.trim().toLowerCase().replace(/^\[|\]$/g, '')
  if (value === 'localhost' || value === '::1') return true
  const parts = value.split('.')
  if (parts.length !== 4) return false
  if (!parts.every((part) => /^\d{1,3}$/.test(part) && Number(part) <= 255)) return false
  return Number(parts[0]) === 127
}

export function validateWebhookUrl(raw: string): string {
  const value = raw.trim()
  if (!value) return '请输入 Webhook URL'
  let url: URL
  try {
    url = new URL(value)
  } catch {
    return 'webhook URL 无法解析'
  }
  if (!url.hostname) return 'webhook URL 无法解析'
  if (url.username || url.password || url.hash) {
    return 'webhook URL 不允许用户信息或片段'
  }
  const scheme = url.protocol.slice(0, -1).toLowerCase()
  if (scheme === 'https') return ''
  if (scheme === 'http' && loopbackHost(url.hostname)) return ''
  return 'webhook 只允许 HTTPS；HTTP 仅限 loopback 测试地址'
}
