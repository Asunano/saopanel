<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { menu } from '../state'
import {
  PageHeader,
  PageShell,
  UiButton,
  UiCard,
  UiEmpty,
  UiIcon,
} from '../components/ui'

// One chunk per module: a broken or heavy page cannot stop the shell from
// resolving, and the browser only downloads the page the operator opened.
const HomeView = defineAsyncComponent(() => import('./HomeView.vue'))
const EntrancePanel = defineAsyncComponent(() => import('./EntrancePanel.vue'))
const AiView = defineAsyncComponent(() => import('./ai/index.vue'))
const AppStoreView = defineAsyncComponent(() => import('./appstore/index.vue'))
const CronView = defineAsyncComponent(() => import('./cron/index.vue'))
const SiteView = defineAsyncComponent(() => import('./site/index.vue'))
const DatabaseView = defineAsyncComponent(() => import('./database/index.vue'))
const RedisView = defineAsyncComponent(() => import('./redis/index.vue'))
const FileView = defineAsyncComponent(() => import('./file/index.vue'))
const LogsView = defineAsyncComponent(() => import('./logs/index.vue'))
const MonitorView = defineAsyncComponent(() => import('./monitor/index.vue'))
const SystemView = defineAsyncComponent(() => import('./system/index.vue'))
const TakeoverView = defineAsyncComponent(() => import('./takeover/index.vue'))
const SecurityView = defineAsyncComponent(() => import('./security/index.vue'))
const TerminalView = defineAsyncComponent(() => import('./terminal/index.vue'))
const SettingsView = defineAsyncComponent(() => import('./settings/index.vue'))
const DockerView = defineAsyncComponent(() => import('./docker/index.vue'))

// One route resolves every registered module. Which view renders is decided by
// the `component` field the registry publishes, not by a name switch in the
// frontend — that is how a disabled module also disappears from routing.
const route = useRoute()
const router = useRouter()
const current = computed(() => menu.modules.find((module) => module.path === route.path))
</script>

<template>
  <HomeView v-if="current?.component === 'home'" />
  <EntrancePanel v-else-if="current?.component === 'entrance'" />
  <AiView v-else-if="current?.component === 'ai'" />
  <AppStoreView v-else-if="current?.component === 'appstore'" />
  <CronView v-else-if="current?.component === 'cron'" />
  <SiteView v-else-if="current?.component === 'site'" />
  <DatabaseView v-else-if="current?.component === 'database'" />
  <RedisView v-else-if="current?.component === 'redis'" />
  <FileView v-else-if="current?.component === 'file'" />
  <LogsView v-else-if="current?.component === 'logs'" />
  <MonitorView v-else-if="current?.component === 'monitor'" />
  <SystemView v-else-if="current?.component === 'system'" />
  <TakeoverView v-else-if="current?.component === 'takeover'" />
  <SecurityView v-else-if="current?.component === 'security'" />
  <TerminalView v-else-if="current?.component === 'terminal'" />
  <SettingsView v-else-if="current?.component === 'settings'" />
  <DockerView v-else-if="current?.component === 'docker'" />

  <PageShell v-else-if="current">
    <PageHeader :title="current.title" :description="`${current.group} · 模块已注册，界面尚未接入`" />
    <UiCard :bordered="false">
      <div class="placeholder">
        <span class="placeholder-icon"><UiIcon :name="current.icon" :size="24" /></span>
        <UiEmpty :description="`${current.title}模块正在接入`">
          后端接口已经注册，但当前版本还没有提供可操作的页面。禁用该模块后不会出现在导航中。
          <div class="empty-action">
            <UiButton @click="router.push('/')">返回概览</UiButton>
          </div>
        </UiEmpty>
      </div>
    </UiCard>
  </PageShell>

  <PageShell v-else>
    <PageHeader title="页面不可用" description="该地址不属于任何已启用模块。" />
    <UiCard :bordered="false">
      <UiEmpty description="没有找到这个页面">
        模块可能已在 panel.yaml 中禁用，或链接已经过期。
        <div class="empty-action">
          <UiButton type="primary" @click="router.push('/')">返回概览</UiButton>
        </div>
      </UiEmpty>
    </UiCard>
  </PageShell>
</template>

<style scoped>
.placeholder {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-32) var(--sp-16);
}

.placeholder-icon {
  display: grid;
  width: var(--sp-32);
  height: var(--sp-32);
  place-items: center;
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-2);
  color: rgb(var(--primary-6));
}

.empty-action {
  margin-top: var(--sp-16);
}
</style>
