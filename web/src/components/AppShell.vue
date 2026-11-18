<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { menu, session } from '../state'
import { isDark, toggleTheme } from '../theme'
import { UiButton, UiIcon, UiMenu, UiMenuItem, UiMenuItemGroup } from './ui'

const route = useRoute()
const router = useRouter()

const drawerOpen = ref(false)
const version = ref('')
const loggingOut = ref(false)
const dark = ref(isDark())

// Sidebar is a projection of /api/modules: order, titles, groups and icons all
// come from the server registry. The frontend contributes layout only.
const groups = computed(() =>
  menu.groups
    .map((group) => ({ group, items: menu.modules.filter((m) => m.group === group) }))
    .filter((g) => g.items.length > 0),
)

const activePath = computed(() => route.path)
const groupTitle = computed(
  () => menu.modules.find((m) => m.path === activePath.value)?.group ?? '',
)

function go(path: string) {
  drawerOpen.value = false
  router.push(path)
}

function switchTheme() {
  dark.value = toggleTheme()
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

watch(
  () => route.fullPath,
  () => {
    drawerOpen.value = false
  },
)
</script>

<template>
  <div class="shell">
    <aside class="sider" :class="{ open: drawerOpen }">
      <div class="brand">
        <span class="brand-mark">S</span>
        <span class="brand-name">saopanel</span>
      </div>

      <div class="sider-menu">
        <UiMenu :selected-keys="[activePath]" @menu-item-click="go">
          <UiMenuItemGroup v-for="g in groups" :key="g.group" :title="g.group">
            <UiMenuItem v-for="item in g.items" :key="item.path">
              <template #icon>
                <UiIcon :name="item.icon" :size="16" />
              </template>
              {{ item.title }}
            </UiMenuItem>
          </UiMenuItemGroup>
        </UiMenu>
      </div>

      <div class="sider-foot">
        <span class="who">{{ session.dev ? '开发模式' : (session.user?.username ?? '未登录') }}</span>
        <UiButton type="text" size="mini" :loading="loggingOut" @click="logout">退出</UiButton>
      </div>
    </aside>

    <div v-if="drawerOpen" class="scrim" @click="drawerOpen = false" />

    <main class="main">
      <header class="topbar">
        <UiButton
          class="menu-btn"
          type="text"
          aria-label="菜单"
          @click="drawerOpen = true"
        >
          <template #icon>
            <UiIcon name="menu" :size="18" />
          </template>
        </UiButton>
        <span class="hint">{{ groupTitle }}</span>
        <div class="topbar-end">
          <span v-if="version">v{{ version }}</span>
          <UiButton
            type="text"
            size="small"
            :aria-label="dark ? '切换到浅色' : '切换到深色'"
            @click="switchTheme"
          >
            <template #icon>
              <UiIcon :name="dark ? 'sun' : 'moon'" :size="16" />
            </template>
          </UiButton>
        </div>
      </header>
      <div class="content">
        <RouterView />
      </div>
    </main>
  </div>
</template>
