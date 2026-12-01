<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { menu, session } from '../state'
import { isDark, toggleTheme } from '../theme'
import { LAYOUT } from '../tokens'
import { useNodeContext } from '../composables/useNodeContext'
import NodeChip from './NodeChip.vue'
import { UiButton, UiIcon, UiMenu, UiMenuItem, UiMenuItemGroup } from './ui'

const route = useRoute()
const router = useRouter()
useNodeContext()

const drawerOpen = ref(false)
const version = ref('')
const loggingOut = ref(false)
const dark = ref(isDark())
const priorOverflow = ref('')

const compactQuery = window.matchMedia('(max-width: 1200px)')
const mobileQuery = window.matchMedia('(max-width: 900px)')
const mobile = ref(mobileQuery.matches)
const rail = ref(compactQuery.matches && !mobileQuery.matches)
const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

// Sidebar is a projection of /api/modules: order, titles, groups and icons all
// come from the server registry. Only layout and breakpoint behaviour live here.
const groups = computed(() =>
  menu.groups
    .map((group) => {
      const items = menu.modules.filter((m) => m.group === group)
      return {
        group,
        items,
        showTitle: !rail.value && (items.length > 1 || group !== items[0]?.title),
      }
    })
    .filter((g) => g.items.length > 0),
)

const activePath = computed(() => {
  if (route.path === '/') return '/dashboard'
  const found = menu.modules.find(
    (m) => route.path === m.path || route.path.startsWith(`${m.path}/`),
  )
  return found?.path ?? route.path
})

const currentModule = computed(() => menu.modules.find((m) => m.path === activePath.value))
const pageTitle = computed(() => {
  if (route.path === '/') return currentModule.value?.title ?? '首页'
  return currentModule.value?.title ?? ''
})
const groupTitle = computed(() => currentModule.value?.group ?? '')

function openDrawer() {
  priorOverflow.value = document.body.style.overflow
  drawerOpen.value = true
  document.body.style.overflow = 'hidden'
  void nextTick(() => document.getElementById('drawer-close')?.focus())
}

function closeDrawer(restoreFocus = true) {
  if (!drawerOpen.value) return
  drawerOpen.value = false
  document.body.style.overflow = priorOverflow.value
  if (restoreFocus) void nextTick(() => document.getElementById('nav-toggle')?.focus())
}

function syncViewport() {
  mobile.value = mobileQuery.matches
  rail.value = compactQuery.matches && !mobile.value
  if (!mobile.value) closeDrawer(false)
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && drawerOpen.value) {
    closeDrawer()
    return
  }
  if (event.key !== 'Tab' || !drawerOpen.value) return
  const sider = document.getElementById('sider')
  if (!sider) return
  const nodes = Array.from(sider.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (node) => node.offsetParent !== null,
  )
  if (nodes.length === 0) {
    event.preventDefault()
    return
  }
  const first = nodes[0]
  const last = nodes[nodes.length - 1]
  const current = document.activeElement
  if (event.shiftKey && (current === first || !sider.contains(current))) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && (current === last || !sider.contains(current))) {
    event.preventDefault()
    first.focus()
  }
}

function go(path: string) {
  closeDrawer(true)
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

watch(pageTitle, (title) => {
  document.title = title ? `${title} · saopanel` : 'saopanel'
}, { immediate: true })

watch(
  () => route.fullPath,
  () => closeDrawer(false),
)

onMounted(async () => {
  window.addEventListener('resize', syncViewport)
  window.addEventListener('keydown', onKeydown)
  syncViewport()
  try {
    version.value = (await api.health()).version
  } catch {
    version.value = ''
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', syncViewport)
  window.removeEventListener('keydown', onKeydown)
  document.body.style.overflow = priorOverflow.value
})
</script>

<template>
  <div class="shell">
    <a class="skip-link" href="#main">跳到主要内容</a>

    <aside
      id="sider"
      class="sider"
      :class="{ open: drawerOpen, rail }"
      aria-label="模块导航"
      :role="mobile && drawerOpen ? 'dialog' : undefined"
      :aria-modal="mobile && drawerOpen ? 'true' : undefined"
      :inert="mobile && !drawerOpen"
    >
      <div class="brand">
        <span class="brand-mark">S</span>
        <span v-if="!rail" class="brand-name">saopanel</span>
        <UiButton
          v-if="drawerOpen"
          id="drawer-close"
          class="drawer-close"
          type="text"
          aria-label="关闭导航"
          @click="closeDrawer()"
        >
          <template #icon>
            <UiIcon name="close" :size="18" />
          </template>
        </UiButton>
      </div>

      <div class="sider-menu">
        <UiMenu
          :selected-keys="[activePath]"
          :collapsed="rail"
          :collapsed-width="LAYOUT.rail"
          :show-collapse-button="false"
          @menu-item-click="go"
        >
          <template v-for="g in groups" :key="g.group">
            <UiMenuItemGroup v-if="g.showTitle" :title="g.group">
              <UiMenuItem v-for="item in g.items" :key="item.path" :title="item.title">
                <template #icon>
                  <UiIcon :name="item.icon" :size="16" />
                </template>
                {{ item.title }}
              </UiMenuItem>
            </UiMenuItemGroup>
            <template v-else>
              <UiMenuItem v-for="item in g.items" :key="item.path" :title="item.title">
                <template #icon>
                  <UiIcon :name="item.icon" :size="16" />
                </template>
                {{ item.title }}
              </UiMenuItem>
            </template>
          </template>
        </UiMenu>
      </div>

      <div class="sider-foot">
        <span v-if="!rail" class="who">
          {{ session.dev ? '开发模式' : (session.user?.username ?? '未登录') }}
        </span>
        <UiButton
          type="text"
          size="mini"
          :loading="loggingOut"
          :aria-label="`退出${session.user?.username ? ` ${session.user.username}` : ''}`"
          @click="logout"
        >
          退出
        </UiButton>
      </div>
    </aside>

    <button
      v-if="drawerOpen"
      type="button"
      class="scrim"
      aria-label="关闭导航"
      @click="closeDrawer()"
    />

    <main id="main" class="main" tabindex="-1" :inert="drawerOpen">
      <header class="topbar" aria-label="顶部栏">
        <div class="topbar-inner">
          <UiButton
            id="nav-toggle"
            class="menu-btn"
            type="text"
            aria-label="打开导航"
            aria-controls="sider"
            :aria-expanded="drawerOpen"
            @click="openDrawer"
          >
            <template #icon>
              <UiIcon name="menu" :size="18" />
            </template>
          </UiButton>

          <nav v-if="pageTitle" class="crumbs" aria-label="面包屑">
            <template v-if="groupTitle && groupTitle !== pageTitle">
              <span class="crumb-group">{{ groupTitle }}</span>
              <span class="crumb-sep" aria-hidden="true">/</span>
            </template>
            <span class="crumb-current" aria-current="page">{{ pageTitle }}</span>
          </nav>

          <div class="topbar-end">
            <NodeChip />
            <span v-if="version" class="topbar-version">v{{ version }}</span>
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
        </div>
      </header>
      <div id="main-content" class="content">
        <RouterView />
      </div>
    </main>
  </div>
</template>

<style scoped>
.drawer-close {
  margin-left: auto;
}
</style>
