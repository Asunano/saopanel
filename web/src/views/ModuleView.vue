<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { menu } from '../state'
import HomeView from './HomeView.vue'
import EntrancePanel from './EntrancePanel.vue'
import AiView from './ai/index.vue'
import AppStoreView from './appstore/index.vue'
import CronView from './cron/index.vue'
import SiteView from './site/index.vue'
import DatabaseView from './database/index.vue'
import SettingsView from './settings/index.vue'
import { PageShell, UiEmpty, UiError, resolveTemplate } from '../components/ui'

// One route resolves every registered module. Which view renders is decided by
// the `component` field the registry publishes, not by a name switch in the
// frontend — that is how a disabled module also disappears from routing.
//
// A module without a builtin component is a shell: it renders through the same
// template table a ui.yaml page uses (list / form / detail), so the twelve
// placeholders and the two real pages share one rhythm.
const route = useRoute()

const current = computed(() => menu.modules.find((m) => m.path === route.path))
const template = computed(() => resolveTemplate(current.value?.page))
</script>

<template>
  <HomeView v-if="current?.component === 'home'" />
  <EntrancePanel v-else-if="current?.component === 'entrance'" />
  <AiView v-else-if="current?.component === 'ai'" />
  <AppStoreView v-else-if="current?.component === 'appstore'" />
  <CronView v-else-if="current?.component === 'cron'" />
  <SiteView v-else-if="current?.component === 'site'" />
  <DatabaseView v-else-if="current?.component === 'database'" />
  <SettingsView v-else-if="current?.component === 'settings'" />

  <component
    :is="template"
    v-else-if="current"
    :title="current.title"
    description="已注册，业务页面随所属里程碑提供。"
  >
    <template #empty>
      <UiEmpty :description="`${current.title}模块已注册，还没有业务页面。`" />
    </template>
  </component>

  <PageShell v-else>
    <UiError>该模块未启用或不存在，可能已在配置中禁用。</UiError>
  </PageShell>
</template>
