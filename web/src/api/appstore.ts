// The store endpoints: list, and one POST per action. Same shape as api.ts —
// JSON in, JSON out, errors carry a code the page can map.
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

export interface AppIndexRefresh extends AppIndexStatus {
  apps: AppView[]
}

export interface AppUpgradeResult {
  job?: { id: string; status: string }
  apps: AppView[]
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
      const body = (await response.json()) as { error?: { code?: string; msg?: string } }
      if (body.error?.code) code = body.error.code
      if (body.error?.msg) message = body.error.msg
    } catch {
      // A proxy answered with HTML; the status is all we have.
    }
    throw new AppError(code, message)
  }
  return (await response.json()) as T
}

export async function listApps(): Promise<AppView[]> {
  const body = await read<{ apps: AppView[] }>(await fetch('/api/appstore/apps'))
  return body.apps ?? []
}

export async function getIndex(): Promise<AppIndexStatus> {
  return read<AppIndexStatus>(await fetch('/api/appstore/index'))
}

export async function refreshIndex(): Promise<AppIndexRefresh> {
  return read<AppIndexRefresh>(await fetch('/api/appstore/refresh', { method: 'POST' }))
}

/** action is install | uninstall | start | stop | reload. */
export async function act(action: string, id: string): Promise<AppView[]> {
  const body = await read<{ apps: AppView[] }>(
    await fetch(`/api/appstore/${action}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  )
  return body.apps ?? []
}

export async function upgradeApp(id: string): Promise<AppUpgradeResult> {
  return read<AppUpgradeResult>(
    await fetch('/api/appstore/upgrade', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    }),
  )
}

/**
 * reloadApp asks the service manager to re-read the app's configuration without
 * restarting it. It is the one action that finishes inside the request: nothing
 * is written, so a failure leaves the running process on its previous config.
 */
export async function reloadApp(id: string): Promise<AppView[]> {
  return act('reload', id)
}
