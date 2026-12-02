import { computed, onMounted, ref, watch } from 'vue'
import { toast } from '../../components/ui'
import {
  deleteTask,
  describeCronError,
  listTasks,
  runTask,
  toggleTask,
  type CronBackends,
  type CronJob,
  type CronPresets,
  type CronTask,
  type TaskType,
} from '../../api/cron'
import { taskSummary } from './format'

export type CronFilter = 'all' | TaskType

export function useCronPage() {
  const tasks = ref<CronTask[]>([])
  const backends = ref<CronBackends>({ internal: true, system: false })
  const presets = ref<CronPresets>({ web_root: '', logs: '', backups: '', database_backups: '' })
  const error = ref('')
  const loading = ref(true)
  const refreshing = ref(false)
  const busy = ref('')
  const typeFilter = ref<CronFilter>('all')
  const search = ref('')
  const page = ref(1)
  const pageSize = ref(20)

  const editing = ref(false)
  const editingTask = ref<Partial<CronTask> | null>(null)
  const historyTask = ref<CronTask | null>(null)
  const moreTask = ref<CronTask | null>(null)
  const removeTarget = ref<CronTask | null>(null)
  const removeOpen = ref(false)
  const removeError = ref('')
  const removeBusy = ref(false)

  // A root run, and re-enabling a disabled root task, are separate destructive
  // acts: each needs its own approval and typed name.
  const rootGate = ref<{ task: CronTask; action: 'save' | 'run' } | null>(null)

  const filteredTasks = computed(() => {
    const query = search.value.trim().toLowerCase()
    return tasks.value.filter((task) => {
      if (typeFilter.value !== 'all' && task.type !== typeFilter.value) return false
      if (!query) return true
      return [task.name, task.id, task.command, taskSummary(task)]
        .join(' ')
        .toLowerCase()
        .includes(query)
    })
  })

  const pagedTasks = computed(() =>
    filteredTasks.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value),
  )

  async function refresh(): Promise<void> {
    if (tasks.value.length === 0) loading.value = true
    else refreshing.value = true
    try {
      const res = await listTasks()
      tasks.value = res.tasks
      backends.value = res.backends
      presets.value = res.presets ?? presets.value
      error.value = ''
    } catch (e) {
      error.value = describeCronError(e)
    } finally {
      loading.value = false
      refreshing.value = false
    }
  }

  function startCreate() {
    editingTask.value = null
    editing.value = true
  }

  function startEdit(task: CronTask) {
    editingTask.value = task
    editing.value = true
  }

  async function onSaved() {
    await refresh()
  }

  async function toggle(task: CronTask, enabled: boolean) {
    if (enabled && task.run_as === 'root') {
      rootGate.value = { task, action: 'save' }
      return
    }
    await doToggle(task, enabled)
  }

  async function doToggle(
    task: CronTask,
    enabled: boolean,
    gate?: { confirm: string; approval: string },
  ) {
    busy.value = task.id
    try {
      await toggleTask(task.id, enabled, gate)
      await refresh()
    } catch (e) {
      error.value = describeCronError(e)
    } finally {
      busy.value = ''
    }
  }

  function openMore(task: CronTask) {
    moreTask.value = task
  }

  function historyFromMore() {
    const task = moreTask.value
    moreTask.value = null
    if (task) historyTask.value = task
  }

  function editFromMore() {
    const task = moreTask.value
    moreTask.value = null
    if (task) startEdit(task)
  }

  function askRemove(task: CronTask) {
    moreTask.value = null
    removeTarget.value = task
    removeError.value = ''
    removeOpen.value = true
  }

  async function remove(typed: string) {
    const task = removeTarget.value
    if (!task || typed !== (task.name || task.id)) return
    removeBusy.value = true
    removeError.value = ''
    try {
      await deleteTask(task.id)
      removeOpen.value = false
      removeTarget.value = null
      await refresh()
      toast.success('已删除')
    } catch (e) {
      removeError.value = describeCronError(e)
    } finally {
      removeBusy.value = false
    }
  }

  async function runNow(task: CronTask) {
    if (task.run_as === 'root') {
      rootGate.value = { task, action: 'run' }
      return
    }
    await doRun(task)
  }

  async function doRun(task: CronTask, gate?: { confirm: string; approval: string }) {
    busy.value = task.id
    try {
      const job: CronJob = await runTask(task.id, gate)
      toast.success(`已提交 ${job.id}`)
      await refresh()
    } catch (e) {
      error.value = describeCronError(e)
    } finally {
      busy.value = ''
    }
  }

  async function onRootConfirmed(gate: { confirm: string; approval: string }, task: CronTask) {
    const action = rootGate.value?.action
    rootGate.value = null
    if (action === 'run') await doRun(task, gate)
    else await doToggle(task, true, gate)
  }

  function closeRootGate(visible: boolean) {
    if (!visible) rootGate.value = null
  }

  function clearFilters() {
    typeFilter.value = 'all'
    search.value = ''
  }

  function emptyAction() {
    if (tasks.value.length) clearFilters()
    else startCreate()
  }

  watch([typeFilter, search], () => {
    page.value = 1
  })

  watch(
    () => filteredTasks.value.length,
    (total) => {
      const pages = Math.max(1, Math.ceil(total / pageSize.value))
      if (page.value > pages) page.value = pages
    },
  )

  onMounted(refresh)

  return {
    tasks,
    backends,
    presets,
    error,
    loading,
    refreshing,
    busy,
    typeFilter,
    search,
    page,
    pageSize,
    editing,
    editingTask,
    historyTask,
    moreTask,
    removeTarget,
    removeOpen,
    removeError,
    removeBusy,
    rootGate,
    filteredTasks,
    pagedTasks,
    refresh,
    startCreate,
    startEdit,
    onSaved,
    toggle,
    openMore,
    historyFromMore,
    editFromMore,
    askRemove,
    remove,
    runNow,
    onRootConfirmed,
    closeRootGate,
    emptyAction,
  }
}
