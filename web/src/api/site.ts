// The site endpoints: the model, what nginx says about it, and one probe.
// Same shape as api/cron.ts — JSON in, JSON out, errors carry a code.

export type SiteRuntime = 'static' | 'php' | 'proxy'
export type NginxSiteState = 'managed' | 'unmanaged' | 'missing' | ''

export interface SiteProbe {
  status: number
  ok: boolean
  error?: string
  took_ms: number
}

export interface Site {
  id: string
  name: string
  domains: string[]
  root: string
  runtime: SiteRuntime
  listen: number
  config_path?: string
  // What `nginx -T` says: managed means our file is loaded, unmanaged means
  // another file claims the domain, missing means nothing does.
  in_nginx: boolean
  nginx_file?: string
  nginx_state?: NginxSiteState
  conflict?: string
  probe?: SiteProbe
  created_at: string
  updated_at: string
}

export interface NginxState {
  ok: boolean
  code?: string
  msg?: string
  bin?: string
}

export interface SiteList {
  sites: Site[]
  count: number
  nginx: NginxState
  conf_dir: string
  // The tree a new root defaults to. The form shows it instead of deriving it
  // from conf_dir: they are different parents, and a wrong placeholder is a
  // promise the form cannot keep.
  web_root: string
}

export class SiteError extends Error {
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
      const body = (await response.json()) as { error?: { code?: string; message?: string; msg?: string } }
      if (body.error?.code) code = body.error.code
      message = body.error?.message ?? body.error?.msg ?? message
    } catch {
      // A proxy answered with HTML; the status is all we have.
    }
    throw new SiteError(code, message)
  }
  return (await response.json()) as T
}

export async function listSites(): Promise<SiteList> {
  return read<SiteList>(await fetch('/api/site/sites'))
}

// saveSite posts a new site and puts an existing one. The distinction is
// created_at, not the id: a create that reused an existing id would otherwise
// silently overwrite that site instead of saying it is taken.
export async function saveSite(
  site: Partial<Site>,
): Promise<{ site: Site; warnings: string[] }> {
  const existing = !!site.created_at
  const url = existing ? `/api/site/sites/${encodeURIComponent(site.id ?? '')}` : '/api/site/sites'
  return read<{ site: Site; warnings: string[] }>(
    await fetch(url, {
      method: existing ? 'PUT' : 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(site),
    }),
  )
}

export async function deleteSite(id: string): Promise<void> {
  await read<unknown>(await fetch(`/api/site/sites/${encodeURIComponent(id)}`, { method: 'DELETE' }))
}

export async function probeSite(id: string): Promise<SiteProbe> {
  const body = await read<{ probe: SiteProbe }>(
    await fetch(`/api/site/sites/${encodeURIComponent(id)}/probe`, { method: 'POST' }),
  )
  return body.probe
}

// previewSite renders the file the save would write, without touching the host.
export async function previewSite(site: Partial<Site>): Promise<string> {
  const body = await read<{ conf: string }>(
    await fetch('/api/site/preview', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(site),
    }),
  )
  return body.conf
}
