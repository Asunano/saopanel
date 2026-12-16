// Bulk lifecycle for the container table (P10 T8). One request at a time, no
// destructive verb, no batch route: each entry reuses the per-container action
// so the agent's approval, allowlist and audit stay per object. A no-op
// direction is skipped instead of provoking a pointless 409.
import { computed, ref, watch, type Ref } from 'vue'
import {
  describeDockerError,
  runContainerAction,
  type DockerContainer,
} from '../../api/docker'
import { toast } from '../../components/ui'

type BulkAction = 'start' | 'stop' | 'restart'

interface BulkOptions {
  containers: Ref<DockerContainer[]>
  reload: () => Promise<void>
  onChanged: () => void
}

function isRunning(container: DockerContainer): boolean {
  return (
    container.state === 'running' ||
    container.state === 'restarting' ||
    container.state === 'paused'
  )
}

export function useContainerBulk(options: BulkOptions) {
  const selected = ref<(string | number)[]>([])
  const running = ref(false)
  const done = ref(0)
  const total = ref(0)
  const succeeded = ref(0)
  const failed = ref(0)
  const skipped = ref(0)
  const cancelRequested = ref(false)
  const canceled = ref(false)
  const errors = ref<string[]>([])

  const selectedContainers = computed(() =>
    options.containers.value.filter((item) => selected.value.includes(item.id)),
  )

  // A filter change can remove a selected container from the current result;
  // the bar must never act on a row the operator cannot see.
  watch(options.containers, (rows) => {
    const ids = new Set(rows.map((item) => item.id))
    const kept = selected.value.filter((id) => ids.has(String(id)))
    if (kept.length !== selected.value.length) selected.value = kept
  })

  function clear() {
    selected.value = []
    errors.value = []
    canceled.value = false
    done.value = 0
    succeeded.value = 0
    failed.value = 0
    skipped.value = 0
    total.value = 0
  }

  async function run(action: BulkAction) {
    if (running.value) return
    const targets = [...selectedContainers.value]
    if (!targets.length) return
    running.value = true
    cancelRequested.value = false
    canceled.value = false
    errors.value = []
    total.value = targets.length
    done.value = 0
    succeeded.value = 0
    failed.value = 0
    skipped.value = 0
    for (const container of targets) {
      if (cancelRequested.value) {
        canceled.value = true
        break
      }
      if ((action === 'start' && isRunning(container)) ||
        (action === 'stop' && !isRunning(container))) {
        skipped.value += 1
        done.value += 1
        continue
      }
      try {
        await runContainerAction(container.id, action)
        succeeded.value += 1
      } catch (e) {
        failed.value += 1
        errors.value.push(`${container.name || container.id}：${describeDockerError(e)}`)
      }
      done.value += 1
    }
    running.value = false
    await options.reload()
    options.onChanged()
    const verb = action === 'start' ? '启动' : action === 'stop' ? '停止' : '重启'
    // A canceled run never dispatched the rest: they are not successes.
    const pending = canceled.value ? `，未处理 ${total.value - done.value}` : ''
    if (failed.value) {
      toast.warning(
        `${verb}完成：成功 ${succeeded.value}，失败 ${failed.value}，跳过 ${skipped.value}${pending}`,
      )
    } else {
      toast.success(`${verb}完成：成功 ${succeeded.value} 个，跳过 ${skipped.value}${pending}`)
    }
    // Keep the selection after a cancel so the bar still shows what was left.
    if (!canceled.value) selected.value = []
  }

  return {
    selected,
    selectedContainers,
    running,
    done,
    total,
    succeeded,
    failed,
    skipped,
    canceled,
    cancelRequested,
    errors,
    clear,
    run,
  }
}
