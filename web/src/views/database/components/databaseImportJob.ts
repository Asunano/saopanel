// Polls one queued database_import job until a terminal status and keeps its
// progress/status visible. Cleanup is tied to the owning component, so a
// hidden timer cannot keep polling after the database page leaves.
import { onBeforeUnmount, ref } from 'vue'
import { getDatabaseJob } from '../../../api/database'
import { toast } from '../../../components/ui'

export function useDatabaseImportJob(onChanged: () => void) {
  const jobId = ref('')
  const progress = ref(0)
  const status = ref('')
  let timer: number | undefined

  function stop() {
    if (timer !== undefined) {
      window.clearInterval(timer)
      timer = undefined
    }
  }

  function poll() {
    stop()
    timer = window.setInterval(async () => {
      if (!jobId.value) return stop()
      try {
        const job = await getDatabaseJob(jobId.value)
        progress.value = job.progress
        status.value = job.status
        if (['succeeded', 'failed', 'canceled', 'timeout'].includes(job.status)) {
          stop()
          onChanged()
          if (job.status === 'succeeded') toast.success('数据库导入完成')
          else toast.error(`数据库导入结束：${job.status}${job.message ? ` · ${job.message}` : ''}`)
        }
      } catch {
        stop()
      }
    }, 1200)
  }

  onBeforeUnmount(stop)

  return { jobId, progress, status, poll, stop }
}
