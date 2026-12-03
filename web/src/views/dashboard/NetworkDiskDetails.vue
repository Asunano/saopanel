<script setup lang="ts">
// Live network / disk details for the overview. The server keeps one snapshot
// per refresh; this card keeps a short client-side ring of those samples so the
// chart is useful without adding per-NIC/per-disk columns to the history DB.
import { computed, ref, watch } from 'vue'
import type { DiskIO, NetInterface, Snapshot } from '../../api'
import type { HistoryPoint } from '../../api/monitor'
import { ChartCard, StatusTag, UiSelect } from '../../components/ui'
import MetricChart, { type MetricSeries } from '../monitor/components/MetricChart.vue'

const props = defineProps<{ snapshot?: Snapshot }>()

type Mode = 'network' | 'disk'
const mode = ref<Mode>('network')
const iface = ref('')
const selected = ref<string[]>([])
const samples = ref<HistoryPoint[]>([])
const MAX = 120

const interfaces = computed<NetInterface[]>(() => props.snapshot?.net?.interfaces ?? [])
const disks = computed<DiskIO[]>(() => props.snapshot?.disk?.io ?? [])
const ifaceOptions = computed(() => interfaces.value.map((item) => ({ label: item.name, value: item.name })))
const diskOptions = computed(() => disks.value.map((item) => ({ label: item.name, value: item.name })))
const selectedDisks = computed(() => disks.value.filter((item) => selected.value.includes(item.name)))

const ifaceStat = computed(() => {
  const found = interfaces.value.find((item) => item.name === iface.value)
  if (found) return found
  return {
    name: iface.value || '全部网卡',
    rx_bps: props.snapshot?.net?.rx_bps ?? 0,
    tx_bps: props.snapshot?.net?.tx_bps ?? 0,
  }
})

const diskTotal = computed(() => {
  const out = { read_bps: 0, write_bps: 0, read_iops: 0, write_iops: 0, await_ms: 0 }
  for (const item of selectedDisks.value) {
    out.read_bps += item.read_bps
    out.write_bps += item.write_bps
    out.read_iops += item.read_iops
    out.write_iops += item.write_iops
    out.await_ms += item.await_ms ?? 0
  }
  if (selectedDisks.value.length > 1) out.await_ms /= selectedDisks.value.length
  return out
})

const series = computed<MetricSeries[]>(() =>
  mode.value === 'network'
    ? [
        { key: 'net_rx', label: '下行', tone: 'info', factor: 1 / 1024, suffix: ' KiB/s' },
        { key: 'net_tx', label: '上行', tone: 'success', factor: 1 / 1024, suffix: ' KiB/s' },
      ]
    : [
        { key: 'disk_read', label: '读取', tone: 'info', factor: 1 / 1024, suffix: ' KiB/s' },
        { key: 'disk_write', label: '写入', tone: 'warning', factor: 1 / 1024, suffix: ' KiB/s' },
      ],
)

const legend = computed(() =>
  series.value.map((item) => ({ key: item.key, label: item.label, tone: item.tone })),
)
const title = computed(() => (mode.value === 'network' ? '网络详情' : '磁盘 IO'))
const empty = computed(() => !props.snapshot)

function blank(ts: number): HistoryPoint {
  return {
    ts,
    cpu: 0,
    mem_used_kb: 0,
    mem_total_kb: 0,
    mem_pct: 0,
    disk_used_kb: 0,
    disk_total_kb: 0,
    disk_pct: 0,
    load1: 0,
    load5: 0,
    load15: 0,
    net_rx: 0,
    net_tx: 0,
  }
}

function append(snapshot: Snapshot) {
  const ts = snapshot.taken_at || Math.floor(Date.now() / 1000)
  const point = blank(ts)
  point.net_rx = ifaceStat.value.rx_bps
  point.net_tx = ifaceStat.value.tx_bps
  point.disk_read = diskTotal.value.read_bps
  point.disk_write = diskTotal.value.write_bps
  const last = samples.value[samples.value.length - 1]
  if (last && last.ts === ts) samples.value[samples.value.length - 1] = point
  else samples.value = [...samples.value, point].slice(-MAX)
}

watch(
  interfaces,
  (list) => {
    if (!list.some((item) => item.name === iface.value)) iface.value = list[0]?.name ?? ''
  },
  { immediate: true },
)
watch(
  disks,
  (list) => {
    const names = list.map((item) => item.name)
    const next = selected.value.filter((name) => names.includes(name))
    if (next.length !== selected.value.length) selected.value = next
    if (!selected.value.length) selected.value = names
  },
  { immediate: true },
)
watch(
  () => props.snapshot,
  (snapshot) => {
    if (snapshot) append(snapshot)
  },
  { immediate: true, deep: true },
)
watch([mode, iface, selected], () => {
  // A new selection starts a new series; keeping mixed NIC/disk samples would
  // silently draw one selector's history under another.
  samples.value = []
  if (props.snapshot) append(props.snapshot)
})

function formatBps(value: number): string {
  if (value >= 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MiB/s`
  if (value >= 1024) return `${(value / 1024).toFixed(1)} KiB/s`
  return `${Math.round(value)} B/s`
}

function formatIops(value: number): string {
  return value >= 100 ? value.toFixed(0) : value.toFixed(1)
}
</script>

<template>
  <ChartCard
    class="detail-chart"
    :title="title"
    :legend="legend"
    :empty="empty"
    :refreshable="false"
    empty-title="等待节点数据"
    empty-reason="节点首次上报后，这里会显示网络和磁盘 IO 的实时曲线。"
    empty-next="确认节点在线；页面每 10 秒自动刷新。"
  >
    <template #tools>
      <div class="detail-tools">
        <div class="mode-tabs" role="group" aria-label="详情类型">
          <button
            v-for="item in [
              { key: 'network', label: '网络' },
              { key: 'disk', label: '磁盘' },
            ]"
            :key="item.key"
            type="button"
            class="mode-tab"
            :class="{ active: mode === item.key }"
            :aria-pressed="mode === item.key"
            @click="mode = item.key as Mode"
          >
            {{ item.label }}
          </button>
        </div>
        <StatusTag class="refresh-tag" tone="success" text="自动刷新 10s" dot />
      </div>
    </template>

    <div class="detail-controls">
      <UiSelect
        v-if="mode === 'network'"
        v-model="iface"
        class="detail-select"
        size="small"
        :options="ifaceOptions"
        placeholder="选择网卡"
      />
      <UiSelect
        v-else
        v-model="selected"
        class="detail-select"
        size="small"
        multiple
        :options="diskOptions"
        placeholder="选择磁盘"
      />
    </div>

    <div v-if="mode === 'network'" class="stats">
      <span class="stat"><b>{{ formatBps(ifaceStat.rx_bps) }}</b><small>下行</small></span>
      <span class="stat"><b>{{ formatBps(ifaceStat.tx_bps) }}</b><small>上行</small></span>
      <span class="stat"><b>{{ ifaceStat.name }}</b><small>网卡</small></span>
    </div>
    <div v-else class="stats">
      <span class="stat"><b>{{ formatBps(diskTotal.read_bps) }}</b><small>读取</small></span>
      <span class="stat"><b>{{ formatBps(diskTotal.write_bps) }}</b><small>写入</small></span>
      <span class="stat"><b>{{ formatIops(diskTotal.read_iops + diskTotal.write_iops) }}</b><small>IOPS</small></span>
      <span class="stat"><b>{{ diskTotal.await_ms.toFixed(1) }} ms</b><small>平均 await</small></span>
    </div>

    <MetricChart :points="samples" :series="series" :aria-label="`${title}实时曲线`" />

    <div v-if="mode === 'disk' && selectedDisks.length" class="disk-list">
      <div v-for="disk in selectedDisks" :key="disk.name" class="disk-row">
        <strong>{{ disk.name }}</strong>
        <span>读 {{ formatBps(disk.read_bps) }}</span>
        <span>写 {{ formatBps(disk.write_bps) }}</span>
        <span>IOPS {{ formatIops(disk.read_iops + disk.write_iops) }}</span>
        <span>await {{ (disk.await_ms ?? 0).toFixed(1) }} ms</span>
      </div>
    </div>
  </ChartCard>
</template>

<style scoped>
.detail-chart {
  height: 100%;
  min-height: var(--size-260);
}

.detail-tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.mode-tabs {
  display: inline-flex;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.mode-tab {
  min-height: var(--control-height-sm);
  padding: 0 var(--sp-8);
  border: 0;
  border-right: 1px solid var(--color-border-2);
  background: var(--color-bg-2);
  color: var(--color-text-3);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.mode-tab:last-child {
  border-right: 0;
}

.mode-tab.active {
  background: var(--color-fill-2);
  color: var(--color-text-1);
  font-weight: 600;
}

.detail-controls {
  margin-bottom: var(--sp-8);
}

.detail-select {
  width: var(--size-240);
  max-width: 100%;
}

.refresh-tag {
  margin-left: auto;
}

.stats {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-16);
  margin-bottom: var(--sp-8);
}

.stat {
  display: inline-flex;
  align-items: baseline;
  gap: var(--sp-4);
}

.stat b {
  font-size: var(--fs-body);
  font-variant-numeric: tabular-nums;
}

.stat small {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.disk-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  max-height: var(--size-120);
  margin-top: var(--sp-8);
  overflow: auto;
}

.disk-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.disk-row strong {
  color: var(--color-text-2);
}

@media (max-width: 720px) {
  .refresh-tag {
    display: none;
  }

  .detail-controls {
    display: flex;
  }

  .detail-select {
    width: 100%;
  }
}
</style>
