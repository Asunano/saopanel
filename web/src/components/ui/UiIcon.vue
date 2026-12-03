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
  IconFile,
  IconFolder,
  IconHome,
  IconMenu,
  IconMenuFold,
  IconMenuUnfold,
  IconMoon,
  IconMore,
  IconPublic,
  IconRefresh,
  IconRobot,
  IconSafe,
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
}

const icon = computed(() => icons[props.name] ?? IconApps)
</script>

<template>
  <component :is="icon" :size="size" />
</template>
