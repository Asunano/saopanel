// Session and module state. Plain reactive objects instead of Pinia: two
// stores do not justify a dependency, and this keeps the bundle smaller on a
// 1C1G box.

import { reactive } from 'vue'
import { api, type ModuleInfo, type User } from './api'

export const session = reactive({
  loaded: false,
  authenticated: false,
  setupRequired: false,
  dev: false,
  user: null as User | null,
})

export async function loadSession(): Promise<void> {
  const info = await api.session()
  session.authenticated = info.authenticated
  session.setupRequired = info.setup_required
  session.dev = !!info.dev
  session.user = info.user ?? null
  session.loaded = true
}

export function clearSession(): void {
  session.authenticated = false
  session.user = null
}

export const menu = reactive({
  loaded: false,
  modules: [] as ModuleInfo[],
  groups: [] as string[],
  disabled: [] as string[],
})

export async function loadModules(force = false): Promise<void> {
  if (menu.loaded && !force) return
  const res = await api.modules()
  menu.modules = res.modules
  menu.groups = res.groups
  menu.disabled = res.disabled
  menu.loaded = true
}

export function moduleByPath(path: string): ModuleInfo | undefined {
  return menu.modules.find((m) => m.path === path)
}
