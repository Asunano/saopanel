<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import type { SecurityBaseline } from '../../../api/security'
import { UiAlert, UiCard, UiDescriptions, UiProgress, UiTag } from '../../../components/ui'

const props = defineProps<{ baseline: SecurityBaseline }>()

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

function severityColour(value: string): string {
  if (value === 'high') return 'red'
  if (value === 'medium') return 'orange'
  if (value === 'low') return 'blue'
  return 'gray'
}

function twoFactorText(value: string): string {
  if (value === 'enabled') return '已启用'
  if (value === 'disabled') return '未启用'
  if (value === 'not_enabled') return '尚未实现'
  return '未知'
}

function formatDate(value?: string): string {
  if (!value) return '无到期时间'
  const date = new Date(value)
  return Number.isNaN(date.getTime())
    ? value
    : date.toLocaleString('zh-CN', { hour12: false })
}
</script>

<template>
  <UiCard :bordered="false" title="证书与资源">
    <div class="asset-grid">
      <section>
        <h3>证书</h3>
        <UiAlert v-if="!baseline.certificates.available" type="warning">
          {{ baseline.certificates.reason }}
        </UiAlert>
        <div v-else-if="baseline.certificates.items.length === 0" class="hint">没有证书记录</div>
        <div v-else class="cert-list">
          <div v-for="item in baseline.certificates.items" :key="item.site_id" class="cert-row">
            <span class="mono">{{ item.domain }}</span>
            <UiTag size="small" :color="severityColour(item.severity)">
              {{ item.days_left }} 天
            </UiTag>
            <span class="hint">{{ formatDate(item.not_after) }}</span>
          </div>
        </div>
        <RouterLink class="asset-link" to="/site">管理网站证书</RouterLink>
      </section>

      <section>
        <h3>磁盘水位</h3>
        <UiAlert v-if="!baseline.disk.available" type="warning">
          {{ baseline.disk.reason }}
        </UiAlert>
        <template v-else>
          <UiProgress :percent="baseline.disk.used_pct / 100" :show-text="false" />
          <div class="disk-head">
            <strong>{{ baseline.disk.used_pct.toFixed(1) }}%</strong>
            <UiTag size="small" :color="severityColour(baseline.disk.severity)">
              {{ baseline.disk.severity }}
            </UiTag>
          </div>
          <UiDescriptions :data="diskRows" :column="{ xs: 1, sm: 1, md: 1, lg: 1, xl: 1, xxl: 1 }" />
        </template>
      </section>

      <section>
        <h3>两步验证</h3>
        <UiTag size="large" :color="baseline.two_factor.enabled ? 'green' : 'gray'">
          {{ twoFactorText(baseline.two_factor.state) }}
        </UiTag>
        <p class="hint">{{ baseline.two_factor.reason || '登录表没有可识别的两步验证开关。' }}</p>
        <p class="hint mono">用户 {{ baseline.two_factor.users_enabled }} 个已开启</p>
        <RouterLink class="asset-link" to="/settings?tab=account">打开账户安全</RouterLink>
      </section>
    </div>
  </UiCard>
</template>

<style scoped>
.asset-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: var(--sp-16);
}

.asset-grid h3 {
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-body);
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
}

.disk-head {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin: var(--sp-8) 0;
}

.asset-link {
  display: inline-flex;
  margin-top: var(--sp-12);
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  text-decoration: none;
}

.asset-link:hover {
  text-decoration: underline;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
