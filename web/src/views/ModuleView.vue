<script setup lang="ts">
import { computed, defineAsyncComponent, onErrorCaptured, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { menu } from '../state'
import { isChunkLoadError, recoverChunkError } from '../chunkRecovery'
import {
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
const FileView = defineAsyncComponent(() => import('./file/index.vue'))
const LogsView = defineAsyncComponent(() => import('./logs/index.vue'))
const MonitorView = defineAsyncComponent(() => import('./monitor/index.vue'))
const SystemView = defineAsyncComponent(() => import('./system/index.vue'))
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
const pageError = ref('')

// A lazy page chunk can fail after a deployment (old hashed URL) or a network
// drop. Without a handler the failed async component renders nothing and the
// whole content area looks empty; show the recovery state and let the guarded
// reload pick up the new index once.
onErrorCaptured((error) => {
  if (!isChunkLoadError(error)) return
  pageError.value = error instanceof Error ? error.message : String(error)
  recoverChunkError()
  return false
})

watch(
  () => route.path,
  () => {
    pageError.value = ''
  },
)

function reloadPage() {
  window.location.reload()
}
</script>

<template>
  <PageShell v-if="pageError">
    <UiCard :bordered="false">
      <UiEmpty description="页面资源未能加载">
        当前标签页可能是在面板更新前打开的，旧脚本已经失效；也可能是网络短暂中断。重新加载页面即可恢复。
        <div class="empty-action">
          <UiButton type="primary" @click="reloadPage">重新加载</UiButton>
        </div>
      </UiEmpty>
    </UiCard>
  </PageShell>

  <HomeView v-else-if="current?.component === 'home'" />
  <EntrancePanel v-else-if="current?.component === 'entrance'" />
  <AiView v-else-if="current?.component === 'ai'" />
  <AppStoreView v-else-if="current?.component === 'appstore'" />
  <CronView v-else-if="current?.component === 'cron'" />
  <SiteView v-else-if="current?.component === 'site'" />
  <DatabaseView v-else-if="current?.component === 'database'" />
  <FileView v-else-if="current?.component === 'file'" />
  <LogsView v-else-if="current?.component === 'logs'" />
  <MonitorView v-else-if="current?.component === 'monitor'" />
  <SystemView v-else-if="current?.component === 'system'" />
  <SecurityView v-else-if="current?.component === 'security'" />
  <TerminalView v-else-if="current?.component === 'terminal'" />
  <SettingsView v-else-if="current?.component === 'settings'" />
  <DockerView v-else-if="current?.component === 'docker'" />

  <PageShell v-else-if="current">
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
