import {
  inject,
  onBeforeUnmount,
  provide,
  reactive,
  watch,
  type InjectionKey,
} from 'vue'

export interface SettingsDirtyEntry {
  id: string
  label: string
  tab: string
  dirty: boolean
}

interface DirtyRegistry {
  entries: Record<string, SettingsDirtyEntry>
  report: (entry: SettingsDirtyEntry) => void
  remove: (id: string) => void
}

const DIRTY_KEY: InjectionKey<DirtyRegistry> = Symbol('saopanel-settings-dirty')

// The settings page owns one save boundary per section, but the operator needs
// one page-level answer to "will leaving lose something?". Sections register
// their own dirty flag instead of every card being lifted into the page.
export function provideSettingsDirtyRegistry() {
  const entries = reactive<Record<string, SettingsDirtyEntry>>({})
  provide(DIRTY_KEY, {
    entries,
    report(entry) {
      entries[entry.id] = entry
    },
    remove(id) {
      delete entries[id]
    },
  })
  return entries
}

export function useSettingsDirtyFlag(
  id: string,
  label: string,
  tab: string,
  dirty: () => boolean,
) {
  const registry = inject(DIRTY_KEY, null)
  if (!registry) return
  watch(
    () => dirty(),
    (value) => registry.report({ id, label, tab, dirty: value }),
    { immediate: true },
  )
  onBeforeUnmount(() => registry.remove(id))
}
