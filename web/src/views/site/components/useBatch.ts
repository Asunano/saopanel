// The list's selection and the two bulk actions over it. Bulk here means the
// row action in a loop, never a new endpoint: one refused id must not hide the
// ones that landed, so each failure names itself and the successes are counted.
import { computed, ref, watch, type Ref } from 'vue'
import { reportError, toast } from '../../../components/ui'
import { deleteSite, probeSite, type Site } from '../../../api/site'

export function useSiteBatch(
  sites: Ref<Site[]>,
  search: Ref<string>,
  refresh: () => Promise<void>,
) {
  // The selection is a promise about rows the operator can still see: it is
  // keyed by id, because a refresh replaces every row object with a new one.
  const selectedKeys = ref<(string | number)[]>([])

  // A bulk run is a loop of real requests: trashing one site makes the agent
  // validate and reload nginx, so ten of them is not a click that finishes
  // before the toast. The flag both shows that work and stops a second click
  // from starting the same loop again.
  const busy = ref(false)

  // A search narrows what is on screen, so a selection made against the old
  // result set no longer means what it did; it is dropped rather than rescoped.
  watch(search, () => {
    selectedKeys.value = []
  })

  // A refresh can drop rows (another tab, a delete elsewhere). An id that no
  // longer exists has nothing to act on, and keeping it would let the toolbar
  // promise a count the table no longer shows.
  function prune() {
    selectedKeys.value = selectedKeys.value.filter((key) =>
      sites.value.some((site) => site.id === key),
    )
  }

  // What a confirm should name. A count is a weaker promise than the rows
  // themselves, and the dialog cannot show the table's checkmarks, so up to
  // three ids are spelled out and a long selection is cut rather than silently
  // truncated.
  const selectedSummary = computed(() => {
    const keys = selectedKeys.value.map(String)
    return keys.length <= 3 ? keys.join('、') : `${keys.slice(0, 3).join('、')} 等 ${keys.length} 个`
  })

  // Probe answers live from nginx and the list response does not carry it, so
  // the results are written onto the rows and not followed by a refresh — that
  // would throw the answers away. Reachable and unreachable are counted apart,
  // because one broken site is not the story of the other nineteen.
  async function batchProbe() {
    const keys = selectedKeys.value.map(String)
    if (!keys.length || busy.value) return
    busy.value = true
    let up = 0
    let down = 0
    try {
      for (const id of keys) {
        try {
          const result = await probeSite(id)
          const row = sites.value.find((site) => site.id === id)
          if (row) row.probe = result
          if (result.ok) up += 1
          else down += 1
        } catch (e) {
          down += 1
          reportError(e, `探测 ${id} 失败`)
        }
      }
    } finally {
      busy.value = false
    }
    if (up) toast.success(`批量探测：${up} 个可达`)
    if (down) toast.warning(`批量探测：${down} 个不可达或失败`)
  }

  // Trashing is the detail page's delete in a loop. The endpoint's confirm must
  // equal the site id and has no default, so each request carries the id of the
  // row it is actually about: the popconfirm above names those rows, and no
  // row's value can stand in for another's. The version waits in the trash for
  // 30 days and the web root is never removed, both by the node's own rules.
  async function batchArchive() {
    const keys = selectedKeys.value.map(String)
    if (!keys.length || busy.value) return
    busy.value = true
    let done = 0
    try {
      for (const id of keys) {
        try {
          await deleteSite(id, id)
          done += 1
        } catch (e) {
          reportError(e, `移入回收站失败 ${id}`)
        }
      }
    } finally {
      busy.value = false
    }
    if (done) toast.success(`已移入回收站 ${done} 个站点，30 天内可恢复；网站目录保留`)
    selectedKeys.value = []
    await refresh()
  }

  return { selectedKeys, selectedSummary, busy, prune, batchProbe, batchArchive }
}
