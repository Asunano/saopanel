import type { Site, SiteRuntime } from '../../../api/site'

export interface SiteFormState {
  id: string
  name: string
  category: string
  domainsText: string
  runtime: SiteRuntime
  root: string
  phpVersion: string
  upstream: string
  templateVersion: string
}

export type SiteFormField =
  | 'id'
  | 'category'
  | 'domains'
  | 'runtime'
  | 'root'
  | 'phpVersion'
  | 'upstream'
  | 'templateVersion'

export type SiteFormErrors = Partial<Record<SiteFormField, string>>

// The dialog asks the type as a tab strip, not as a button group: the title is
// the only place the template is named, and the keys stay the API's runtime
// values so a tab and a payload cannot drift apart. There is deliberately no
// second runtime list for a control group to drift from.
export const RUNTIME_TABS: ReadonlyArray<{ key: SiteRuntime; title: string; hint: string }> = [
  { key: 'static', title: '静态站点', hint: '直接返回根目录中的文件' },
  { key: 'php', title: 'PHP 站点', hint: '交给 PHP-FPM 执行' },
  { key: 'proxy', title: '反向代理', hint: '转发到已有服务' },
]

/**
 * Switching the type keeps every other answer. PHP starts at the version the
 * store ships instead of an empty box that would fail validation for a reason
 * the operator cannot see; leaving PHP keeps the typed version for a switch
 * back, because the backend ignores it for static and proxy sites.
 */
export function withRuntime(form: SiteFormState, runtime: SiteRuntime): SiteFormState {
  if (form.runtime === runtime) return form
  return {
    ...form,
    runtime,
    phpVersion: runtime === 'php' && !form.phpVersion ? '8.3' : form.phpVersion,
  }
}

const MAX_SITE_ID_LEN = 253
const DOMAIN_PATTERN =
  /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/
const IPV4_PATTERN = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/
const ROOT_PATTERN = /^\/[A-Za-z0-9._/-]*$/
const PHP_VERSION_PATTERN = /^\d+\.\d+$/
const UPSTREAM_HOST_PORT_PATTERN = /^[A-Za-z0-9._-]+:(\d{1,5})$/
const UPSTREAM_UNIX_PATTERN = /^unix:\/[A-Za-z0-9._/-]+$/
const UPSTREAM_URL_PATTERN =
  /^(https?):\/\/([A-Za-z0-9._-]+|\[[0-9A-Fa-f:]+\])(?::(\d{1,5}))?(\/[A-Za-z0-9._~%/:@-]*)?$/i
const DATABASE_NAME_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/

export const DEFAULT_SITE_CATEGORY = '默认分类'

export function newSiteForm(): SiteFormState {
  return {
    id: '',
    name: '',
    category: DEFAULT_SITE_CATEGORY,
    domainsText: '',
    runtime: 'static',
    root: '',
    phpVersion: '8.3',
    upstream: '',
    templateVersion: '2',
  }
}

export function formFromSite(site: Site): SiteFormState {
  return {
    id: site.id,
    name: site.name ?? '',
    category: site.category?.trim() || DEFAULT_SITE_CATEGORY,
    domainsText: (site.domains ?? []).join('\n'),
    runtime: site.runtime ?? 'static',
    root: site.root ?? '',
    phpVersion: site.php_version ?? '8.3',
    upstream: site.upstream ?? '',
    templateVersion: String(site.template_version || 2),
  }
}

export function parseDomains(text: string): string[] {
  const domains = text
    .split(/[\s,]+/)
    .map((value) => value.trim().toLowerCase().replace(/\.$/, ''))
    .filter(Boolean)
  return [...new Set(domains)]
}

/**
 * siteIdFromDomain turns the first domain into the default site id: the domain
 * itself, lowercase and without a trailing dot. Dots are kept
 * (www.baidu.com, 106.52.84.51), never replaced by hyphens. A non-domain
 * source (for example the display name) falls back to a href-safe slug.
 */
export function siteIdFromDomain(value: string): string {
  const domain = value.toLowerCase().trim().replace(/\.+$/, '')
  if (isValidDomainOrIP(domain)) return domain
  const slug = value
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9.-]+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^\.+|\.+$/g, '')
    .replace(/^-+|-+$/g, '')
    .slice(0, MAX_SITE_ID_LEN)
    .replace(/[-.]+$/g, '')
  return slug || 'site'
}

/** Kept as the form module's historical name; it now preserves domain dots. */
export function slugifySiteId(value: string): string {
  return siteIdFromDomain(value)
}

/** A legal MySQL/PostgreSQL catalog name derived from the site id. */
export function databaseNameForSite(id: string): string {
  const slug = id
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
  return `site_${slug || 'site'}`.slice(0, 63).replace(/_+$/g, '') || 'site_site'
}

/** The same identity rules the database server API enforces. */
export function databaseNameProblem(name: string, maxLength = 64): string {
  const value = name.trim()
  if (!value) return '数据库名不能为空'
  if (value.length > maxLength) return `数据库名最多 ${maxLength} 个字符`
  if (!DATABASE_NAME_PATTERN.test(value)) {
    return '只能使用字母、数字或下划线，且以字母或下划线开头'
  }
  return ''
}

export function nextSiteId(source: string, taken: ReadonlySet<string>): string {
  const base = siteIdFromDomain(source)
  if (!taken.has(base)) return base
  for (let n = 2; ; n += 1) {
    const suffix = `-${n}`
    const head =
      base.slice(0, Math.max(1, MAX_SITE_ID_LEN - suffix.length)).replace(/[-.]+$/g, '') ||
      'site'
    const candidate = `${head}${suffix}`.slice(0, MAX_SITE_ID_LEN)
    if (!taken.has(candidate)) return candidate
  }
}

export function defaultRoot(webRoot: string, id: string): string {
  return `${webRoot.replace(/\/+$/, '')}/${id || 'site'}`
}

function validPort(port: string | undefined): boolean {
  if (!port) return true
  const n = Number(port)
  return Number.isInteger(n) && n >= 1 && n <= 65535
}

/**
 * isValidUpstream mirrors the agent's NormalizeUpstream: host:port, unix:/path
 * or a full http(s)://host[:port][/path] URL. A full URL lets a proxy site
 * forward to an external website (for example https://ai-one.losn.cc/); query
 * strings, fragments and userinfo are refused on both sides.
 */
export function isValidUpstream(raw: string): boolean {
  const value = raw.trim()
  if (!value || value.length > 2048) return false
  const hostPort = UPSTREAM_HOST_PORT_PATTERN.exec(value)
  if (hostPort) return validPort(hostPort[1])
  if (UPSTREAM_UNIX_PATTERN.test(value)) return true
  const url = UPSTREAM_URL_PATTERN.exec(value)
  if (!url) return false
  return validPort(url[3])
}

function isValidDomainOrIP(value: string): boolean {
  const ip = IPV4_PATTERN.exec(value)
  if (ip) {
    return ip.slice(1).every((part) => {
      const n = Number(part)
      return n >= 0 && n <= 255 && String(n) === part
    })
  }
  // A dotted-numeric string that is not a valid IPv4 is an address typo, not a
  // hostname (999.1.1.1 / 1.2.3.4.5 must not slip through as a DNS name).
  if (/^\d+(?:\.\d+)+$/.test(value)) return false
  return DOMAIN_PATTERN.test(value)
}

export function validateSiteForm(
  form: SiteFormState,
  options: { webRoot: string },
): SiteFormErrors {
  const errors: SiteFormErrors = {}
  const id = form.id.trim()
  if (!id) errors.id = '站点标识不能为空'
  else if (id.length > MAX_SITE_ID_LEN || !isValidDomainOrIP(id)) {
    errors.id = '使用网站域名或名称（小写字母、数字、点或连字符，最长 253 位）'
  }

  const domains = parseDomains(form.domainsText)
  if (!domains.length) {
    errors.domains = '至少填写一个域名'
  } else if (domains.length > 16) {
    errors.domains = '每个站点最多 16 个域名'
  } else {
    const invalid = domains.find(
      (domain) => domain.length > 253 || !isValidDomainOrIP(domain),
    )
    if (invalid) errors.domains = `${invalid} 不是有效域名或 IP 地址（仅支持 ASCII）`
  }

  if (form.runtime === 'php' && !PHP_VERSION_PATTERN.test(form.phpVersion.trim())) {
    errors.phpVersion = 'PHP 版本格式应类似 8.3'
  }

  if (form.runtime === 'proxy') {
    const upstream = form.upstream.trim()
    if (!upstream) errors.upstream = '反向代理需要上游地址'
    else if (!isValidUpstream(upstream)) {
      errors.upstream = '只接受 http:// 或 https:// 地址、host:port 或 unix:/path'
    }
  }

  const version = Number(form.templateVersion)
  if (!form.templateVersion.trim() || !Number.isInteger(version) || version < 1) {
    errors.templateVersion = '模板版本需为正整数'
  }

  const root = form.root.trim()
  if (root) {
    const base = options.webRoot.replace(/\/+$/, '')
    if (!ROOT_PATTERN.test(root)) {
      errors.root = '根目录必须是绝对路径，且不能包含空格或特殊字符'
    } else if (root.includes('..')) {
      errors.root = '根目录不能包含 ..'
    } else if (base && root === base) {
      errors.root = '根目录不能是站点根目录本身'
    } else if (base && !root.startsWith(`${base}/`)) {
      errors.root = `根目录必须位于 ${base} 下`
    }
  }

  return errors
}

export function payloadFromForm(form: SiteFormState, base?: Site | null): Partial<Site> {
  const runtime = form.runtime
  const payload: Partial<Site> = {
    ...(base ?? {}),
    id: form.id.trim(),
    name: form.name.trim(),
    category: form.category.trim() || DEFAULT_SITE_CATEGORY,
    domains: parseDomains(form.domainsText),
    root: form.root.trim(),
    runtime,
    template: runtime,
    template_version: Number(form.templateVersion) || 2,
    listen: 80,
    php_version: '',
    upstream: '',
  }
  if (runtime === 'php') payload.php_version = form.phpVersion.trim()
  if (runtime === 'proxy') payload.upstream = form.upstream.trim()
  return payload
}
