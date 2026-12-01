import { createRouter, createWebHistory } from 'vue-router'
import { loadModules, loadSession, session } from './state'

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
      path: '/',
      component: () => import('./components/AppShell.vue'),
      children: [
        { path: '', name: 'home', component: () => import('./views/HomeView.vue') },
        { path: ':module', name: 'module', component: () => import('./views/ModuleView.vue') },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach(async (to) => {
  if (!session.loaded) {
    try {
      await loadSession()
    } catch {
      // The panel is starting or the session endpoint failed; the login page
      // is the honest destination either way.
      if (!to.meta.public) return { name: 'login', query: { next: to.fullPath } }
    }
  }

  if (session.setupRequired && to.name !== 'setup') return { name: 'setup' }
  if (!session.authenticated && !to.meta.public) {
    return { name: 'login', query: { next: to.fullPath } }
  }
  if (session.authenticated && to.meta.public) {
    return session.twoFactorSetupRequired ? { path: '/settings' } : { name: 'home' }
  }
  // A restricted session may only use the 2FA setup endpoints, so every other
  // page would fail. Send the administrator to the one page that can fix it.
  if (session.authenticated && session.twoFactorSetupRequired && to.path !== '/settings') {
    return { path: '/settings' }
  }

  if (session.authenticated) {
    try {
      await loadModules()
    } catch {
      // Menu load failure must not trap the user on a blank page; the view
      // shows its own error state.
    }
  }
  return true
})
