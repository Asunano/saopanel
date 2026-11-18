<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { menu, session } from '../state'
import AppIcon from './AppIcon.vue'

const route = useRoute()
const router = useRouter()

const drawerOpen = ref(false)
const version = ref('')
const loggingOut = ref(false)

// Sidebar is a projection of /api/modules: order, titles, groups and icons all
// come from the server registry. The frontend contributes layout only.
const groups = computed(() =>
  menu.groups
    .map((group) => ({ group, items: menu.modules.filter((m) => m.group === group) }))
    .filter((g) => g.items.length > 0),
)

const activePath = computed(() => {
  const p = route.path
  if (p.startsWith('/')) return p === '/' ? (menu.modules.find((m) => m.component === 'home')?.path ?? '/') : p
  return p
})

const title = computed(() => {
  const current = menu.modules.find((m) => m.path === activePath.value)
  return current?.title ?? 'saopanel'
})

function go(path: string) {
  drawerOpen.value = false
  router.push(path)
}

async function logout() {
  loggingOut.value = true
  try {
    await api.logout()
  } finally {
    loggingOut.value = false
    session.authenticated = false
    session.user = null
    router.replace({ name: 'login' })
  }
}

onMounted(async () => {
  try {
    version.value = (await api.health()).version
  } catch {
    version.value = ''
  }
})

watch(() => route.fullPath, () => {
  drawerOpen.value = false
})
</script>

<template>
  <div class="shell">
    <aside class="sidebar" :class="{ open: drawerOpen }">
      <div class="brand">
        <span class="brand-mark">S</span>
        <span class="brand-name">saopanel</span>
      </div>

      <nav class="nav">
        <div v-for="g in groups" :key="g.group" class="nav-group">
          <div class="nav-group-title">{{ g.group }}</div>
          <button
            v-for="item in g.items"
            :key="item.name"
            class="nav-item"
            :class="{ active: item.path === activePath }"
            type="button"
            @click="go(item.path)"
          >
            <AppIcon :name="item.icon" />
            <span>{{ item.title }}</span>
          </button>
        </div>
      </nav>

      <div class="sidebar-foot">
        <span class="dot" :class="{ on: session.authenticated }" />
        <span>{{ session.dev ? '开发模式' : session.user?.username || '未登录' }}</span>
        <button class="link" type="button" :disabled="loggingOut" @click="logout">退出</button>
      </div>
    </aside>

    <div v-if="drawerOpen" class="scrim" @click="drawerOpen = false" />

    <main class="main">
      <header class="topbar">
        <button class="icon-btn only-mobile" type="button" aria-label="菜单" @click="drawerOpen = true">
          <AppIcon name="apps" :size="20" />
        </button>
        <h1>{{ title }}</h1>
        <span class="spacer" />
        <span v-if="version" class="version">v{{ version }}</span>
      </header>
      <div class="content">
        <RouterView />
      </div>
    </main>
  </div>
</template>
