import { ref, watch } from 'vue'
import { listServerDatabases, listServerUsers } from '../../../api/database'

// Header summary for the embedded work card. Counts come from the same v1
// reads the tabs use; when either read fails the card falls back to the
// honest single-instance label instead of inventing numbers.
export function useServerCounts(source: () => string | undefined) {
  const summary = ref('单实例')

  async function load() {
    const id = source()
    if (!id) {
      summary.value = '单实例'
      return
    }
    try {
      const [databases, users] = await Promise.all([
        listServerDatabases(id),
        listServerUsers(id),
      ])
      if (source() !== id) return
      summary.value = `单实例 · ${databases.databases.length} 个数据库 · ${users.users.length} 个账号`
    } catch {
      if (source() === id) summary.value = '单实例'
    }
  }

  watch(source, load, { immediate: true })
  return { summary, load }
}
