// Session and module state. Plain reactive objects instead of Pinia: two
// stores do not justify a dependency, and this keeps the bundle smaller on a
// 1C1G box.

import { reactive } from 'vue'
import { api, type ModuleInfo, type User } from './api'

export const session = reactive({
  loaded: false,
  authenticated: false,
  setupRequired: false,
  twoFactorSetupRequired: false,
  mustChangePassword: false,
  dev: false,
  user: null as User | null,
})

let sessionInFlight: Promise<void> | null = null
let sessionAttemptAt = 0
let sessionGeneration = 0

// Reuse a request in flight for normal concurrent callers, but never let a
// hung request block an explicit retry (for example after the login page has
// waited out the bootstrap budget).
const SESSION_REUSE_MS = 5000

export function loadSession(force = false): Promise<void> {
  if (session.loaded && !force) return Promise.resolve()
  if (sessionInFlight && !force && Date.now() - sessionAttemptAt < SESSION_REUSE_MS) {
    return sessionInFlight
  }
  const generation = ++sessionGeneration
  sessionAttemptAt = Date.now()
  const attempt = api
    .session()
    .then((info) => {
      // A newer attempt (or a logout) won; drop this stale response.
      if (generation !== sessionGeneration) return
      session.authenticated = info.authenticated
      session.setupRequired = info.setup_required
      session.twoFactorSetupRequired = !!info.two_factor_setup_required
      session.mustChangePassword =
        !!info.must_change_password || !!info.user?.must_change_password
      session.dev = !!info.dev
      session.user = info.user ?? null
      session.loaded = true
    })
    .finally(() => {
      if (generation === sessionGeneration) sessionInFlight = null
    })
  sessionInFlight = attempt
  return attempt
}

export function clearSession(): void {
  // Invalidate any response still on the wire so it cannot re-authenticate a
  // session we just dropped.
  sessionGeneration += 1
  sessionInFlight = null
  session.authenticated = false
  session.user = null
  session.twoFactorSetupRequired = false
  session.mustChangePassword = false
}

export const menu = reactive({
  loaded: false,
  modules: [] as ModuleInfo[],
  groups: [] as string[],
  disabled: [] as string[],
})

let modulesInFlight: Promise<void> | null = null
let modulesGeneration = 0

export function loadModules(force = false): Promise<void> {
  if (menu.loaded && !force) return Promise.resolve()
  if (modulesInFlight && !force) return modulesInFlight
  const generation = ++modulesGeneration
  const attempt = api
    .modules()
    .then((res) => {
      if (generation !== modulesGeneration) return
      // The API returns all 15 modules with an explicit flag. Navigation only
      // shows the ones that are actually on: a switched-off module has no
      // route, no requests and no menu entry.
      menu.modules = res.modules.filter((m) => m.enabled)
      menu.groups = res.groups
      menu.disabled = res.disabled
      menu.loaded = true
    })
    .finally(() => {
      if (generation === modulesGeneration) modulesInFlight = null
    })
  modulesInFlight = attempt
  return attempt
}

export function moduleByPath(path: string): ModuleInfo | undefined {
  return menu.modules.find((m) => m.path === path)
}
