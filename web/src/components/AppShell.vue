<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { menu, session } from '../state'
import { isDark, toggleTheme } from '../theme'
import { useNodeContext } from '../composables/useNodeContext'
import { useRouteSkeleton } from '../composables/useRouteSkeleton'
import NodeChip from './NodeChip.vue'
import UpdateEntry from './shell/UpdateEntry.vue'
import CommandPalette from './shell/CommandPalette.vue'
import NotificationCenter from './shell/NotificationCenter.vue'
import QuickActionsMenu from './shell/QuickActionsMenu.vue'
import ShellSearchButton from './shell/ShellSearchButton.vue'
import {
  UiBreadcrumb,
  UiBreadcrumbItem,
  UiButton,
  UiIcon,
  UiSkeleton,
  UiSkeletonLine,
  UiSkeletonShape,
} from './ui'

const route = useRoute()
const router = useRouter()
useNodeContext()

const drawerOpen = ref(false)
const version = ref('')
const loggingOut = ref(false)
const dark = ref(isDark())
const priorOverflow = ref('')
const paletteOpen = ref(false)
const notificationsOpen = ref(false)
const contentKey = ref(0)
const pageSwitching = useRouteSkeleton()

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
        showTitle: items.length > 1 || group !== items[0]?.title,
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

function toggleRail() {
  if (!mobile.value) rail.value = !rail.value
}

function onKeydown(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
    event.preventDefault()
    notificationsOpen.value = false
    paletteOpen.value = !paletteOpen.value
    return
  }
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

function openPalette() {
  notificationsOpen.value = false
  paletteOpen.value = true
}

function refreshCurrent() {
  contentKey.value += 1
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
        <span v-if="!rail" class="brand-mark">S</span>
        <span v-if="!rail" class="brand-name">saopanel</span>
        <UiButton
          v-if="!mobile"
          class="rail-toggle"
          type="text"
          size="small"
          :aria-label="rail ? '展开导航' : '折叠导航'"
          :aria-expanded="!rail"
          @click="toggleRail"
        >
          <template #icon>
            <UiIcon :name="rail ? 'menu-unfold' : 'menu-fold'" :size="16" />
          </template>
        </UiButton>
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
        <nav class="sider-nav" aria-label="模块导航">
          <div
            v-for="g in groups"
            :key="g.group"
            class="nav-group"
            :class="{ 'is-unlabeled': !g.showTitle }"
            role="group"
            :aria-label="g.group"
          >
            <div v-if="!rail && g.showTitle" class="nav-group-title">{{ g.group }}</div>
            <button
              v-for="item in g.items"
              :key="item.path"
              type="button"
              class="nav-item"
              :class="{ 'is-active': activePath === item.path }"
              :aria-current="activePath === item.path ? 'page' : undefined"
              :aria-label="rail ? item.title : undefined"
              :title="rail ? item.title : undefined"
              @click="go(item.path)"
            >
              <span class="nav-item-indicator" aria-hidden="true" />
              <UiIcon :name="item.icon" :size="16" />
              <span v-if="!rail" class="nav-item-label">{{ item.title }}</span>
            </button>
          </div>
        </nav>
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

          <!-- The trail is Arco's breadcrumb: UiBreadcrumb owns the <nav> landmark and marks the last
               crumb as the current page, which the hand-written spans did by hand. The group is a
               label, not a route (a menu group has no path in /api/modules), so no crumb here is a
               link. `.crumbs` stays the box the shell stylesheet hides under 720px. -->
          <div v-if="pageTitle" class="crumbs">
            <UiBreadcrumb label="面包屑">
              <UiBreadcrumbItem v-if="groupTitle && groupTitle !== pageTitle">
                <span class="crumb-group">{{ groupTitle }}</span>
              </UiBreadcrumbItem>
              <UiBreadcrumbItem>
                <span class="crumb-current">{{ pageTitle }}</span>
              </UiBreadcrumbItem>
            </UiBreadcrumb>
          </div>

          <div class="topbar-end">
            <ShellSearchButton @open="openPalette" />
            <NodeChip />
            <UpdateEntry :version="version" />
            <UiButton
              class="topbar-theme"
              type="text"
              size="small"
              :aria-label="dark ? '切换到浅色' : '切换到深色'"
              @click="switchTheme"
            >
              <template #icon>
                <UiIcon :name="dark ? 'sun' : 'moon'" :size="16" />
              </template>
            </UiButton>
            <NotificationCenter v-model:open="notificationsOpen" />
            <QuickActionsMenu @palette="openPalette" @refresh="refreshCurrent" />
          </div>
        </div>
      </header>
      <div id="main-content" class="content">
        <div v-if="pageSwitching" class="route-skeleton" aria-hidden="true">
          <!-- Any page can land here, so the placeholder is a page in outline:
               a title, a row of icon-and-text tiles, then body lines. The
               rhythm comes from the shared .stack/.card-grid/.row utilities. -->
          <UiSkeleton :animation="true">
            <div class="stack">
              <UiSkeletonLine :rows="1" :widths="[280]" :line-height="28" />
              <div class="card-grid">
                <div v-for="index in 3" :key="index" class="row">
                  <UiSkeletonShape size="small" />
                  <UiSkeletonLine :rows="1" :widths="[160]" />
                </div>
              </div>
              <!-- The four body lines keep their own spacing: a bare wrapper
                   keeps .stack's gap from stacking on the line spacing. -->
              <div>
                <UiSkeletonLine :rows="4" />
              </div>
            </div>
          </UiSkeleton>
        </div>
        <RouterView v-slot="{ Component }">
          <Transition name="route-fade" mode="out-in">
            <component :is="Component" :key="contentKey" />
          </Transition>
        </RouterView>
      </div>
    </main>

    <CommandPalette
      v-model:open="paletteOpen"
      @refresh="refreshCurrent"
      @theme="switchTheme"
      @logout="logout"
    />
  </div>
</template>

<style scoped src="./AppShell.css"></style>
