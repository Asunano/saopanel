import { createApp } from 'vue'
import App from './App.vue'
import { router } from './router'
import { setUnauthorizedHandler } from './api'
import { clearSession } from './state'
import { applyTokens } from './tokens'
import { initTheme } from './theme'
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

createApp(App).use(router).mount('#app')
