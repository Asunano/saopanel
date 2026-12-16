<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import type { SecurityBaseline } from '../../../api/security'
import {
  EmptyState,
  UiAlert,
  UiCard,
  UiDescriptions,
  UiProgress,
  UiTag,
  statusColor,
  type StatusTone,
} from '../../../components/ui'

const props = withDefaults(
  defineProps<{ baseline: SecurityBaseline; section?: 'all' | 'certs' | 'resources' }>(),
  { section: 'all' },
)

const showCerts = computed(() => props.section !== 'resources')
const showResources = computed(() => props.section !== 'certs')

const diskRows = computed(() => {
  const disk = props.baseline.disk
  if (!disk.available) return []
  return [
    { label: '路径', value: disk.path ?? '—' },
    { label: '总容量', value: bytes(disk.total_bytes) },
    { label: '已使用', value: bytes(disk.used_bytes) },
    { label: '可用', value: bytes(disk.free_bytes) },
  ]
})

function bytes(value: number): string {
  if (!value) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let n = value
  let unit = 0
  while (n >= 1024 && unit < units.length - 1) {
    n /= 1024
    unit += 1
  }
  return `${n.toFixed(unit === 0 ? 0 : 1)} ${units[unit]}`
}

function severityTone(value: string): StatusTone {
  if (value === 'high') return 'danger'
  if (value === 'medium') return 'warning'
  if (value === 'low') return 'info'
  return 'neutral'
}

function formatDate(value?: string): string {
  if (!value) return '无到期时间'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}
</script>

<template>
  <UiCard
    :title="section === 'certs' ? '证书' : section === 'resources' ? '磁盘与资源' : '证书与资源'"
  >
    <div class="asset-stack">
      <section v-if="showCerts">
        <div class="section-head">
          <h3>网站证书</h3>
          <RouterLink class="asset-link" to="/site">管理网站证书</RouterLink>
        </div>
        <UiAlert v-if="!baseline.certificates.available" type="warning">
          {{ baseline.certificates.reason }}
        </UiAlert>
        <EmptyState
          v-else-if="baseline.certificates.items.length === 0"
          title="没有证书记录"
          reason="当前站点没有可读取的 TLS 证书。"
          next="在网站详情中上传或签发证书后，这里会显示到期时间。"
        />
        <div v-else class="cert-list">
          <div v-for="item in baseline.certificates.items" :key="item.site_id" class="cert-row">
            <span class="mono cert-domain">{{ item.domain }}</span>
            <UiTag size="small" :color="statusColor(severityTone(item.severity))">
              {{ `${item.days_left} 天` }}
            </UiTag>
            <span class="hint">{{ formatDate(item.not_after) }}</span>
          </div>
        </div>
      </section>

      <section v-if="showResources">
        <div class="section-head">
          <h3>磁盘水位</h3>
          <UiTag v-if="baseline.disk.available" size="small" :color="statusColor(severityTone(baseline.disk.severity))">
            {{ `${baseline.disk.used_pct.toFixed(1)}%` }}
          </UiTag>
        </div>
        <UiAlert v-if="!baseline.disk.available" type="warning">
          {{ baseline.disk.reason }}
        </UiAlert>
        <template v-else>
          <UiProgress :percent="baseline.disk.used_pct / 100" :show-text="false" />
          <div class="disk-head">
            <strong>{{ baseline.disk.used_pct.toFixed(1) }}%</strong>
            <UiTag size="small" :color="statusColor(severityTone(baseline.disk.severity))">
              {{ baseline.disk.severity }}
            </UiTag>
          </div>
          <UiDescriptions :data="diskRows" :column="{ xs: 1, sm: 1, md: 1, lg: 1, xl: 1, xxl: 1 }" />
        </template>
      </section>
    </div>
  </UiCard>
</template>

<style scoped>
.asset-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-24);
  min-width: 0;
}

.section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.section-head h3 {
  margin: 0;
  font-size: var(--fs-body);
  font-weight: 600;
}

.cert-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.cert-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.cert-row:last-child {
  padding-bottom: 0;
  border-bottom: 0;
}

.cert-domain {
  flex: 1 1 var(--size-240);
  overflow-wrap: anywhere;
}

.disk-head {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin: var(--sp-8) 0;
}

.asset-link {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  text-decoration: none;
}

.asset-link:hover {
  text-decoration: underline;
}

</style>
