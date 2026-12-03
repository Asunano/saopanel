<script setup lang="ts">
// The overview's second row: live network/disk detail plus the latest alert
// events. Load averages moved out; the operator asked for NIC/disk drill-down
// instead of a third copy of the load metric.
import { onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import type { Snapshot } from '../../api'
import { describeMonitorError, listEvents, type AlertEvent } from '../../api/monitor'
import {
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  type StatusTone,
} from '../../components/ui'
import NetworkDiskDetails from './NetworkDiskDetails.vue'

const props = defineProps<{
  nodeId: string
  isAdmin: boolean
  refreshKey: number
  snapshot?: Snapshot
}>()

const events = ref<AlertEvent[]>([])
const eventLoading = ref(false)
const eventError = ref('')
let eventSeq = 0

function severityTone(value: string): StatusTone {
  if (value === 'critical') return 'danger'
  if (value === 'warning') return 'warning'
  return 'info'
}

function severityText(value: string): string {
  if (value === 'critical') return '严重'
  if (value === 'warning') return '警告'
  return '提示'
}

function time(value: number): string {
  return new Date(value * 1000).toLocaleString('zh-CN', { hour12: false })
}

async function loadEvents() {
  if (!props.isAdmin) return
  const seq = ++eventSeq
  eventLoading.value = !events.value.length
  try {
    events.value = await listEvents('all', props.nodeId, 6)
    eventError.value = ''
  } catch (error) {
    if (seq !== eventSeq) return
    eventError.value = describeMonitorError(error)
  } finally {
    if (seq === eventSeq) eventLoading.value = false
  }
}

function reload() {
  void loadEvents()
}

watch(
  () => [props.nodeId, props.refreshKey, props.isAdmin],
  reload,
)
onMounted(reload)
</script>

<template>
  <div class="insights">
    <NetworkDiskDetails :snapshot="snapshot" />

    <UiCard class="event-card" :bordered="false" fill>
      <div class="event-head">
        <div>
          <h2>最近事件</h2>
          <span class="hint">当前节点的最近告警事件</span>
        </div>
        <RouterLink class="event-link" :to="{ path: '/monitor', query: { tab: 'alerts', sub: 'events' } }">
          查看全部
        </RouterLink>
      </div>

      <UiAlert v-if="eventError" type="error" title="事件读取失败">
        {{ eventError }}
        <template #action>
          <UiButton size="small" @click="loadEvents">重试</UiButton>
        </template>
      </UiAlert>
      <UiSkeleton v-if="eventLoading" :animation="true" />
      <EmptyState
        v-else-if="!eventLoading && !events.length && !eventError"
        :title="isAdmin ? '暂无告警事件' : '仅管理员可见'"
        :reason="isAdmin ? '阈值触发后，事件会出现在这里。' : '当前账号不会发起监控请求。'"
        :next="isAdmin ? '可在监控页配置告警规则。' : '使用管理员账号查看。'"
      />
      <ol v-else class="event-list">
        <li v-for="event in events" :key="event.id">
          <StatusTag :tone="severityTone(event.severity)" :text="severityText(event.severity)" dot />
          <div class="event-body">
            <strong>{{ event.rule_name }}</strong>
            <span class="hint">{{ event.message }}</span>
          </div>
          <time>{{ time(event.started_at) }}</time>
        </li>
      </ol>
    </UiCard>
  </div>
</template>

<style scoped>
.insights {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(320px, 1fr);
  align-items: stretch;
  gap: var(--sp-16);
  height: 100%;
  min-width: 0;
}

.event-card {
  display: flex;
  min-width: 0;
  flex-direction: column;
  height: 100%;
}

.event-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.event-head h2 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.event-head .hint {
  margin-top: var(--sp-4);
}

.event-link {
  flex: none;
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  text-decoration: none;
}

.event-list {
  display: flex;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  overflow: auto;
  list-style: none;
}

.event-list li {
  display: flex;
  align-items: flex-start;
  gap: var(--sp-8);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.event-body {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
}

.event-body .hint {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.event-list time {
  flex: none;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 1100px) {
  .insights {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
