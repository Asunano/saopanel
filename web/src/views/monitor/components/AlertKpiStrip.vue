<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  describeMonitorError,
  getMonitorOverview,
  listEvents,
  type AlertEvent,
  type MonitorOverview,
} from '../../../api/monitor'
import { UiAlert, UiCard, UiSkeleton, UiSpin, UiTag, statusColor } from '../../../components/ui'

const props = defineProps<{ refreshKey: number }>()
const overview = ref<MonitorOverview | null>(null)
const events = ref<AlertEvent[]>([])
const eventsLoaded = ref(false)
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')

const openEvents = computed(() =>
  events.value.filter((event) => event.status === 'firing' || event.status === 'acknowledged'),
)
const kpis = computed(() => [
  {
    key: 'open',
    label: '未关闭事件',
    value: overview.value ? String(overview.value.open_events) : '—',
    hint: '触发中或已确认',
    tone: overview.value?.open_events ? 'danger' : 'success',
    state: overview.value?.open_events ? '需关注' : '正常',
  },
  {
    key: 'critical',
    label: '紧急',
    value: eventsLoaded.value
      ? String(openEvents.value.filter((event) => event.severity === 'critical').length)
      : '—',
    hint: '最近 500 条事件内',
    tone: openEvents.value.some((event) => event.severity === 'critical') ? 'danger' : 'neutral',
    state: openEvents.value.some((event) => event.severity === 'critical') ? '需关注' : '正常',
  },
  {
    key: 'warning',
    label: '警告',
    value: eventsLoaded.value
      ? String(openEvents.value.filter((event) => event.severity === 'warning').length)
      : '—',
    hint: '最近 500 条事件内',
    tone: openEvents.value.some((event) => event.severity === 'warning') ? 'warning' : 'neutral',
    state: openEvents.value.some((event) => event.severity === 'warning') ? '注意' : '正常',
  },
  {
    key: 'rules',
    label: '启用规则',
    value: overview.value ? String(overview.value.enabled_rules) : '—',
    hint: '持续满足阈值才触发',
    tone: 'info',
    state: overview.value?.enabled_rules ? '已启用' : '未配置',
  },
] as const)

async function load() {
  loading.value = !overview.value
  refreshing.value = true
  const [overviewResult, eventsResult] = await Promise.allSettled([
    getMonitorOverview(),
    listEvents('all', '', 500),
  ])
  const issues: string[] = []
  if (overviewResult.status === 'fulfilled') overview.value = overviewResult.value
  else issues.push(describeMonitorError(overviewResult.reason))
  if (eventsResult.status === 'fulfilled') {
    events.value = eventsResult.value
    eventsLoaded.value = true
  } else {
    issues.push(describeMonitorError(eventsResult.reason))
  }
  error.value = issues.join('；')
  loading.value = false
  refreshing.value = false
}

onMounted(load)
watch(() => props.refreshKey, load)
</script>

<template>
  <UiCard class="kpi-card">
    <UiAlert v-if="error" type="error" title="告警摘要读取失败">{{ error }}</UiAlert>
    <div v-if="refreshing && !loading" class="refresh-row" role="status">
      <UiSpin :size="14" />
      <span class="hint">正在刷新告警摘要…</span>
    </div>
    <UiSkeleton v-if="loading" :animation="true" />
    <div v-else class="kpi-strip">
      <div v-for="item in kpis" :key="item.key" class="kpi-item">
        <span class="kpi-label">{{ item.label }}</span>
        <div class="kpi-value-row">
          <strong class="kpi-value">{{ item.value }}</strong>
          <UiTag size="small" :color="statusColor(item.tone)">{{ item.state }}</UiTag>
        </div>
        <span class="hint">{{ item.hint }}</span>
      </div>
    </div>
  </UiCard>
</template>

<style scoped>
.refresh-row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.kpi-item {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-4) var(--sp-16);
  border-right: 1px solid var(--color-border-2);
}

.kpi-item:first-child {
  padding-left: 0;
}

.kpi-item:last-child {
  padding-right: 0;
  border-right: 0;
}

.kpi-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.kpi-value-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.kpi-value {
  font-size: var(--fs-hero);
  font-weight: 600;
  line-height: 1.2;
}

@media (max-width: 900px) {
  .refresh-row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.kpi-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--sp-12) 0;
  }

  .kpi-item:nth-child(2) {
    border-right: 0;
  }

  .kpi-item:nth-child(3) {
    padding-left: 0;
  }
}

@media (max-width: 480px) {
  .refresh-row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.kpi-strip {
    grid-template-columns: minmax(0, 1fr);
  }

  .kpi-item,
  .kpi-item:first-child,
  .kpi-item:nth-child(3) {
    padding: var(--sp-8) 0;
    border-right: 0;
    border-bottom: 1px solid var(--color-border-2);
  }

  .kpi-item:last-child {
    border-bottom: 0;
  }
}
</style>
