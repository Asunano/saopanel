// Trash state lives outside the browser composable: the two panels share a
// page but not their loading/error lifecycles, and a restore has to refresh
// the directory listing too.

import { ref } from 'vue'
import {
  clearTrash,
  describeFileError,
  listTrash,
  purgeTrashEntry,
  restoreTrashEntry,
  type FileTrashEntry,
} from '../../api/file'
import { toast } from '../../components/ui'

export function useFileTrash(onRestored?: () => Promise<unknown>) {
  const entries = ref<FileTrashEntry[]>([])
  const keepDays = ref(7)
  const root = ref('')
  const loading = ref(false)
  const busy = ref(false)
  const error = ref('')

  async function load(): Promise<void> {
    loading.value = true
    error.value = ''
    try {
      const res = await listTrash()
      entries.value = res.entries ?? []
      keepDays.value = res.keep_days ?? 7
      root.value = res.root ?? ''
    } catch (e) {
      entries.value = []
      error.value = describeFileError(e)
    } finally {
      loading.value = false
    }
  }

  async function restore(id: string): Promise<boolean> {
    busy.value = true
    try {
      await restoreTrashEntry(id)
      toast.success('恢复成功')
      await load()
      if (onRestored) await onRestored()
      return true
    } catch (e) {
      toast.error(`恢复失败：${describeFileError(e)}`)
      return false
    } finally {
      busy.value = false
    }
  }

  async function purge(id: string): Promise<boolean> {
    busy.value = true
    try {
      await purgeTrashEntry(id)
      toast.success('已彻底删除')
      await load()
      return true
    } catch (e) {
      toast.error(`彻底删除失败：${describeFileError(e)}`)
      return false
    } finally {
      busy.value = false
    }
  }

  async function clearAll(): Promise<boolean> {
    busy.value = true
    try {
      const res = await clearTrash()
      toast.success(`已清空回收站（${res.removed ?? 0} 项）`)
      await load()
      return true
    } catch (e) {
      toast.error(`清空回收站失败：${describeFileError(e)}`)
      return false
    } finally {
      busy.value = false
    }
  }

  return { entries, keepDays, root, loading, busy, error, load, restore, purge, clearAll }
}
