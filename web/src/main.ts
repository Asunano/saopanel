import { createApp } from 'vue'
import App from './App.vue'
import { router } from './router'
import { setUnauthorizedHandler } from './api'
import { installChunkRecovery, isChunkLoadError, recoverChunkError } from './chunkRecovery'
import { clearSession } from './state'
import { applyTokens } from './tokens'
import { initTheme } from './theme'
import { bindToast, toast } from './components/ui/toast'
import './styles.css'

// Tokens first: styles.css reads them, and a component rendered before they
// exist would flash at the wrong rhythm.
applyTokens()
initTheme()

// A 401 anywhere means the cookie is gone or expired. Drop local state and go
// to the login page with a return path, so a refresh does not lose context.
setUnauthorizedHandler(() => {
  clearSession()
  const current = router.currentRoute.value
  if (current.name !== 'login') {
    router.replace({ name: 'login', query: { next: current.fullPath } })
  }
})

// Mount immediately. The boot skeleton is an overlay outside #app (index.html),
// so a slow bootstrap request cannot keep the app from mounting. The router
// guard bounds its own waits, and the overlay below guarantees the page never
// ends on an endless spinner or a blank screen.
const app = createApp(App).use(router)
// Message is imported by path, not through the components/ui barrel, so the
// entry does not pull every wrapper in with it — see components/ui/toast.ts for
// why the app context has to be handed over by hand.
bindToast(app)

// A lazy route chunk has no ModuleView around it: Vite's preload event already
// starts the one guarded reload, and this catches the navigation error when
// the reload window suppresses it.
installChunkRecovery()
router.onError((error) => {
  if (!isChunkLoadError(error)) return
  if (recoverChunkError()) return
  toast.error('页面资源加载失败，请刷新页面后重试')
})

app.mount('#app')

const boot = document.getElementById('boot')
const BOOT_ERROR_AFTER_MS = 12000
let bootWatchdog = 0

function dismissBoot() {
  if (!boot) return
  window.clearTimeout(bootWatchdog)
  boot.classList.add('is-leaving')
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  window.setTimeout(() => boot.remove(), reduced ? 0 : 180)
}

// The router has already timed out its own bootstrap calls by now; this state
// only appears when a chunk or the HTML shell never arrives, and it is a real
// action (reload / open login) rather than a spinner that never ends.
function showBootError() {
  if (!boot || boot.classList.contains('is-error')) return
  boot.classList.add('is-error')
  boot.innerHTML = `
    <div class="boot-text">页面加载超时，仍未能连接到面板</div>
    <p class="boot-hint">请检查网络或反向代理，然后重试；也可以先打开登录页。</p>
    <div class="boot-actions">
      <button id="boot-retry" type="button">重新加载</button>
      <a href="/login">打开登录页</a>
    </div>
  `
  boot.querySelector('#boot-retry')?.addEventListener('click', () => window.location.reload())
}

bootWatchdog = window.setTimeout(showBootError, BOOT_ERROR_AFTER_MS)
router.isReady().then(dismissBoot, showBootError)
