<script setup lang="ts">
// AI has five distinct jobs. Keeping them in one chat column made the board,
// scenario switches and cost controls invisible; page tabs give each job a
// full-width surface while the URL still restores the operator's place.
import { computed, nextTick, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { PageHeader, PageShell, UiPageTabs } from '../../components/ui'
import AiAutomationTab from './components/AiAutomationTab.vue'
import AiBoardTab from './components/AiBoardTab.vue'
import AiChatTab from './components/AiChatTab.vue'
import AiSkillsTab from './components/AiSkillsTab.vue'
import AiStatsTab from './components/AiStatsTab.vue'

const TABS = [
  { key: 'chat', title: '对话' },
  { key: 'board', title: '任务看板' },
  { key: 'skills', title: '技能' },
  { key: 'stats', title: '观测' },
  { key: 'automation', title: '自动化' },
]
const valid = new Set(TABS.map((tab) => tab.key))
const route = useRoute()
const router = useRouter()

const tab = computed({
  get: () => {
    const key = String(route.query.tab ?? '')
    return valid.has(key) ? key : 'chat'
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
    :class="{ 'is-chat': tab === 'chat' }"
  >
    <PageHeader
      title="AI助手"
      description="让它查、让它改；写操作必须确认。"
      compact
    />

    <UiPageTabs v-model:active-key="tab" :items="TABS" aria-label="AI 分类">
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
    </UiPageTabs>
  </PageShell>
</template>

<style scoped>
.ai-page.is-chat :deep(.ui-page-tabs) {
  flex: 1;
  min-height: 0;
}

.ai-page.is-chat :deep(.ui-page-tabs-panel) {
  display: flex;
  flex: 1;
  min-height: 0;
  flex-direction: column;
}

.ai-page.is-chat :deep(.ui-tab-panel) {
  flex: 1;
  min-height: 0;
}
</style>
