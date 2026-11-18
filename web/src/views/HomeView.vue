<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, type Health, type NodeView } from '../api'
import { DetailPage, UiButton, UiCard, UiEmpty, UiIcon, UiProgress, UiTable, UiTag } from '../components/ui'

// The dashboard is the only builtin view. It reads two endpoints and nothing
// else: /api/nodes for host state, /api/health for the panel version. No
// module-specific request is made here, which is what keeps a disabled module
// from being contacted by the home page (05 §M0-4 acceptance).

const nodes = ref<NodeView[]>([])
const health = ref<Health | null>(null)
const loading = ref(true)
const error = ref('')
const refreshed = ref('')
let timer: number | undefined

const primary = computed(() => nodes.value[0])

async function refresh() {
  try {
    const [n, h] = await Promise.all([api.nodes(), api.health()])
    nodes.value = n.nodes
    health.value = h
    error.value = ''
    refreshed.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  refresh()
  timer = window.setInterval(refresh, 10_000)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})

function kb(v?: number): string {
  if (!v || v <= 0) return '—'
  const gb = v / 1024 / 1024
  if (gb >= 1024) return (gb / 1024).toFixed(1) + ' TB'
  if (gb >= 1) return gb.toFixed(1) + ' GB'
  return Math.round(v / 1024) + ' MB'
}

function pct(v?: number): string {
  return typeof v === 'number' ? v.toFixed(1) + '%' : '—'
}

function num(v?: number, digits = 2): string {
  return typeof v === 'number' ? v.toFixed(digits) : '—'
}

function uptime(sec?: number): string {
  if (!sec || sec <= 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return `${d} 天 ${h} 小时`
  if (h > 0) return `${h} 小时 ${m} 分`
  return `${m} 分钟`
}

function ago(sec?: number): string {
  if (typeof sec !== 'number') return '—'
  if (sec < 5) return '刚刚'
  if (sec < 60) return `${Math.round(sec)} 秒前`
  if (sec < 3600) return `${Math.round(sec / 60)} 分钟前`
  return `${Math.round(sec / 3600)} 小时前`
}

const tabs = [
  { key: 'resources', title: '资源' },
  { key: 'nodes', title: '节点' },
]

const facts = computed(() => {
  const node = primary.value
  return [
    { label: '节点', value: node ? `${node.name} · ${node.os}/${node.arch}` : '等待节点接入' },
    { label: '状态', value: node ? (node.status === 'online' ? '在线' : '离线') : '—' },
    { label: '版本', value: health.value ? `${health.value.version} (${health.value.commit})` : '—' },
    { label: '数据库', value: health.value?.db ?? '—' },
    { label: '节点数', value: String(nodes.value.length) },
    { label: '最后刷新', value: refreshed.value || '—' },
  ]
})

const columns = [
  { title: '节点', dataIndex: 'name', slotName: 'name' },
  { title: '状态', slotName: 'status', width: 100 },
  { title: 'CPU', slotName: 'cpu', width: 96 },
  { title: '内存', slotName: 'mem', width: 96 },
  { title: '运行', slotName: 'uptime', width: 140 },
  { title: '心跳', slotName: 'seen', width: 100, align: 'right' },
]

const cards = computed(() => {
  const s = primary.value?.snapshot
  const cores = s?.cpu.cores && s.cpu.cores > 0 ? s.cpu.cores : 1
  return [
    {
      key: 'load',
      icon: 'speedometer',
      label: '负载',
      value: s ? num(s.load.one) : '—',
      hint: s ? `5 分钟 ${num(s.load.five)} · 15 分钟 ${num(s.load.fifteen)}` : '等待节点上报',
      bar: s ? Math.min(100, (s.load.one / cores) * 100) : 0,
    },
    {
      key: 'mem',
      icon: 'cpu',
      label: '内存',
      value: s ? pct(s.mem.used_pct) : '—',
      hint: s ? `${kb(s.mem.used_kb)} / ${kb(s.mem.total_kb)}` : '等待节点上报',
      bar: s ? s.mem.used_pct : 0,
    },
    {
      key: 'disk',
      icon: 'database',
      label: '磁盘',
      value: s ? pct(s.disk?.used_pct) : '—',
      hint: s ? `${kb(s.disk?.used_kb)} / ${kb(s.disk?.total_kb)}` : '等待节点上报',
      bar: s ? (s.disk?.used_pct ?? 0) : 0,
    },
    {
      key: 'services',
      icon: 'box',
      label: '服务',
      value: s ? String(s.services.enabled) : '—',
      hint: s ? (s.services.systemd ? 'systemd 已启用单元' : '未检测到 systemd') : '等待节点上报',
      bar: 0,
    },
  ]
})
</script>

<template>
  <DetailPage
    title="概览"
    description="主机状态每 10 秒自动刷新，数据来自已接入的 agent。"
    :items="facts"
    :tabs="tabs"
    :error="error"
  >
    <template #extra>
      <span class="hint">{{ refreshed }}</span>
      <UiButton @click="refresh">
        <template #icon>
          <UiIcon name="refresh" :size="16" />
        </template>
        刷新
      </UiButton>
    </template>

    <template #tab-resources>
      <div class="stat-grid">
        <UiCard v-for="c in cards" :key="c.key">
          <div class="stat-label">
            <UiIcon :name="c.icon" :size="16" />
            <span>{{ c.label }}</span>
          </div>
          <div class="stat-value">{{ c.value }}</div>
          <div class="hint">{{ c.hint }}</div>
          <UiProgress
            v-if="c.bar > 0"
            :percent="Math.min(100, c.bar) / 100"
            :show-text="false"
            size="small"
          />
        </UiCard>
      </div>
    </template>

    <template #tab-nodes>
      <UiTable
        :columns="columns"
        :data="nodes"
        :loading="loading"
        row-key="id"
        :pagination="false"
        :bordered="false"
        stripe
      >
        <template #empty>
          <UiEmpty description="还没有节点接入">
            在受管机器上启动 agent，它会主动连到面板并出现在这里：
            <code class="mono">saopanel-agent --server wss://&lt;面板地址&gt;/agent</code>
          </UiEmpty>
        </template>
        <template #name="{ record }">
          <div>{{ record.name }}</div>
          <div class="hint">{{ record.os }}/{{ record.arch }} · agent {{ record.agent_version }}</div>
        </template>
        <template #status="{ record }">
          <UiTag :color="record.status === 'online' ? 'green' : 'gray'" size="small">
            {{ record.status === 'online' ? '在线' : '离线' }}
          </UiTag>
        </template>
        <template #cpu="{ record }">
          {{ record.snapshot?.cpu.warming_up ? '—' : pct(record.snapshot?.cpu.usage_pct) }}
        </template>
        <template #mem="{ record }">{{ pct(record.snapshot?.mem.used_pct) }}</template>
        <template #uptime="{ record }">{{ uptime(record.snapshot?.uptime_sec) }}</template>
        <template #seen="{ record }">
          <span class="hint">{{ ago(record.last_seen_sec) }}</span>
        </template>
      </UiTable>
    </template>
  </DetailPage>
</template>
