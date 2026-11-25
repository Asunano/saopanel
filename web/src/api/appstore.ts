// The store endpoints: list, and one POST per action. Same shape as api.ts —
// JSON in, JSON out, errors carry a code the page can map.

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
  kind?: 'service' | 'webapp'
  summary: string
  capabilities: string[]
  ports: number[]
  state: 'not_installed' | 'installing' | 'running' | 'stopped' | 'removing'
  installed_version?: string
  message?: string
  progress?: AppProgress
  webapp_url?: string
  auth_user?: string
  web_root?: string
}

export interface WebAppCredential {
  id: string
  webapp_url?: string
  auth_user?: string
  auth_password?: string
}

export interface InstallOptions {
  domain?: string
  db_host?: string
  db_port?: number
}

export class AppError extends Error {
  constructor(
    readonly code: string,
    message: string,
  ) {
    super(message)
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

/** action is install | uninstall | start | stop. */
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

/** install may need a domain and a database endpoint for a Web App. */
export async function installApp(
  id: string,
  options: InstallOptions = {},
): Promise<{ apps: AppView[]; webapp?: WebAppCredential }> {
  const body = await read<{ apps: AppView[]; webapp?: WebAppCredential }>(
    await fetch('/api/appstore/install', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, ...options }),
    }),
  )
  return { apps: body.apps ?? [], webapp: body.webapp }
}
