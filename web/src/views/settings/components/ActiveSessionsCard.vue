<script setup lang="ts">
// Devices with a live panel cookie. The server returns only an opaque public
// id; revoking is a DELETE on that id, never on anything cookie-derived.

import { onMounted, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  listAuthSessions,
  revokeAuthSession,
  type AuthSession,
} from '../../../api/sessions'
import {
  EmptyState,
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
  UiSkeleton,
  UiTag,
  UiTypedConfirm,
  statusColor,
  toast,
} from '../../../components/ui'

const sessions = ref<AuthSession[]>([])
const loading = ref(true)
const error = ref('')
const busyId = ref('')
const target = ref<AuthSession | null>(null)
const confirmVisible = ref(false)

async function load() {
  loading.value = true
  try {
    const res = await listAuthSessions()
    sessions.value = res.sessions
    error.value = ''
  } catch (e) {
    sessions.value = []
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

function askRevoke(s: AuthSession) {
  if (s.current) return
  target.value = s
  confirmVisible.value = true
}

async function confirmRevoke() {
  const s = target.value
  if (!s || busyId.value) return
  busyId.value = s.id
  try {
    await revokeAuthSession(s.id)
    toast.success('该会话已下线')
    confirmVisible.value = false
    target.value = null
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    busyId.value = ''
  }
}

function formatTime(ts: number): string {
  if (!ts) return '—'
  return new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false })
}

function uaLabel(ua: string): string {
  return ua || '未知客户端'
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 401) return '登录已失效，请重新登录'
  if (e instanceof ApiError && e.status === 409) return '不能在这里踢掉当前会话'
  if (e instanceof ApiError && e.status === 404) return '该会话已不存在'
  return e instanceof Error ? e.message : '请求失败'
}

onMounted(load)
</script>

<template>
  <div class="session-stack">
    <SettingsSection
      title="活跃会话"
      description="已登录的浏览器会话；踢下线后该设备需重新登录。"
      :show-footer="false"
    >
      <template #header>
        <UiButton :loading="loading" @click="load">刷新</UiButton>
      </template>

      <UiAlert v-if="error" type="error" title="读取会话失败">
        {{ error }}
        <template #action>
          <UiButton size="small" @click="load">重试</UiButton>
        </template>
      </UiAlert>

      <UiSkeleton v-else-if="loading" :animation="true" />

      <EmptyState
        v-else-if="!sessions.length"
        title="没有活跃会话"
        reason="当前没有其他浏览器持有有效登录。"
        next="登录过的设备会在这里显示，可逐个下线。"
      />

      <template v-else>
        <SettingsRow
          v-for="s in sessions"
          :key="s.id"
          :label="s.ip || '未知地址'"
        >
          <div class="session-main">
            <div class="ua" :title="s.user_agent">{{ uaLabel(s.user_agent) }}</div>
            <div class="meta">
              最后活动 {{ formatTime(s.last_seen) }} · 到期 {{ formatTime(s.expires_at) }}
            </div>
          </div>
          <template #status>
            <UiTag size="small" :color="statusColor(s.current ? 'success' : 'neutral')">
              {{ s.current ? '当前会话' : '其他设备' }}
            </UiTag>
            <UiTag v-if="s.restricted" size="small" color="orange">受限</UiTag>
          </template>
          <template #hint>
            <UiButton
              size="small"
              :status="s.current ? 'normal' : 'danger'"
              :disabled="s.current"
              :loading="busyId === s.id"
              @click="askRevoke(s)"
            >
              {{ s.current ? '当前设备' : '踢下线' }}
            </UiButton>
          </template>
        </SettingsRow>
      </template>
    </SettingsSection>

    <UiTypedConfirm
      v-model:visible="confirmVisible"
      title="踢下线"
      expected="踢下线"
      :description="`确认让 ${target?.ip || '未知地址'} 上的会话立即失效？该设备需要重新登录。`"
      confirm-label="确认踢下线"
      danger
      :busy="!!busyId"
      @confirm="confirmRevoke"
    />
  </div>
</template>

<style scoped>
.session-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}

.session-main {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.ua {
  overflow: hidden;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
