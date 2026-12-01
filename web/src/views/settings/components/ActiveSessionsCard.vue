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
  UiAlert,
  UiButton,
  UiEmpty,
  UiModal,
  UiSkeleton,
  UiTag,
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

function closeConfirm() {
  if (busyId.value) return
  confirmVisible.value = false
  target.value = null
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
  <section class="section">
    <div class="section-head">
      <div>
        <h2 class="section-title">活跃会话</h2>
        <p class="hint">这里列出已登录的浏览器。踢下线会让对应 cookie 立即失效。</p>
      </div>
      <UiButton :loading="loading" @click="load">刷新</UiButton>
    </div>

    <UiAlert v-if="error" type="error" title="读取会话失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <UiEmpty v-else-if="!sessions.length" description="没有活跃会话" />

    <ul v-else class="list">
      <li v-for="s in sessions" :key="s.id" class="session">
        <div class="session-main">
          <div class="session-title">
            <span class="ip">{{ s.ip || '未知地址' }}</span>
            <UiTag :color="s.current ? 'green' : 'gray'">
              {{ s.current ? '当前会话' : '其他设备' }}
            </UiTag>
            <UiTag v-if="s.restricted" color="orange">受限</UiTag>
          </div>
          <div class="ua" :title="s.user_agent">{{ uaLabel(s.user_agent) }}</div>
          <div class="meta">
            最后活动 {{ formatTime(s.last_seen) }} · 到期 {{ formatTime(s.expires_at) }}
          </div>
        </div>
        <UiButton
          size="small"
          status="danger"
          :disabled="s.current"
          :loading="busyId === s.id"
          @click="askRevoke(s)"
        >
          {{ s.current ? '当前会话' : '踢下线' }}
        </UiButton>
      </li>
    </ul>

    <UiModal
      :visible="confirmVisible"
      title="踢下线"
      :width="440"
      :footer="false"
      @cancel="closeConfirm"
    >
      <p class="hint">
        确认让 <strong>{{ target?.ip || '未知地址' }}</strong> 上的会话立即失效？
        该设备需要重新登录。
      </p>
      <div class="actions">
        <UiButton :disabled="!!busyId" @click="closeConfirm">取消</UiButton>
        <UiButton status="danger" :loading="!!busyId" @click="confirmRevoke">
          确认踢下线
        </UiButton>
      </div>
    </UiModal>
  </section>
</template>

<style scoped>
.section {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-2);
}

.section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.section-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.session {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-12);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-1);
}

.session-main {
  display: flex;
  min-width: 220px;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
}

.session-title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.ip {
  font-weight: 600;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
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

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
