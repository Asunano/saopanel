<script setup lang="ts">
import { computed, type Component } from 'vue'
import {
  IconApps,
  IconArchive,
  IconClockCircle,
  IconClose,
  IconCode,
  IconComputer,
  IconDashboard,
  IconDownload,
  IconExclamationCircle,
  IconExport,
  IconFile,
  IconFolder,
  IconHistory,
  IconHome,
  IconList,
  IconMenu,
  IconMenuFold,
  IconMenuUnfold,
  IconMoon,
  IconMore,
  IconNotification,
  IconPublic,
  IconRefresh,
  IconRobot,
  IconSafe,
  IconSearch,
  IconSettings,
  IconStorage,
  IconSun,
} from '@arco-design/web-vue/es/icon'

// The Go registry names menu icons as strings (Meta.Icon), so the mapping to a
// drawing lives here, once. An unknown name gets the fallback instead of a
// blank slot: adding a module must never break the sidebar. Arco's icon set is
// the only one this project depends on — there is no second library.
const props = withDefaults(defineProps<{ name: string; size?: number }>(), { size: 16 })

const icons: Record<string, Component> = {
  home: IconHome,
  cpu: IconComputer,
  speedometer: IconDashboard,
  terminal: IconCode,
  settings: IconSettings,
  folder: IconFolder,
  'file-text': IconFile,
  sparkles: IconRobot,
  apps: IconApps,
  clock: IconClockCircle,
  globe: IconPublic,
  box: IconArchive,
  database: IconStorage,
  shield: IconSafe,
  refresh: IconRefresh,
  download: IconDownload,
  menu: IconMenu,
  'menu-fold': IconMenuFold,
  'menu-unfold': IconMenuUnfold,
  more: IconMore,
  close: IconClose,
  sun: IconSun,
  moon: IconMoon,
  // Shell chrome and empty-state marks. These names were a second, hand-drawn
  // set until the merge; they resolve here now, so one topbar can no longer
  // show two different `close` drawings.
  search: IconSearch,
  bell: IconNotification,
  logs: IconList,
  // The palette's "switch theme" command: the same sun the topbar toggle shows.
  theme: IconSun,
  logout: IconExport,
  task: IconHistory,
  alert: IconExclamationCircle,
}

const icon = computed(() => icons[props.name] ?? IconApps)
</script>

<template>
  <!-- Decorative by default: every caller that uses an icon alone for meaning
       also passes a text label, and an unnamed <svg> is announced as nothing.
       A caller that needs the icon exposed can still pass its own aria-hidden /
       aria-label, which wins over these. -->
  <component :is="icon" :size="size" aria-hidden="true" focusable="false" />
</template>
