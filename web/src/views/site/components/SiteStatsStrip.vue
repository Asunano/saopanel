<script setup lang="ts">
// The list's own aggregates. Everything here is derived from the same
// /api/site/sites response the table renders: no second endpoint and no field
// the site model does not already carry.
import { computed } from 'vue'
import type { Site, SiteExtra } from '../../../api/site'
import { UiCard } from '../../../components/ui'

const props = withDefaults(
  defineProps<{ sites: Site[]; extras?: Record<string, SiteExtra> }>(),
  { extras: () => ({}) },
)

const DAY_MS = 86_400_000

const total = computed(() => props.sites.length)
const running = computed(
  () => props.sites.filter((site) => site.nginx_state === 'managed').length,
)

const certs = computed(() => {
  let has = 0
  let none = 0
  let expiring = 0
  let unknown = 0
  const now = Date.now()
  for (const site of props.sites) {
    const extra = props.extras[site.id]
    if (!extra) {
      unknown += 1
      continue
    }
    if (!extra.cert_not_after) {
      none += 1
      continue
    }
    has += 1
    if (extra.cert_not_after * 1000 - now <= 30 * DAY_MS) expiring += 1
  }
  return { has, none, expiring, unknown }
})

const backups = computed(() => {
  let count = 0
  let unknown = 0
  for (const site of props.sites) {
    const value = props.extras[site.id]?.backup_count
    if (typeof value === 'number') count += value
    else unknown += 1
  }
  return { count, unknown }
})

const certHint = computed(() => {
  if (certs.value.unknown) return `另有 ${certs.value.unknown} 个站点状态未知`
  if (certs.value.expiring) return `${certs.value.expiring} 个将在 30 天内到期`
  return '30 天内无到期证书'
})
const backupHint = computed(() =>
  backups.value.unknown ? `另有 ${backups.value.unknown} 个站点备份数未知` : '列表内站点备份合计',
)
</script>

<template>
  <UiCard class="site-stats" :bordered="false">
    <dl class="stat-grid">
      <div class="stat">
        <dt>站点总数</dt>
        <dd>{{ total }}</dd>
        <span class="hint">当前列表中的站点</span>
      </div>
      <div class="stat">
        <dt>运行中</dt>
        <dd>{{ running }}</dd>
        <span class="hint">nginx 已加载配置</span>
      </div>
      <div class="stat">
        <dt>有证书</dt>
        <dd>{{ certs.has }}</dd>
        <span class="hint">已配置证书</span>
      </div>
      <div class="stat">
        <dt>无证书</dt>
        <dd>{{ certs.none }}</dd>
        <span class="hint">未配置证书</span>
      </div>
      <div class="stat" :class="{ 'is-warning': certs.expiring }">
        <dt>即将到期</dt>
        <dd>{{ certs.expiring }}</dd>
        <span class="hint" :title="certHint">30 天内到期</span>
      </div>
      <div class="stat">
        <dt>备份总数</dt>
        <dd>{{ backups.count }}</dd>
        <span class="hint" :title="backupHint">站点备份合计</span>
      </div>
    </dl>
  </UiCard>
</template>

<style scoped>
.site-stats {
  min-width: 0;
}

.stat-grid {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  gap: var(--sp-12);
  margin: 0;
}

.stat {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding-left: var(--sp-12);
  border-left: 2px solid var(--color-border-2);
}

.stat:first-child {
  padding-left: 0;
  border-left: 0;
}

.stat dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.stat dd {
  margin: 0;
  font-size: var(--fs-hero);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  line-height: 1.2;
}

.stat.is-warning dd {
  color: rgb(var(--warning-6));
}

.hint {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 1080px) {
  .stat-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .stat:nth-child(4) {
    padding-left: 0;
    border-left: 0;
  }
}

@media (max-width: 720px) {
  .stat-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .stat:nth-child(odd) {
    padding-left: 0;
    border-left: 0;
  }
}
</style>
