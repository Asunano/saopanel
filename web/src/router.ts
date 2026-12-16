import { createRouter, createWebHistory } from 'vue-router'
import { loadModules, loadSession, session } from './state'

// A hung request must not trap the app on the boot skeleton forever. The first
// navigation shares one budget across session and modules, so a slow session
// cannot push the total wait past this number; later navigations get a fresh
// budget each.
const BOOTSTRAP_TIMEOUT_MS = 8000

let bootDeadline = 0
let bootstrapped = false
let sessionTried = false
let modulesTried = false

const BOOT_TIMEOUT = Symbol('bootstrap-timeout')

function remainingBudget(): number {
  if (bootstrapped) return BOOTSTRAP_TIMEOUT_MS
  if (!bootDeadline) bootDeadline = Date.now() + BOOTSTRAP_TIMEOUT_MS
  return Math.max(0, bootDeadline - Date.now())
}

// Resolve with BOOT_TIMEOUT on timeout and undefined on rejection. The source
// promise always keeps a rejection handler, so a response that arrives after
// the timeout cannot become an unhandled rejection. The request itself is
// never cancelled; a late success still updates the shared state.
function withTimeout<T>(
  promise: Promise<T>,
  ms: number,
): Promise<T | undefined | typeof BOOT_TIMEOUT> {
  if (ms <= 0) {
    promise.catch(() => undefined)
    return Promise.resolve(BOOT_TIMEOUT)
  }
  return new Promise((resolve) => {
    let settled = false
    const finish = (value: T | undefined | typeof BOOT_TIMEOUT) => {
      if (settled) return
      settled = true
      window.clearTimeout(timer)
      resolve(value)
    }
    const timer = window.setTimeout(() => finish(BOOT_TIMEOUT), ms)
    promise.then(finish, () => finish(undefined))
  })
}

// Routes carry no module names: everything below /:module is resolved against
// the registry list from /api/modules (05 §M0-4 ①).
export const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('./views/LoginView.vue'),
      meta: { public: true },
    },
    {
      path: '/setup',
      name: 'setup',
      component: () => import('./views/SetupView.vue'),
      meta: { public: true },
    },
    {
      // A forced password change is a full-page detour, not a settings tab:
      // the server rejects every other API until the flag is cleared.
      path: '/change-password',
      name: 'change-password',
      component: () => import('./views/ChangePasswordView.vue'),
    },
    {
      path: '/',
      component: () => import('./components/AppShell.vue'),
      children: [
        { path: '', name: 'home', component: () => import('./views/HomeView.vue') },
        {
          // Redis is rendered as the third engine of the database page now.
          path: 'redis',
          redirect: (to) => ({
            path: '/database',
            query: { ...to.query, engine: 'redis' },
          }),
        },
        { path: ':module', name: 'module', component: () => import('./views/ModuleView.vue') },
      ],
    },
    // A native-Arco comparison page: no shell, no custom surface wrappers.
    // Public so it can be checked before login; allowAuthedPublic keeps the
    // guard from bouncing an already signed-in operator to home.
    //
    // Dev only. It is a design aid, not a panel page: a production build folds
    // this branch away, so the release ships neither the chunk, its styles nor
    // an entry point to it, and /design/arco falls through to the catch-all.
    ...(import.meta.env.DEV
      ? [
          {
            path: '/design/arco',
            name: 'arco-preview',
            component: () => import('./views/design/ArcoPreview.vue'),
            meta: { public: true, allowAuthedPublic: true },
          },
        ]
      : []),
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

// The first navigation is the only one that can leave the boot overlay up, so
// only it needs the shared budget. Once it settles, each navigation is bounded
// on its own and the page behind the overlay is already interactive.
void router.isReady().then(
  () => {
    bootstrapped = true
  },
  () => {
    bootstrapped = true
  },
)

router.beforeEach(async (to) => {
  if (!session.loaded && !sessionTried) {
    sessionTried = true
    // The timeout and error paths both leave session.authenticated false, so
    // the checks below send a protected route to the login page. Retrying the
    // same hung request on every redirect would multiply the wait.
    await withTimeout(loadSession(), remainingBudget())
  }

  if (session.setupRequired && to.name !== 'setup') return { name: 'setup' }
  if (!session.authenticated && !to.meta.public) {
    return { name: 'login', query: { next: to.fullPath } }
  }
  // A must-change session may only reach its own password screen; loading the
  // module registry first would just collect 403s.
  if (session.authenticated && session.mustChangePassword) {
    if (to.name === 'change-password') return true
    return { name: 'change-password', query: { next: to.fullPath } }
  }
  if (session.authenticated && to.meta.public && !to.meta.allowAuthedPublic) {
    return session.twoFactorSetupRequired ? { path: '/settings' } : { name: 'home' }
  }
  // A restricted session may only use the 2FA setup endpoints, so every other
  // page would fail. Send the administrator to the one page that can fix it.
  if (session.authenticated && session.twoFactorSetupRequired && to.path !== '/settings') {
    return { path: '/settings' }
  }

  if (session.authenticated && !modulesTried) {
    modulesTried = true
    // A failed menu load must not trap the user either; the shell and the
    // page's own error state are usable without the sidebar. A quick error may
    // be retried on the next navigation; a timeout must not be.
    const menu = await withTimeout(loadModules(), remainingBudget())
    if (menu !== BOOT_TIMEOUT) modulesTried = false
  }
  return true
})
