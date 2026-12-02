<script setup lang="ts">
// Account security has one write surface: Settings → 账户安全. This tab keeps
// a read-only summary so an operator can see the state without a second copy
// of the 2FA ceremony or the revoke buttons.
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import type { SecurityBaseline } from '../../../api/security'
import { listAuthSessions, type AuthSession } from '../../../api/sessions'
import {
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  reportError,
  type StatusTone,
} from '../../../components/ui'

const props = defineProps<{ baseline: SecurityBaseline }>()
const router = useRouter()
const sessions = ref<AuthSession[]>([])
const loading = ref(true)
const error = ref('')

const twoFactor = computed(() => props.baseline.two_factor)
const twoFactorTone = computed<StatusTone>(() => {
  if (twoFactor.value.enabled) return 'success'
  return twoFactor.value.available ? 'warning' : 'neutral'
})
const twoFactorText = computed(() => {
  if (twoFactor.value.enabled) return '已启用'
  if (twoFactor.value.state === 'not_enabled') return '尚未实现'
  return twoFactor.value.available ? '未启用' : '不可用'
})
const current = computed(() => sessions.value.find((item) => item.current) ?? null)
const others = computed(() => sessions.value.filter((item) => !item.current).length)

async function load() {
  loading.value = true
  try {
    sessions.value = (await listAuthSessions()).sessions
    error.value = ''
  } catch (e) {
    sessions.value = []
    error.value = reportError(e, '读取登录会话失败')
  } finally {
    loading.value = false
  }
}

function formatTime(ts: number): string {
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
}

function openAccount() {
  void router.push({ path: '/settings', query: { tab: 'account' } })
}

onMounted(load)
</script>

<template>
  <div class="session-stack">
    <UiCard :bordered="false" title="两步验证">
      <div class="summary">
        <StatusTag :tone="twoFactorTone" :text="twoFactorText" dot />
        <span class="hint">{{ twoFactor.users_enabled }} 个用户已开启</span>
      </div>
      <p class="hint">
        {{ twoFactor.reason || '登录表没有可识别的两步验证开关。' }}
      </p>
      <UiAlert type="info" title="在账户安全中修改">
        2FA 的启用、恢复码与会话下线都在设置页完成，这里只显示当前状态。
        <template #action>
          <UiButton type="primary" size="small" @click="openAccount">打开账户安全</UiButton>
        </template>
      </UiAlert>
    </UiCard>

    <UiCard :bordered="false" title="登录会话">
      <template #extra>
        <StatusTag
          v-if="current"
          tone="success"
          :text="others ? `当前设备 + ${others} 个其他会话` : '仅当前设备'"
        />
      </template>
      <UiAlert v-if="error" type="error" title="会话读取失败">
        {{ error }}
        <template #action>
          <UiButton size="small" @click="load">重试</UiButton>
        </template>
      </UiAlert>
      <UiSkeleton v-if="loading && sessions.length === 0" :animation="true" />
      <EmptyState
        v-else-if="sessions.length === 0 && !error"
        title="没有可显示的登录会话"
        reason="服务端没有返回当前账号的有效会话。"
        next="如果刚登录过，请刷新页面；否则请重新登录。"
        cta="重新读取"
        @action="load"
      />
      <div v-else-if="sessions.length" class="session-list">
        <article v-for="item in sessions" :key="item.id" class="session-row">
          <div class="session-main">
            <div class="session-head">
              <strong>{{ item.user_agent || '未知客户端' }}</strong>
              <StatusTag v-if="item.current" tone="success" text="当前设备" />
              <StatusTag v-if="item.restricted" tone="warning" text="受限会话" />
            </div>
            <span class="hint mono">{{ item.ip || '—' }}</span>
          </div>
          <div class="session-times">
            <span class="hint">最近活动 {{ formatTime(item.last_seen) }}</span>
            <span class="hint">到期 {{ formatTime(item.expires_at) }}</span>
          </div>
        </article>
      </div>
    </UiCard>
  </div>
</template>

<style scoped>
.session-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}

.session-stack > :last-child {
  flex: 1 1 auto;
}

.summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.session-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.session-row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-16);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.session-main {
  display: flex;
  flex: 1 1 var(--size-320);
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.session-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.session-times {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  text-align: right;
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .session-times {
    text-align: left;
  }
}
</style>
