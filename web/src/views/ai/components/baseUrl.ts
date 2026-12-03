// The browser's copy of internal/ai/endpoint. It is driven by the shared table
// in internal/ai/endpoint/testdata/baseurl_cases.json, so a rule cannot be
// looser in the form than in provider.Save.
//
// new URL() silently normalizes "./" and "../", so the raw text is checked
// first. The last segment is compared case-sensitively: /V1 is not /v1.

const SCHEME = /^https?:\/\//i

// A bare host is the most common copy/paste from a provider console. The
// backend requires the path to end in /v1, so the form supplies it instead of
// leaving the save button mysteriously disabled.
export function normalizeBaseUrl(raw: string): string {
  const s = raw.trim().replace(/\/+$/, '')
  if (/^https?:\/\/[^/]+$/i.test(s)) return `${s}/v1`
  return s
}

export function baseUrlOk(raw: string): boolean {
  const s = raw.trim()
  if (!s || /[?#\\]/.test(s) || /\s/.test(s)) return false
  if (!SCHEME.test(s)) return false
  try {
    const u = new URL(s)
    if (!u.hostname || u.username || u.password || u.search || u.hash) return false
  } catch {
    return false
  }
  const rest = s.replace(SCHEME, '')
  const slash = rest.indexOf('/')
  if (slash <= 0) return false
  let path = rest.slice(slash)
  if (!path.startsWith('/')) return false
  path = path.slice(1)
  if (path.endsWith('/')) path = path.slice(0, -1)
  if (!path || path.startsWith('/')) return false
  const segments = path.split('/')
  if (segments.some((seg) => !seg || seg === '.' || seg === '..')) return false
  for (const seg of segments) {
    try {
      const decoded = decodeURIComponent(seg)
      if (!decoded || decoded === '.' || decoded === '..' || /[/\\]/.test(decoded)) return false
    } catch {
      return false
    }
  }
  return segments[segments.length - 1] === 'v1'
}

export function baseUrlHint(raw: string): string {
  const s = raw.trim()
  if (s && /^https?:\/\/[^/]+$/i.test(s.replace(/\/+$/, ''))) {
    return `将自动补全为 ${normalizeBaseUrl(s)}`
  }
  if (s && !baseUrlOk(s)) {
    return 'Base URL 只填到 /v1，不要带 /chat/completions、query 或大写 /V1'
  }
  return '只填到 /v1：OpenAI 用 https://api.openai.com/v1，Ollama 用 http://127.0.0.1:11434/v1；不要带 /chat/completions'
}
