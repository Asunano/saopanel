<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useShellActivity } from '../../composables/useShellActivity'
import { UiAlert, UiButton, UiIcon, UiSpin, UiTag, statusColor, type StatusTone } from '../ui'
import ShellDrawer from './ShellDrawer.vue'
import ShellJobDetail from './ShellJobDetail.vue'
import ShellJobList from './ShellJobList.vue'
import { ALERT_PAGE, type ShellJob } from './notificationModel'

const open = defineModel<boolean>('open', { default: false })
const router = useRouter()
const {
  runningJobs,
  recentJobs,
  openAlerts,
  openAlertCount,
  badgeCount,
  loading,
  refreshing,
  error,
  lastUpdated,
  refresh,
} = useShellActivity()

const selected = ref<ShellJob | null>(null)
const badgeLabel = computed(() => (badgeCount.value > 99 ? '99+' : String(badgeCount.value)))
const ariaLabel = computed(() => `通知与任务，${badgeCount.value} 个未读`)

function severityTone(severity: string): StatusTone {
  if (severity === 'critical') return 'danger'
  if (severity === 'warning') return 'warning'
  return 'info'
}

function severityLabel(severity: string): string {
  if (severity === 'critical') return '严重'
  if (severity === 'warning') return '警告'
  return '提示'
}

function statusLabel(status: string): string {
  if (status === 'firing') return '触发中'
  if (status === 'acknowledged') return '已确认'
  if (status === 'resolved') return '已恢复'
  if (status === 'closed') return '已关闭'
  return status
}

function timeOf(ts: number): string {
  return new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
}

function selectJob(job: ShellJob): void {
  selected.value = job
}

function go(path: string): void {
  open.value = false
  selected.value = null
  void router.push(path)
}

watch(open, (visible) => {
  if (visible) void refresh()
  else selected.value = null
})
</script>

<template>
  <!-- The bell is Arco's small text button. The badge stays a sibling rather than
       default-slot content: Arco pads a button that has a default slot, so with
       the badge inside it the control would no longer be the 28px icon button. -->
  <span class="nc-bell">
    <UiButton
      class="nc-trigger"
      type="text"
      size="small"
      :aria-label="ariaLabel"
      aria-haspopup="dialog"
      :aria-expanded="open"
      @click="open = !open"
    >
      <template #icon>
        <UiIcon name="bell" :size="17" />
      </template>
    </UiButton>
    <span class="nc-badge" :class="{ 'is-zero': badgeCount === 0 }" aria-hidden="true">
      {{ badgeLabel }}
    </span>
  </span>

  <ShellDrawer
    :open="open"
    :title="selected ? '任务详情' : '通知与任务'"
    aria-label="通知与任务"
    @close="open = false"
  >
    <ShellJobDetail
      v-if="selected"
      :job="selected"
      @back="selected = null"
      @changed="refresh"
    />

    <template v-else>
      <div class="nc-summary">
        <span><strong>{{ runningJobs.length }}</strong> 运行中</span>
        <span><strong>{{ recentJobs.length }}</strong> 历史任务</span>
        <span><strong>{{ openAlertCount }}</strong> 未关闭告警</span>
        <UiButton class="nc-refresh" size="mini" :loading="refreshing" @click="refresh">刷新</UiButton>
      </div>

      <UiAlert v-if="error" type="error" :closable="false" class="nc-error">
        {{ error }}
        <template #action>
          <UiButton size="mini" @click="refresh">重试</UiButton>
        </template>
      </UiAlert>

      <!-- The waiting state is Arco's spin. Its tip keeps the sentence, and UiSpin makes the spinner a
           status region, which the hand-written role="status" did by hand. -->
      <UiSpin
        v-if="loading && !runningJobs.length && !recentJobs.length && !openAlerts.length"
        class="nc-state"
        tip="正在读取任务与告警…"
      />

      <template v-else>
        <section class="nc-section" aria-labelledby="nc-jobs-title">
          <h3 id="nc-jobs-title" class="nc-section-title">
            <UiIcon name="task" :size="15" />
            运行中的任务
          </h3>
          <ShellJobList
            :jobs="runningJobs"
            empty="没有运行中的任务。新任务会在下一次检查时出现。"
            @select="selectJob"
          />
        </section>

        <section class="nc-section" aria-labelledby="nc-history-title">
          <h3 id="nc-history-title" class="nc-section-title">
            <UiIcon name="clock" :size="15" />
            最近任务
          </h3>
          <ShellJobList
            :jobs="recentJobs"
            empty="暂无任务记录。安装、升级、备份等任务完成后会保留在这里。"
            @select="selectJob"
          />
        </section>

        <section class="nc-section" aria-labelledby="nc-alerts-title">
          <h3 id="nc-alerts-title" class="nc-section-title">
            <UiIcon name="alert" :size="15" />
            最近告警
          </h3>
          <p v-if="!openAlerts.length" class="nc-empty" role="status">
            最近没有未关闭的告警。
          </p>
          <ul v-else class="nc-list">
            <li v-for="alert in openAlerts" :key="alert.id">
              <button type="button" class="nc-item" @click="go(ALERT_PAGE)">
                <span class="nc-item-main">
                  <span class="nc-item-title">{{ alert.rule_name || alert.message || alert.metric }}</span>
                  <span class="nc-item-meta">
                    {{ alert.node_id || '未指定节点' }} · {{ statusLabel(alert.status) }} · {{ timeOf(alert.updated_at) }}
                  </span>
                </span>
                <UiTag size="small" :color="statusColor(severityTone(alert.severity))">
                  {{ severityLabel(alert.severity) }}
                </UiTag>
              </button>
            </li>
          </ul>
        </section>
      </template>
    </template>

    <template #footer>
      <template v-if="selected">运行中的任务会自动刷新日志，完成后日志仍会保留。</template>
      <template v-else>每 30 秒检查一次，页面隐藏时暂停。最后更新 {{ lastUpdated || '—' }}</template>
    </template>
  </ShellDrawer>
</template>

<style scoped>
.nc-bell {
  position: relative;
  display: inline-flex;
}

/* Arco paints the button, its hover and its focus ring. The open state is the
   one thing the library has no equivalent for, so it is the only rule here. */
.nc-trigger[aria-expanded='true'] {
  background: var(--color-fill-2);
}

.nc-badge {
  position: absolute;
  top: 0;
  right: 0;
  pointer-events: none;
  min-width: var(--sp-16);
  height: var(--sp-16);
  padding: 0 var(--sp-4);
  border-radius: var(--border-radius-round);
  background: rgb(var(--danger-6));
  color: var(--color-white);
  font-size: var(--fs-hint);
  font-variant-numeric: tabular-nums;
  line-height: var(--sp-16);
  text-align: center;
}

.nc-badge.is-zero {
  background: var(--color-fill-3);
  color: var(--color-text-3);
}

.nc-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8) var(--sp-12);
  margin-bottom: var(--sp-16);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.nc-summary strong {
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-variant-numeric: tabular-nums;
}

.nc-refresh {
  margin-left: auto;
}

.nc-error {
  margin-bottom: var(--sp-12);
}

.nc-state,
.nc-empty {
  margin: 0;
  padding: var(--sp-16);
  border: 1px dashed var(--color-border-2);
  border-radius: var(--border-radius-medium);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-align: center;
}

.nc-section + .nc-section {
  margin-top: var(--sp-16);
}

.nc-section-title {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin: 0 0 var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-body);
  font-weight: 600;
}

.nc-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding: 0;
  list-style: none;
}

.nc-item {
  display: flex;
  width: 100%;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.nc-item:hover {
  border-color: rgba(var(--primary-6), 0.38);
  background: var(--color-fill-1);
}

.nc-item-main {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
}

.nc-item-title,
.nc-item-meta {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nc-item-title {
  font-size: var(--fs-body);
}

.nc-item-meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
