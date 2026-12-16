<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { UiTabPane, UiTabs } from '../../../components/ui'
import AlertKpiStrip from './AlertKpiStrip.vue'
import AlertEventsPanel from './AlertEventsPanel.vue'
import AlertRulesPanel from './AlertRulesPanel.vue'
import NotificationChannelsPanel from './NotificationChannelsPanel.vue'

defineProps<{ refreshKey: number }>()

const route = useRoute()
const router = useRouter()
// The three categories are the three panes below; this list only keeps the
// `?sub=` query honest, so a bookmark or Back/Forward cannot select a tab that
// does not exist.
const items = [
  { key: 'rules', title: '规则' },
  { key: 'events', title: '事件' },
  { key: 'channels', title: '通知渠道' },
] as const
const valid = new Set(items.map((item) => item.key))
const subtab = computed({
  get: () => {
    const key = String(route.query.sub ?? '')
    return valid.has(key as (typeof items)[number]['key'])
      ? (key as (typeof items)[number]['key'])
      : 'rules'
  },
  set: (key: string) => {
    const query = { ...route.query }
    if (key === 'rules') delete query.sub
    else query.sub = key
    void router.replace({ query })
  },
})
</script>

<template>
  <AlertKpiStrip :refresh-key="refreshKey" />

  <!-- Arco 的页签条：role/aria、roving tabindex 和方向键由 UiTabs 补齐。
       选择仍写回 URL（?sub=），所以 Back/Forward 也能切页签；面板上的 v-if
       保留原行为——任一时刻只有当前面板的组件在 DOM 里。 -->
  <UiTabs v-model:active-key="subtab" size="small" aria-label="告警分类">
    <UiTabPane key="rules" title="规则">
      <AlertRulesPanel v-if="subtab === 'rules'" :refresh-key="refreshKey" />
    </UiTabPane>
    <UiTabPane key="events" title="事件">
      <AlertEventsPanel v-if="subtab === 'events'" :refresh-key="refreshKey" />
    </UiTabPane>
    <UiTabPane key="channels" title="通知渠道">
      <NotificationChannelsPanel v-if="subtab === 'channels'" :refresh-key="refreshKey" />
    </UiTabPane>
  </UiTabs>
</template>
