<script setup lang="ts">
import { computed } from 'vue'
import type { NodeView } from '../../../api'
import {
  UiAlert,
  UiEmpty,
  UiProgress,
  UiTag,
  statusColor,
} from '../../../components/ui'
import { ago, bytesKB, decimal, percent, ratio, unixTime, uptime } from '../format'

interface Metric {
  key: string
  label: string
  value: string
  hint: string
  ratio?: number
}

const props = defineProps<{
  node?: NodeView | null
  loading?: boolean
  error?: string
}>()

const snapshot = computed(() => props.node?.snapshot ?? null)
const online = computed(() => props.node?.status === 'online')

const facts = computed(() => {
  const snap = snapshot.value
  return [
    { label: '主机名', value: snap?.hostname || '—' },
    { label: '系统', value: props.node ? `${props.node.os}/${props.node.arch}` : '—' },
    { label: 'Agent', value: props.node?.agent_version || '—' },
    { label: '主机运行', value: uptime(snap?.uptime_sec) },
    { label: '快照时间', value: unixTime(snap?.taken_at) },
    { label: '最后心跳', value: ago(props.node?.last_seen_sec) },
  ]
})

const metrics = computed<Metric[]>(() => {
  const snap = snapshot.value
  if (!snap) return []

  const cpuRatio = snap.cpu.warming_up ? undefined : ratio(snap.cpu.usage_pct)
  const cpuValue = snap.cpu.warming_up ? '—' : percent(snap.cpu.usage_pct)
  const cpuHint = snap.cpu.warming_up
    ? '首次采样窗口不足 5 秒'
    : `${snap.cpu.cores || '—'} 核${snap.cpu.model ? ` · ${snap.cpu.model}` : ''}`

  const memRatio = ratio(snap.mem.used_pct)
  const memHint =
    snap.mem.total_kb > 0
      ? `${bytesKB(snap.mem.used_kb)} / ${bytesKB(snap.mem.total_kb)}`
      : '内存总量未上报'

  const cores = snap.cpu.cores > 0 ? snap.cpu.cores : undefined
  const loadRatio = cores ? ratio((snap.load.one / cores) * 100) : undefined
  const loadHint = cores
    ? `1 分钟 ${decimal(snap.load.one)} · 5 分钟 ${decimal(snap.load.five)} · 15 分钟 ${decimal(snap.load.fifteen)}`
    : '核心数未上报，无法换算负载比例'

  const diskRatio = ratio(snap.disk?.used_pct)
  const diskHint =
    snap.disk && snap.disk.total_kb > 0
      ? `${bytesKB(snap.disk.used_kb)} / ${bytesKB(snap.disk.total_kb)}`
      : '根盘容量未上报'

  return [
    { key: 'cpu', label: 'CPU 使用率', value: cpuValue, hint: cpuHint, ratio: cpuRatio },
    { key: 'mem', label: '内存', value: percent(snap.mem.used_pct), hint: memHint, ratio: memRatio },
    { key: 'load', label: '系统负载', value: decimal(snap.load.one), hint: loadHint, ratio: loadRatio },
    {
      key: 'disk',
      label: '根盘使用率',
      value: snap.disk ? percent(snap.disk.used_pct) : '—',
      hint: diskHint,
      ratio: diskRatio,
    },
    {
      key: 'services',
      label: '服务单元（systemd）',
      value: snap.services.systemd ? String(snap.services.enabled) : '—',
      hint: snap.services.systemd ? 'systemd 已启用单元' : '未检测到 systemd',
    },
  ]
})
</script>

<template>
  <UiAlert v-if="loading && !node" type="info">正在读取节点状态…</UiAlert>
  <UiAlert v-else-if="error && !node" type="warning" title="节点状态未能读取">
    {{ error }}
  </UiAlert>
  <UiEmpty v-else-if="!node" description="还没有节点上报主机指标">
    在受管机器上启动 agent 后，节点会主动连接面板并出现在这里。
  </UiEmpty>

  <div v-else class="snapshot">
    <div class="snapshot-head">
      <div>
        <strong>{{ node.name }}</strong>
        <span class="hint"> · {{ node.os }}/{{ node.arch }} · agent {{ node.agent_version }}</span>
      </div>
      <div class="row">
        <UiTag size="small" :color="statusColor(online ? 'success' : 'neutral')">
          {{ online ? '在线' : '离线' }}
        </UiTag>
        <span class="hint">{{ ago(node.last_seen_sec) }}</span>
      </div>
    </div>

    <UiAlert v-if="!online" type="warning" title="节点离线">
      当前展示的是最后一次成功上报的指标；恢复连接后会自动更新。
    </UiAlert>

    <UiAlert v-if="!snapshot" type="warning" title="还没有主机指标">
      节点已接入，但尚未收到快照。请检查 agent 的指标采集权限或日志。
    </UiAlert>

    <template v-if="snapshot">
      <div class="fact-grid stat-grid">
        <div v-for="fact in facts" :key="fact.label" class="fact">
          <span class="hint">{{ fact.label }}</span>
          <span>{{ fact.value }}</span>
        </div>
      </div>

      <div class="metric-grid stat-grid">
        <article v-for="metric in metrics" :key="metric.key" class="metric">
          <div class="metric-label">{{ metric.label }}</div>
          <div class="metric-value">{{ metric.value }}</div>
          <div class="metric-hint">{{ metric.hint }}</div>
          <UiProgress
            v-if="metric.ratio !== undefined"
            :percent="metric.ratio"
            :show-text="false"
            size="small"
          />
        </article>
      </div>
    </template>
  </div>
</template>

<style scoped>
.snapshot {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.snapshot-head,
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.snapshot-head {
  justify-content: space-between;
}

.fact-grid,
.metric-grid {
  display: grid;
}

.fact {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.fact span:last-child {
  overflow-wrap: anywhere;
}

/* The five readings are a section of the snapshot card, not five small cards:
   the surface belongs to the card above, so the block keeps only a hairline
   separator and the shared grid rhythm. */
.metric-grid {
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
}

.metric {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.metric-label,
.metric-hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.metric-value {
  font-size: var(--fs-page);
  font-weight: 600;
  line-height: 1.2;
}

.metric-hint {
  min-height: 1.4em;
  overflow-wrap: anywhere;
}
</style>
