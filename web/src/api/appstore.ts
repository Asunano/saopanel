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
  summary: string
  capabilities: string[]
  /** 'files' has no process of its own: the server that serves it is another app. */
  kind: '' | 'files'
  /** Capabilities that must exist before this app can be installed. */
  requires: string[]
  ports: number[]
  state: 'not_installed' | 'installing' | 'running' | 'stopped' | 'removing'
  installed_version?: string
  message?: string
  progress?: AppProgress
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

/**
 * reloadApp asks the service manager to re-read the app's configuration without
 * restarting it. It is the one action that finishes inside the request: nothing
 * is written, so a failure leaves the running process on its previous config.
 */
export async function reloadApp(id: string): Promise<AppView[]> {
  return act('reload', id)
}
