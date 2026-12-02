<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AlertKpiStrip from './AlertKpiStrip.vue'
import AlertEventsPanel from './AlertEventsPanel.vue'
import AlertRulesPanel from './AlertRulesPanel.vue'
import NotificationChannelsPanel from './NotificationChannelsPanel.vue'

defineProps<{ refreshKey: number }>()

const route = useRoute()
const router = useRouter()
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

  <div class="subtabs" role="tablist" aria-label="告警分类">
    <button
      v-for="item in items"
      :key="item.key"
      type="button"
      role="tab"
      class="subtab"
      :class="{ active: subtab === item.key }"
      :aria-selected="subtab === item.key"
      @click="subtab = item.key"
    >
      {{ item.title }}
    </button>
  </div>

  <AlertRulesPanel v-if="subtab === 'rules'" :refresh-key="refreshKey" />
  <AlertEventsPanel v-else-if="subtab === 'events'" :refresh-key="refreshKey" />
  <NotificationChannelsPanel v-else :refresh-key="refreshKey" />
</template>

<style scoped>
.subtabs {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
  padding: var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

.subtab {
  padding: var(--sp-8) var(--sp-16);
  border: 0;
  border-radius: var(--border-radius-medium);
  background: transparent;
  color: var(--color-text-2);
  font: inherit;
  font-size: var(--fs-body);
  cursor: pointer;
}

.subtab:hover {
  color: var(--color-text-1);
}

.subtab.active {
  background: var(--color-bg-2);
  color: rgb(var(--primary-6));
  box-shadow: var(--shadow-card);
}
</style>
