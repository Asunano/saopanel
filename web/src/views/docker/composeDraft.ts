// P11: the one shape the Compose create form and its shelves share. The form is
// presentational: it reads and writes this draft, never a private copy, so the
// create modal can keep a draft while the other mode is mounted. YAML preview
// here is deliberately shallow — the agent's validator remains authoritative.
//
// The same file also owns the two validations the shell needs before it offers
// a save, so the modal and the create shell cannot drift from each other.

export interface ComposeDraft {
  project: string
  projectDir: string
  yaml: string
  env: string
  pull: boolean
}

export const EMPTY_COMPOSE_DRAFT: ComposeDraft = {
  project: '',
  projectDir: '',
  yaml: '',
  env: '',
  pull: false,
}

// The Docker Compose CLI's own project-name grammar, verified against the
// installed plugin: `docker compose --project-name Foo.Bar config` and
// `… --project-name foo.bar` both exit 1 with "invalid project name … must
// consist only of lowercase alphanumeric characters, hyphens, and underscores".
// The panel refuses such a name before the save, because the agent would
// otherwise store the file and only then fail on `compose up`.
export const COMPOSE_PROJECT_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/
export const COMPOSE_PROJECT_RULE = '1–64 位，以小写字母或数字开头，仅可含小写字母、数字、_、-'

export interface ComposeDraftProblems {
  project: string
  yaml: string
  projectDir: string
}

export function projectNameProblem(name: string): string {
  if (!name.trim()) {
    return '请填写项目名，或在 compose.yaml 顶层加 name:（没有 name 时可用首个 service 名）'
  }
  if (!COMPOSE_PROJECT_RE.test(name.trim())) {
    return `项目名需 ${COMPOSE_PROJECT_RULE}`
  }
  return ''
}

/** Where a resolved project name came from; the form shows it beside the field. */
export type ComposeProjectNameSource = 'explicit' | 'name' | 'service' | ''

export interface ComposeResolvedProjectName {
  name: string
  source: ComposeProjectNameSource
}

export interface ComposeYamlNames {
  /** Top-level `name:` (Compose spec); empty when absent or blank. */
  name: string
  /** First key under top-level `services:`; empty when none is found. */
  firstService: string
}

// A shallow indentation scan, like previewCompose: no YAML dependency and no
// claim to parse YAML. It reads the two names Compose itself would use — the
// top-level `name:` and the first service key — so an empty project field can
// resolve to a real project name instead of a silently invented one.
export function composeYamlNames(yaml: string): ComposeYamlNames {
  let name = ''
  let firstService = ''
  let section = ''
  for (const raw of yaml.split(/\r?\n/)) {
    const trimmed = raw.trim()
    if (!trimmed || trimmed.startsWith('#')) continue
    const indent = raw.length - raw.trimStart().length
    if (indent === 0) {
      const header = /^([A-Za-z0-9_.-]+):\s*(.*)$/.exec(trimmed)
      section = header?.[1] ?? ''
      if (section === 'name' && !name) name = scalarValue(header?.[2] ?? '')
      continue
    }
    if (section !== 'services' || firstService) continue
    firstService = /^([A-Za-z0-9_.-]+):/.exec(trimmed)?.[1] ?? ''
  }
  return { name, firstService }
}

// Explicit input wins; then the Compose file's own name; then the first
// service as a practical fallback; otherwise no name, which the form reports as
// an error rather than guessing.
export function resolveComposeProject(
  draft: Pick<ComposeDraft, 'project' | 'yaml'>,
): ComposeResolvedProjectName {
  const explicit = draft.project.trim()
  if (explicit) return { name: explicit, source: 'explicit' }
  const names = composeYamlNames(draft.yaml)
  if (names.name) return { name: names.name, source: 'name' }
  if (names.firstService) return { name: names.firstService, source: 'service' }
  return { name: '', source: '' }
}

export function resolveComposeProjectName(draft: Pick<ComposeDraft, 'project' | 'yaml'>): string {
  return resolveComposeProject(draft).name
}

/** The form prints where a resolved name came from, never a bare guess. */
export function projectNameSourceLabel(source: ComposeProjectNameSource): string {
  if (source === 'name') return 'compose.yaml 顶层 name'
  if (source === 'service') return '首个 service 名'
  return ''
}

// An empty field is allowed only when the YAML resolves a name; that name still
// has to pass the agent's own grammar, because it becomes the request path.
function composeDraftProjectProblem(draft: ComposeDraft): string {
  const explicit = draft.project.trim()
  if (explicit) return projectNameProblem(explicit)
  const resolved = resolveComposeProject(draft)
  if (!resolved.name) return projectNameProblem('')
  if (!COMPOSE_PROJECT_RE.test(resolved.name)) {
    return `compose.yaml 推断的项目名“${resolved.name}”无效：项目名需 ${COMPOSE_PROJECT_RULE}；也可直接填写项目名`
  }
  return ''
}

export function composeYamlProblem(yaml: string): string {
  if (!yaml.trim()) return '请粘贴 compose.yaml 内容'
  if (!/^\s*services\s*:\s*(#.*)?$/m.test(yaml)) return 'compose.yaml 必须包含顶层 services:'
  if (!composeHasService(yaml)) return 'compose.yaml 的 services: 下还没有服务'
  return ''
}

// Structural, not policy: a `services:` block with no service key would be
// rejected by the agent's parser ("必须包含 services"). Quoted keys are valid
// YAML and count as services; a flow-style `services: {}` is deliberately left
// to the agent, because this scanner does not parse YAML.
function composeHasService(yaml: string): boolean {
  let inServices = false
  for (const raw of yaml.split(/\r?\n/)) {
    const trimmed = raw.trim()
    if (!trimmed || trimmed.startsWith('#')) continue
    const indent = raw.length - raw.trimStart().length
    if (indent === 0) {
      inServices = /^services\s*:\s*(#.*)?$/.test(trimmed)
      continue
    }
    if (inServices && /^([A-Za-z0-9_.-]+|"[^"]+"|'[^']+'):\s*/.test(trimmed)) {
      return true
    }
  }
  return false
}

// A default directory (or an empty custom value, which the agent reads as
// "use the default") needs no local grammar check. A real custom path gets the
// cheap half of the agent's rule set; the rest is enforced server-side.
export function projectDirProblem(dir: string, defaultDir: string): string {
  const value = dir.trim()
  if (!value || value === defaultDir) return ''
  if (!value.startsWith('/')) return '自定义项目目录必须是绝对路径'
  if (value === '/') return '不能使用根目录 /'
  if (value.split('/').includes('..')) return '目录不能包含 ..'
  if (value.includes('docker.sock')) return '目录不能指向 docker.sock'
  if (/^\/(proc|sys|dev)(\/|$)/.test(value)) return '目录不能位于 /proc、/sys 或 /dev'
  return ''
}

export function composeDraftProblems(
  draft: ComposeDraft,
  defaultProjectDir: string,
): ComposeDraftProblems {
  return {
    project: composeDraftProjectProblem(draft),
    yaml: composeYamlProblem(draft.yaml),
    projectDir: projectDirProblem(draft.projectDir, defaultProjectDir),
  }
}

export function draftIsValid(problems: ComposeDraftProblems): boolean {
  return !problems.project && !problems.yaml && !problems.projectDir
}

export interface ComposeBindPreview {
  source: string
  target: string
  resolved: string
}

/**
 * One risky setting the preview surfaced. Warnings never gate the save: the
 * agent accepts these configurations and reports them back on save; this type
 * only names the service and key so the panel can explain the risk.
 */
export interface ComposePreviewWarning {
  /** Service whose configuration triggers the warning. */
  service: string
  /** The YAML key carrying the risky value (privileged, cap_add, volumes…). */
  key: string
  message: string
}

export interface ComposePreview {
  services: string[]
  networks: string[]
  binds: ComposeBindPreview[]
  /** Risky settings; advisory only, never a save gate. */
  warnings: ComposePreviewWarning[]
}

// A tiny indentation scanner for the preview panel. It intentionally does not
// claim to parse YAML: it finds service names, top-level networks, relative
// binds and the handful of risky keys worth a second look. Risky settings are
// allowed now, so they are warnings with a service/key, not save blockers.
export function previewCompose(yaml: string, projectDir: string): ComposePreview {
  const services: string[] = []
  const networks: string[] = []
  const binds: ComposeBindPreview[] = []
  const warnings: ComposePreviewWarning[] = []
  let section = ''
  let service = ''
  let serviceIndent = -1
  let volumesIndent = -1
  let networkIndent = -1
  let riskListKey = ''
  let riskListIndent = -1

  const addWarning = (target: string, key: string, message: string) => {
    if (!warnings.some((item) => item.service === target && item.key === key && item.message === message)) {
      warnings.push({ service: target, key, message })
    }
  }

  const inspectVolume = (item: string) => {
    if (item.includes('/var/run/docker.sock')) {
      addWarning(service, 'volumes', '挂载 docker.sock：容器可以控制宿主 Docker')
      return
    }
    const source = item.split(':')[0] ?? ''
    const target = item.split(':')[1] ?? ''
    if (!source) return
    if (source.startsWith('/')) {
      addWarning(service, 'volumes', `绝对路径 bind ${source}：直接读写宿主目录`)
      return
    }
    if (source.startsWith('./') || source.startsWith('../')) {
      if (source.split('/').includes('..')) {
        addWarning(service, 'volumes', `相对 bind ${source}：越过项目目录`)
        return
      }
      binds.push({ source, target, resolved: resolveBind(projectDir, source) })
    }
  }

  // The long volume syntax names its host path on a `source:` line; a relative
  // source without `..` stays inside the project like the short syntax.
  const inspectVolumeSource = (source: string) => {
    if (!source) return
    if (source.includes('/var/run/docker.sock')) {
      addWarning(service, 'volumes', '挂载 docker.sock：容器可以控制宿主 Docker')
      return
    }
    if (source.startsWith('/')) {
      addWarning(service, 'volumes', `绝对路径 bind ${source}：直接读写宿主目录`)
      return
    }
    if (source.startsWith('.') && source.split('/').includes('..')) {
      addWarning(service, 'volumes', `相对 bind ${source}：越过项目目录`)
    }
  }

  const riskMessage = (key: string, detail: string): string => {
    if (key === 'cap_add') return detail ? `增加容器能力：${detail}` : '增加容器能力'
    return detail ? `直通宿主设备：${detail}` : '直通宿主设备'
  }

  for (const raw of yaml.split(/\r?\n/)) {
    const trimmed = raw.trim()
    if (!trimmed || trimmed.startsWith('#')) continue
    const indent = raw.length - raw.trimStart().length

    if (indent === 0) {
      const header = /^([A-Za-z0-9_.-]+):\s*(.*)$/.exec(trimmed)
      if (header) {
        section = header[1] ?? ''
        service = ''
        serviceIndent = -1
        volumesIndent = -1
        networkIndent = -1
        riskListKey = ''
        riskListIndent = -1
        continue
      }
    }
    if (indent === 0 || !section) continue

    if (section === 'networks') {
      if (networkIndent < 0) networkIndent = indent
      if (indent !== networkIndent) continue
      const name = /^([A-Za-z0-9_.-]+):/.exec(trimmed)?.[1]
      if (name && !networks.includes(name)) networks.push(name)
      continue
    }
    if (section !== 'services') continue

    if (service && indent <= serviceIndent) {
      service = ''
      serviceIndent = -1
      volumesIndent = -1
      riskListKey = ''
      riskListIndent = -1
    }
    if (!service) {
      const name = /^([A-Za-z0-9_.-]+):\s*$/.exec(trimmed)?.[1]
      if (name) {
        service = name
        serviceIndent = indent
        if (!services.includes(name)) services.push(name)
      }
      continue
    }
    // Volumes: a short-syntax list item, or the long syntax's `source:` line.
    if (volumesIndent >= 0 && indent > volumesIndent) {
      if (trimmed.startsWith('-')) {
        const item = unquote(trimmed.slice(1).trim())
        inspectVolume(item)
        const mapSource = /^source:\s*(.*)$/.exec(item)
        if (mapSource) inspectVolumeSource(unquote(mapSource[1] ?? ''))
        continue
      }
      const mapProp = /^([A-Za-z0-9_.-]+):\s*(.*)$/.exec(trimmed)
      if (mapProp?.[1] === 'source') inspectVolumeSource(unquote(mapProp[2] ?? ''))
      continue
    }

    // A block list under cap_add/devices: every item is its own risky value.
    if (riskListKey && indent > riskListIndent && trimmed.startsWith('-')) {
      addWarning(service, riskListKey, riskMessage(riskListKey, unquote(trimmed.slice(1).trim())))
      continue
    }
    if (riskListKey && (!trimmed.startsWith('-') || indent <= riskListIndent)) {
      riskListKey = ''
      riskListIndent = -1
    }

    const prop = /^([A-Za-z0-9_.-]+):\s*(.*)$/.exec(trimmed)
    if (!prop) continue
    const key = prop[1] ?? ''
    const value = unquote(prop[2] ?? '')
    if (key !== 'volumes') volumesIndent = -1
    if (key === 'volumes') {
      volumesIndent = indent
      continue
    }
    if (key === 'privileged' && isTrue(value)) {
      addWarning(service, key, 'true：容器获得接近宿主 root 的权限，请确认确实需要')
    }
    if (['network_mode', 'pid', 'ipc', 'userns_mode'].includes(key) && value === 'host') {
      addWarning(service, key, 'host：与宿主共享命名空间，请确认确实需要')
    }
    if (key === 'cap_add' || key === 'devices') {
      if (value) addWarning(service, key, riskMessage(key, value))
      else {
        // The values are on the following block-list lines.
        riskListKey = key
        riskListIndent = indent
      }
    }
  }

  return { services, networks, binds, warnings }
}

function unquote(value: string): string {
  if (value.length >= 2 && value.startsWith('"') && value.endsWith('"')) return value.slice(1, -1)
  if (value.length >= 2 && value.startsWith("'") && value.endsWith("'")) return value.slice(1, -1)
  return value
}

// A single scalar value from a `key: value` line: drop a trailing comment (only
// when it is separated by whitespace, so `a#b` survives as written) and then the
// surrounding quotes.
function scalarValue(value: string): string {
  const trimmed = value.trim()
  if (!trimmed || trimmed.startsWith('#')) return ''
  const comment = /\s#/.exec(trimmed)?.index ?? -1
  const head = (comment >= 0 ? trimmed.slice(0, comment) : trimmed).trim()
  return unquote(head)
}

function isTrue(value: string): boolean {
  return value === 'true' || value === 'True' || value === 'yes'
}

/**
 * The agent's accepted-risk warnings as one display line. Empty when there is
 * nothing to say. The save already succeeded, so this is never an error and
 * never feeds back into the save gate.
 */
export function composeWarningNotice(warnings?: string[]): string {
  const list = (warnings ?? []).map((item) => item.trim()).filter(Boolean)
  if (!list.length) return ''
  return `保存成功，但存在风险配置：${list.join('；')}`
}

/** Resolve a relative bind for display; the agent resolves the real path. */
function resolveBind(base: string, source: string): string {
  const relative = source.replace(/^\.\//, '')
  if (!base) return `<项目目录>/${relative}`
  const parts = `${base}/${relative}`.split('/')
  const out: string[] = []
  for (const part of parts) {
    if (!part || part === '.') continue
    if (part === '..') out.pop()
    else out.push(part)
  }
  return `/${out.join('/')}`
}
