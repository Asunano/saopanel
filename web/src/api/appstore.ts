// The app store client. The installed-app ledger, the index status, the index
// refresh and every lifecycle action are the node agent's v1 surface
// (/api/v1/apps...) through the panel BFF; no legacy panel module route is used
// by this file any more.
//
// v1 answers one envelope, so v1() below unwraps it and keeps the AppError
// contract the pages already map: a non-2xx is an AppError from read(), and a
// 2xx that carries ok:false becomes the same error instead of empty data.
import { localizeApiMessage } from '../errors'

export interface AppProgress {
  percent: number
  step: string
  op: string
}

export interface AppView {
  id: string
  name: string
  version: string
  build: string
  summary: string
  capabilities: string[]
  /** 'files' has no process of its own: the server that serves it is another app. */
  kind: '' | 'files'
  /** The process model: systemd, docker, or files. */
  runtime: 'systemd' | 'docker' | 'files'
  /** Capabilities that must exist before this app can be installed. */
  requires: string[]
  ports: number[]
  image?: string
  container_name?: string
  container_state?: string
  container_health?: string
  container_error?: string
  state: 'not_installed' | 'installing' | 'running' | 'stopped' | 'removing'
  installed_version?: string
  /** The installed version/build differs from the indexed manifest. */
  update_available?: boolean
  message?: string
  progress?: AppProgress
  // The v1 ledger fields. They are optional because the page model also holds
  // catalogue-only rows, which have no ledger row behind them.
  /** The per-app validator the node sent with the row. */
  etag?: string
  /** v1's resource_version: the concurrency counter, not the app version. */
  resource_version?: number
  /** The version directory the row is installed from. */
  version_dir?: string
  /** The systemd unit, or the container name for a docker-backed app. */
  unit?: string
  updated_at?: string
}

export interface AppIndexStatus {
  configured: boolean
  /** local = packaged manifests, signed = verified cache, unconfigured = bad/missing env. */
  mode: 'local' | 'signed' | 'unconfigured'
  source: string
  generated_at: string
  last_refresh_at: string
  last_error: string
  last_error_code?: string
  manifest_count: number
  cached: boolean
}

/**
 * AppIndexRefresh is what the page keeps after a refresh: the node's index
 * status plus the rows it renders. Only the status comes from the refresh
 * route; `apps` is the catalogue read taken right after, because a refresh
 * changes the catalogue and not the installed ledger.
 */
export interface AppIndexRefresh extends AppIndexStatus {
  apps: AppView[]
}

export interface AppUpgradeResult {
  job?: { id: string; status: string }
  apps: AppView[]
}

/** One installed provider that shares a capability with an installable app. */
export interface AppConflict {
  app: AppView
  capability: string
}

/**
 * appConflict finds the installed app that prevents installing app.
 *
 * Capabilities describe what an app provides (nginx and OpenResty both provide
 * web-server and both bind 80/443), so two installed providers of the same
 * capability cannot coexist. The backend enforces the same rule; the store
 * computes it too so the card and confirmation dialog can warn before submit.
 */
export function appConflict(app: AppView, apps: AppView[]): AppConflict | null {
  if (app.state !== 'not_installed') return null
  for (const capability of app.capabilities) {
    const other = apps.find(
      (row) =>
        row.id !== app.id &&
        row.state !== 'not_installed' &&
        row.capabilities.includes(capability),
    )
    if (other) return { app: other, capability }
  }
  return null
}

export class AppError extends Error {
  readonly rawMessage: string

  constructor(
    readonly code: string,
    message: string,
  ) {
    super(localizeApiMessage(code, message))
    this.rawMessage = message
  }
}

async function read<T>(response: Response): Promise<T> {
  if (!response.ok) {
    let code = `http_${response.status}`
    let message = response.statusText
    try {
      const body = (await response.json()) as {
        error?: { code?: string; message?: string; msg?: string }
      }
      if (body.error?.code) code = body.error.code
      // v1 names the field message; the legacy module endpoints name it msg.
      if (body.error?.message) message = body.error.message
      else if (body.error?.msg) message = body.error.msg
    } catch {
      // A proxy answered with HTML; the status is all we have.
    }
    throw new AppError(code, message)
  }
  return (await response.json()) as T
}

// --- v1 wire DTOs (agent-api §9.3) -----------------------------------------
// One interface per payload the agent marshals, exactly as pkg/agentapi writes
// it. Anything the page does not read is left out rather than typed loosely.

interface V1App {
  id: string
  app_version: string
  version: number
  etag: string
  build: string
  version_dir: string
  state: string
  unit: string
  capabilities: string[]
  message: string
  updated_at: string
}

interface V1AppList {
  items: V1App[]
  has_more: boolean
}

// The installable catalogue is the node's manifest directory, not the ledger.
// It carries no installation state: the merge below is the only place the two
// sources meet, so a catalogue entry can never claim to be installed.
interface V1AppCatalogItem {
  id: string
  name: string
  version: string
  summary: string
  kind: string
  runtime: string
  ports: number[]
  requires: string[]
  capabilities?: string[]
  sha256: string
  manifest: string
  // Optional today: the v1 DTO does not send these, but a richer catalogue or
  // the legacy refresh rows may. Keeping them optional lets appView fill them
  // without inventing a value.
  build?: string
  image?: string
  container_name?: string
}

interface V1AppCatalog {
  items: V1AppCatalogItem[]
}

interface V1AppAction {
  job_id: string
  status: string
}

interface V1Error {
  code?: string
  message?: string
}

interface V1Envelope<T> {
  ok?: boolean
  data?: T
  error?: V1Error | null
}

async function v1<T>(path: string, init: RequestInit = {}): Promise<T> {
  const body = await read<V1Envelope<T>>(await fetch(path, init))
  if (!body || body.ok !== true || body.data === undefined) {
    throw new AppError(
      body?.error?.code ?? 'internal',
      body?.error?.message ?? '应用商店请求失败',
    )
  }
  return body.data
}

// APP_STATES is the documented lifecycle set (appstorerepo.State). The column
// has no CHECK, so an unknown value is mapped instead of trusted.
const APP_STATES: Array<AppView['state']> = [
  'not_installed',
  'installing',
  'running',
  'stopped',
  'removing',
]

function viewState(raw: string): AppView['state'] {
  const state = raw as AppView['state']
  // The ledger only holds installed rows, so an unreadable state is never
  // "not installed": 'stopped' keeps the row operable (start/stop/uninstall).
  return APP_STATES.includes(state) ? state : 'stopped'
}

// viewRuntime normalises a catalogue runtime word. The ledger names only the
// unit, so a row without catalogue metadata keeps the old derivation: a unit is
// a service, no unit runs no process of its own.
function viewRuntime(raw: string | undefined, unit: string): AppView['runtime'] {
  if (raw === 'systemd' || raw === 'docker' || raw === 'files') return raw
  return unit ? 'systemd' : 'files'
}

// viewKind maps the manifest's install shape. "files" is the only named shape;
// an empty kind is the historical systemd service, and a catalogue-less ledger
// row is files only when it has no unit.
function viewKind(item: V1AppCatalogItem | undefined, unit: string): AppView['kind'] {
  if (item?.kind === 'files' || item?.runtime === 'files') return 'files'
  if (item) return ''
  return unit ? '' : 'files'
}

// appView maps one installed ledger row to the page model, filling the display
// fields from the catalogue entry when one exists. The ledger stays the source
// of install state, capabilities and versions; the catalogue supplies name,
// summary, ports, requirements and the indexed version. update_available is a
// plain inequality because neither side is guaranteed to be strict semver.
function appView(app: V1App, catalog?: V1AppCatalogItem): AppView {
  const unit = app.unit ?? ''
  return {
    id: app.id,
    name: catalog?.name || app.id,
    version: catalog?.version || app.app_version,
    build: catalog?.build ?? app.build,
    summary: catalog?.summary ?? '',
    capabilities: app.capabilities ?? [],
    kind: viewKind(catalog, unit),
    runtime: viewRuntime(catalog?.runtime, unit),
    requires: catalog?.requires ?? [],
    ports: catalog?.ports ?? [],
    image: catalog?.image,
    container_name: catalog?.container_name,
    state: viewState(app.state),
    installed_version: app.app_version,
    update_available: catalog ? catalog.version !== app.app_version : false,
    message: app.message,
    etag: app.etag,
    resource_version: app.version,
    version_dir: app.version_dir,
    unit,
    updated_at: app.updated_at,
  }
}

// catalogView renders a manifest that has no ledger row: it is installable, not
// installed. Every field comes from the manifest; no install state is invented.
function catalogView(item: V1AppCatalogItem): AppView {
  return {
    id: item.id,
    name: item.name || item.id,
    version: item.version,
    build: item.build ?? '',
    summary: item.summary ?? '',
    capabilities: item.capabilities ?? [],
    kind: item.kind === 'files' || item.runtime === 'files' ? 'files' : '',
    runtime: viewRuntime(item.runtime, ''),
    requires: item.requires ?? [],
    ports: item.ports ?? [],
    image: item.image,
    container_name: item.container_name,
    state: 'not_installed',
  }
}

// listApps merges the installed ledger with the installable catalogue. The two
// reads run in parallel; a catalogue failure is contained (the ledger still
// renders), while a ledger failure is still the page's error because install
// state is the one thing a card cannot invent.
export async function listApps(): Promise<AppView[]> {
  const [ledger, catalog] = await Promise.all([
    v1<V1AppList>('/api/v1/apps'),
    v1<V1AppCatalog>('/api/v1/apps/catalog').catch(() => null),
  ])
  const catalogByID = new Map<string, V1AppCatalogItem>()
  for (const item of catalog?.items ?? []) {
    if (item?.id) catalogByID.set(item.id, item)
  }
  const rows = (ledger.items ?? []).map((app) => appView(app, catalogByID.get(app.id)))
  const known = new Set(rows.map((row) => row.id))
  for (const item of catalogByID.values()) {
    if (!known.has(item.id)) rows.push(catalogView(item))
  }
  return rows.sort((a, b) => a.id.localeCompare(b.id))
}

// The signed manifest index status is v1 (§9.3). Its nine fields are the ones
// the legacy panel route served, but the wire mode is a plain string, so the
// client narrows it instead of trusting the type.
interface V1AppIndexStatus {
  configured: boolean
  mode: string
  source: string
  generated_at: string
  last_refresh_at: string
  last_error: string
  last_error_code?: string
  manifest_count: number
  cached: boolean
}

// indexStatus maps the node's status to the page model. An unrecognized mode
// must not read as the healthy local catalogue: 'unconfigured' keeps the bar in
// its warning colour rather than claiming the packaged manifests are what the
// node serves.
function indexStatus(st: V1AppIndexStatus): AppIndexStatus {
  const mode: AppIndexStatus['mode'] =
    st.mode === 'signed' || st.mode === 'local' ? st.mode : 'unconfigured'
  return {
    configured: st.configured === true,
    mode,
    source: st.source ?? '',
    generated_at: st.generated_at ?? '',
    last_refresh_at: st.last_refresh_at ?? '',
    last_error: st.last_error ?? '',
    last_error_code: st.last_error_code,
    manifest_count: st.manifest_count ?? 0,
    cached: st.cached === true,
  }
}

export async function getIndex(): Promise<AppIndexStatus> {
  return indexStatus(await v1<V1AppIndexStatus>('/api/v1/apps/index'))
}

// refreshIndex re-verifies the signed index on the node (POST
// /v1/apps/index/refresh, agent-api §9.3). The agent answers synchronously with
// the same status payload as the read — no rows, no job — so the result is
// mapped through indexStatus() and the rows are reloaded here. A refresh is
// therefore slower than a read by design (it downloads and verifies a new
// generation), and a failure is an AppError carrying the agent's stable
// appstore_index_* code; the page keeps showing the previous status.
export async function refreshIndex(): Promise<AppIndexRefresh> {
  const status = indexStatus(
    await v1<V1AppIndexStatus>('/api/v1/apps/index/refresh', { method: 'POST' }),
  )
  // The reload is best-effort, like act(): the refresh already succeeded, and a
  // failed list read must not turn into a failed refresh.
  return { ...status, apps: await refreshedApps() }
}

// queueAction posts one lifecycle action. v1 answers 202 with the queued job,
// never with a list: the action runs as a node job and the app's new state
// arrives through the next list read.
async function queueAction(
  action: string,
  id: string,
  payload: Record<string, unknown> = {},
): Promise<V1AppAction> {
  return v1<V1AppAction>(`/api/v1/apps/${encodeURIComponent(id)}/${encodeURIComponent(action)}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })
}

// refreshedApps is act's compatibility half: callers assign the result to their
// list, so a queued action returns the current rows instead of nothing. A failed
// read is not an action failure — the job is already queued — and the pages poll
// the list again.
async function refreshedApps(): Promise<AppView[]> {
  try {
    return await listApps()
  } catch {
    return []
  }
}

/**
 * action is install | upgrade | start | stop | reload | uninstall.
 *
 * An uninstall must carry its typed confirmation (`confirm: id`) and, since
 * P9-2 M-5, the data choice (`keep_data`). The generic store keeps data, which is
 * what its confirmation text promises; the database page offers the explicit
 * keep/delete choice.
 */
export async function act(
  action: string,
  id: string,
  payload: Record<string, unknown> = {},
): Promise<AppView[]> {
  const body = action === 'uninstall' && !('confirm' in payload)
    ? { confirm: id, keep_data: true, ...payload }
    : payload
  await queueAction(action, id, body)
  return await refreshedApps()
}

export async function upgradeApp(id: string): Promise<AppUpgradeResult> {
  const job = await queueAction('upgrade', id)
  // Keep the old result shape: the page reads .apps and ignores the job.
  return { job: { id: job.job_id, status: job.status }, apps: await refreshedApps() }
}

/**
 * reloadApp asks the service manager to re-read the app's configuration without
 * restarting it. In v1 it is a queued job like every other action, so it returns
 * the refreshed list rather than the post-reload state.
 */
export async function reloadApp(id: string): Promise<AppView[]> {
  return act('reload', id)
}
