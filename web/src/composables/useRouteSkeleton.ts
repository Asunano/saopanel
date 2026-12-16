// A route-level skeleton must start before the destination chunk resolves,
// otherwise a lazy page shows an empty frame first. The router hooks live here
// so AppShell stays within its script budget.
import { onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'

export function useRouteSkeleton() {
  const router = useRouter()
  const switching = ref(false)
  let timer: number | undefined
  let started = 0

  function start() {
    switching.value = true
    started = Date.now()
    if (timer) window.clearTimeout(timer)
    timer = window.setTimeout(() => {
      switching.value = false
    }, 1200)
  }

  function finish() {
    const wait = Math.max(0, 220 - (Date.now() - started))
    if (timer) window.clearTimeout(timer)
    timer = window.setTimeout(() => {
      switching.value = false
    }, wait)
  }

  const removeBefore = router.beforeEach((to, from) => {
    if (to.path !== from.path) start()
  })
  const removeAfter = router.afterEach(finish)
  const removeError = router.onError(() => {
    switching.value = false
  })

  onBeforeUnmount(() => {
    if (timer) window.clearTimeout(timer)
    removeBefore()
    removeAfter()
    removeError()
  })

  return switching
}
