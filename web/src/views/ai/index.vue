<script setup lang="ts">
// AI has five distinct jobs plus its own configuration. Keeping them in one
// chat column made the board, scenario switches and cost controls invisible;
// page tabs give each job a full-width surface while the URL still restores
// the operator's place.
import { computed, nextTick, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { PageShell, UiAlert, UiPageTabs } from '../../components/ui'
import { session } from '../../state'
import AiAutomationTab from './components/AiAutomationTab.vue'
import AiModelSettingsCard from './components/AiModelSettingsCard.vue'
import AiBoardTab from './components/AiBoardTab.vue'
import AiChatTab from './components/AiChatTab.vue'
import AiSkillsTab from './components/AiSkillsTab.vue'
import AiStatsTab from './components/AiStatsTab.vue'

// Model configuration belongs to the assistant it configures, not to the
// panel-wide settings page: the same Key, Base URL and reasoning parameters are
// what this page's turns use. The whole page is admin-only because /api/ai/* is
// (internal/api/router.go, moduleAdminOnly): a viewer/operator used to get a
// dead page whose every request was a 403 disguised as "读取失败，重试".
type AiTab = { key: string; title: string; adminOnly?: boolean }
const TABS: AiTab[] = [
  { key: 'chat', title: '对话' },
  { key: 'board', title: '任务看板' },
  { key: 'skills', title: '技能' },
  { key: 'stats', title: '观测' },
  { key: 'automation', title: '自动化' },
  { key: 'models', title: '模型', adminOnly: true },
]
const isAdmin = computed(() => session.user?.role === 'admin')
const tabs = computed(() => TABS.filter((tab) => !tab.adminOnly || isAdmin.value))
const valid = computed(() => new Set(tabs.value.map((tab) => tab.key)))
const route = useRoute()
const router = useRouter()

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return valid.value.has(key) ? key : 'chat'
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'chat') delete query.tab
    else query.tab = key
    void router.replace({ query })
  },
})

watch(tab, () => {
  void nextTick(() => document.getElementById('main-content')?.scrollTo({ top: 0 }))
})
</script>

<template>
  <PageShell
    :fill="tab === 'chat'"
    class="ai-page"
  >
    <div v-if="!isAdmin" class="ai-forbidden">
      <UiAlert type="error" title="需要管理员权限">
        AI 助手只对管理员开放；当前账号没有访问 /api/ai 的权限，重试不会改变这一点。
      </UiAlert>
    </div>

    <UiPageTabs
      v-else
      v-model:active-key="tab"
      :items="tabs"
      :fill="tab === 'chat'"
      aria-label="AI 分类"
    >
      <template #tab-chat>
        <AiChatTab />
      </template>
      <template #tab-board>
        <AiBoardTab />
      </template>
      <template #tab-skills>
        <AiSkillsTab />
      </template>
      <template #tab-stats>
        <AiStatsTab />
      </template>
      <template #tab-automation>
        <AiAutomationTab />
      </template>
      <template #tab-models>
        <AiModelSettingsCard />
      </template>
    </UiPageTabs>
  </PageShell>
</template>

<style scoped>
.ai-forbidden {
  padding: var(--sp-16);
}
</style>
