// One pull at a time, owned by the agent. The tab only starts it, polls it, and
// stops polling when the agent says the pull is over. Closing the modal does not
// cancel anything: reopening the page picks the same pull back up.
import { onBeforeUnmount, ref } from 'vue'
import {
  cancelImagePull,
  describeDockerError,
  getImagePullStatus,
  startImagePull,
  type DockerPullProgress,
} from '../../api/docker'

const POLL_MS = 1000

export function useImagePull(onFinished: (progress: DockerPullProgress) => void) {
  const progress = ref<DockerPullProgress | null>(null)
  const busy = ref(false)
  const error = ref('')
  let timer: number | null = null

  function stopTimer() {
    if (timer !== null) {
      window.clearInterval(timer)
      timer = null
    }
  }

  async function poll() {
    try {
      const status = await getImagePullStatus()
      progress.value = status
      if (status.running) return
      stopTimer()
      busy.value = false
      if (status.failed) error.value = status.error || '镜像拉取失败'
      onFinished(status)
    } catch (e) {
      error.value = describeDockerError(e)
      stopTimer()
      busy.value = false
      // The dialog offers 重新拉取 / 关闭 off `running`. A stale running flag
      // would leave only a cancel button for a pull the agent cannot cancel.
      if (progress.value) progress.value = { ...progress.value, running: false }
    }
  }

  function startTimer() {
    stopTimer()
    timer = window.setInterval(() => {
      void poll()
    }, POLL_MS)
  }

  async function start(reference: string) {
    error.value = ''
    busy.value = true
    try {
      progress.value = await startImagePull(reference)
      startTimer()
    } catch (e) {
      busy.value = false
      error.value = describeDockerError(e)
      throw e
    }
  }

  async function cancel() {
    try {
      progress.value = await cancelImagePull()
    } catch (e) {
      error.value = describeDockerError(e)
    }
  }

  // resume attaches to a pull that another click (or another tab) already
  // started, so the progress bar is never a lie after a page reload. It reports
  // whether it attached: the dialog only keeps old progress when it is live,
  // which is what makes a failed or canceled pull retryable without a reload.
  async function resume(): Promise<boolean> {
    try {
      const status = await getImagePullStatus()
      if (!status.running) return false
      progress.value = status
      busy.value = true
      startTimer()
      return true
    } catch {
      // A disabled module answers 503 here; that is not an error worth showing.
      return false
    }
  }

  function reset() {
    stopTimer()
    progress.value = null
    busy.value = false
    error.value = ''
  }

  onBeforeUnmount(stopTimer)
  return { progress, busy, error, start, cancel, resume, reset }
}
