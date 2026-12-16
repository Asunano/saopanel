<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { SettingsSection, UiSkeleton, UiTag, statusColor } from '../../../components/ui'
import { queryAudit, type AuditRow } from '../../../api/logs'
import type { Health } from '../../../api'
import { session } from '../../../state'
import type { SettingsTab } from '../useSettingsTabs'

const props = defineProps<{
  health: Health | null
  loading: boolean
  activeTab: string
  tabs: SettingsTab[]
}>()

const emit = defineEmits<{ select: [key: string] }>()
const recent = ref<AuditRow[]>([])
const auditLoading = ref(true)
const auditError = ref('')
const SHORTCUT_KEYS = ['account', 'access', 'users', 'backup', 'update', 'ai']
const shortcuts = computed(() =>
  props.tabs.filter((tab) => SHORTCUT_KEYS.includes(tab.key)),
)

const EVENT_LABELS: Record<string, string> = {
  'auth.login_success': '登录成功',
  'auth.login_failed': '登录失败',
  'auth.logout': '退出登录',
  'settings.panel.updated': '面板设置已更新',
  'settings.update.updated': '更新通道已更新',
  'settings.backup_remote.updated': '云备份设置已更新',
  'database.server_auto_register_skipped': '数据库实例自动注册已跳过',
}

const healthTone = computed(() => {
  if (!props.health) return 'neutral' as const
  return props.health.ok && props.health.db === 'ok' ? ('success' as const) : ('danger' as const)
})

const healthText = computed(() => {
  if (!props.health) return props.loading ? '读取中' : '不可用'
  return props.health.ok && props.health.db === 'ok' ? '运行正常' : '需要检查'
})

const tlsText = computed(() => {
  const tls = props.health?.panel_tls
  if (!tls) return '未知'
  if (tls.running) return '已启用'
  return tls.enabled ? '启动失败' : '未启用'
})

const uptime = computed(() => {
  const ms = props.health?.uptime_ms
  if (!ms || ms < 0) return '—'
  const minutes = Math.floor(ms / 60000)
  if (minutes < 60) return `${minutes} 分钟`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours} 小时`
  return `${Math.floor(hours / 24)} 天 ${hours % 24} 小时`
})

const roleText = computed(() => {
  switch (session.user?.role) {
    case 'admin':
      return '管理员'
    case 'operator':
      return '运维'
    case 'viewer':
      return '只读'
    default:
      return session.user?.role || '未知'
  }
})

function relativeTime(value: string): string {
  const at = new Date(value).getTime()
  if (!Number.isFinite(at)) return value || '—'
  const diff = Math.max(0, Date.now() - at)
  const minute = 60_000
  if (diff < minute) return '刚刚'
  if (diff < 60 * minute) return `${Math.floor(diff / minute)} 分钟前`
  const hour = 60 * minute
  if (diff < 24 * hour) return `${Math.floor(diff / hour)} 小时前`
  return new Date(at).toLocaleDateString('zh-CN', { month: 'numeric', day: 'numeric' })
}

function eventLabel(event: string): string {
  return EVENT_LABELS[event] || event
}

onMounted(async () => {
  if (session.user?.role !== 'admin') {
    auditError.value = '仅管理员可查看审计日志'
    auditLoading.value = false
    return
  }
  try {
    const page = await queryAudit({ page: 1, size: 4 })
    recent.value = page.items
  } catch (e) {
    auditError.value = e instanceof Error ? e.message : '审计日志不可用'
  } finally {
    auditLoading.value = false
  }
})
</script>

<template>
  <aside class="settings-aside" aria-label="设置摘要">
    <!-- Each block is a settings section, so the aside shares the page's own
         surface and heading instead of drawing a second kind of card. -->
    <SettingsSection title="面板状态" :show-footer="false">
      <template #header>
        <UiTag size="small" :color="statusColor(healthTone)">{{ healthText }}</UiTag>
      </template>
      <div class="aside-body">
        <dl class="facts">
          <div class="fact">
            <dt>版本</dt>
            <dd class="mono">{{ health?.version || (loading ? '读取中' : '不可用') }}</dd>
          </div>
          <div class="fact">
            <dt>数据库</dt>
            <dd>{{ health?.db || (loading ? '读取中' : '不可用') }}</dd>
          </div>
          <div class="fact">
            <dt>面板 HTTPS</dt>
            <dd>{{ tlsText }}</dd>
          </div>
          <div class="fact">
            <dt>已运行</dt>
            <dd>{{ uptime }}</dd>
          </div>
          <div class="fact">
            <dt>当前账号</dt>
            <dd>{{ session.user?.username || '—' }} · {{ roleText }}</dd>
          </div>
        </dl>
        <p class="aside-note">端口、TLS、白名单和 Docker 变更保存后需要重启面板。</p>
      </div>
    </SettingsSection>

    <SettingsSection title="快速入口" :show-footer="false">
      <div class="aside-body">
        <nav class="quick-links" aria-label="设置快速入口">
          <button
            v-for="tab in shortcuts"
            :key="tab.key"
            type="button"
            class="quick-link"
            :class="{ 'is-active': tab.key === activeTab }"
            :aria-current="tab.key === activeTab ? 'page' : undefined"
            @click="emit('select', tab.key)"
          >
            <span class="quick-title">{{ tab.title }}</span>
            <span v-if="tab.description" class="quick-desc">{{ tab.description }}</span>
          </button>
        </nav>
      </div>
    </SettingsSection>

    <SettingsSection title="最近操作" :show-footer="false">
      <template #header>
        <RouterLink
          v-if="session.user?.role === 'admin'"
          class="aside-link"
          to="/logs?tab=audit"
        >
          查看审计
        </RouterLink>
      </template>
      <div class="aside-body">
        <!-- A bare "正在读取…" named nothing: the placeholder is the audit list's own shape. -->
        <UiSkeleton v-if="auditLoading" :animation="true" :rows="2" />
        <p v-else-if="auditError" class="aside-note">{{ auditError }}</p>
        <p v-else-if="!recent.length" class="aside-note">还没有可显示的审计记录。</p>
        <ul v-else class="recent-list">
          <li v-for="row in recent" :key="row.id" class="recent-item">
            <span class="recent-event" :title="row.event">{{ eventLabel(row.event) }}</span>
            <span class="recent-meta">
              {{ row.actor || '系统' }} · {{ relativeTime(row.ts) }}
            </span>
          </li>
        </ul>
      </div>
    </SettingsSection>
  </aside>
</template>

<style scoped>
.settings-aside {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-16);
}

/* The section head owns the title and padding; the body only needs the same
   vertical rhythm the settings rows carry. */
.aside-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-12) 0;
}

.facts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
}

.fact {
  display: flex;
  min-width: 0;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
}

.fact dt {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.fact dd {
  min-width: 0;
  margin: 0;
  overflow: hidden;
  color: var(--color-text-1);
  font-size: var(--fs-hint);
  text-align: right;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.aside-note {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.quick-links {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.quick-link {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  width: 100%;
  padding: var(--sp-8);
  border: 1px solid transparent;
  border-radius: var(--border-radius-medium);
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.quick-link:hover,
.quick-link.is-active {
  border-color: var(--color-border-2);
  background: var(--color-fill-1);
}

.quick-link.is-active .quick-title {
  color: rgb(var(--primary-6));
}

.quick-title {
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 500;
}

.quick-desc {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.4;
}

.aside-link {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  text-decoration: none;
}

.aside-link:hover {
  text-decoration: underline;
}

.recent-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.recent-item {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.recent-item:last-child {
  padding-bottom: 0;
  border-bottom: 0;
}

.recent-event {
  overflow: hidden;
  color: var(--color-text-1);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.recent-meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-height: 820px) {
  .aside-body {
    gap: var(--sp-8);
    padding: var(--sp-8) 0;
  }

  .quick-link {
    padding: var(--sp-4) var(--sp-8);
  }

  .quick-desc {
    display: none;
  }

  .recent-list {
    gap: var(--sp-4);
  }

  .recent-item {
    padding-bottom: var(--sp-4);
  }
}
</style>
