<script setup lang="ts">
// Script credentials. A key's plaintext is shown once; the list is prefix-only,
// so the screen cannot become a place to recover an old secret.
import { onMounted, reactive, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  createAPIKey,
  listAPIKeys,
  revokeAPIKey,
  type APIKeyInfo,
  type UserRole,
} from '../../../api/users'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTable,
  UiTag,
  toast,
} from '../../../components/ui'
import {
  formatTime,
  KEY_COLUMNS,
  roleColor,
  roleLabel,
  ROLE_OPTIONS,
} from './usersModel'

const keys = ref<APIKeyInfo[]>([])
const loading = ref(true)
const error = ref('')
const saving = ref(false)

const createOpen = ref(false)
const form = reactive({
  name: '',
  role: 'viewer' as UserRole,
  destructive: false,
  expires_days: 0,
})

const tokenOpen = ref(false)
const tokenValue = ref('')
const tokenName = ref('')

const revokeTarget = ref<APIKeyInfo | null>(null)
const revokeOpen = ref(false)

function messageOf(e: unknown): string {
  if (e instanceof ApiError) return e.message
  return e instanceof Error ? e.message : '请求失败'
}

async function load() {
  loading.value = true
  try {
    keys.value = await listAPIKeys()
    error.value = ''
  } catch (e) {
    keys.value = []
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.name = ''
  form.role = 'viewer'
  form.destructive = false
  form.expires_days = 0
  createOpen.value = true
}

function scopes(): string[] {
  return form.destructive && form.role === 'admin' ? ['destructive'] : []
}

async function submitCreate() {
  if (saving.value) return
  saving.value = true
  try {
    const days = Number(form.expires_days)
    const expires = days > 0 ? Math.floor(Date.now() / 1000) + days * 86400 : 0
    const res = await createAPIKey({
      name: form.name,
      role: form.role,
      scopes: scopes(),
      expires_at: expires,
    })
    tokenValue.value = res.token
    tokenName.value = res.key.name
    tokenOpen.value = true
    createOpen.value = false
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    saving.value = false
  }
}

async function copyToken() {
  try {
    await navigator.clipboard.writeText(tokenValue.value)
    toast.success('已复制，请立即保存')
  } catch {
    toast.error('浏览器不允许访问剪贴板，请手动复制')
  }
}

function askRevoke(key: APIKeyInfo) {
  revokeTarget.value = key
  revokeOpen.value = true
}

async function confirmRevoke() {
  const key = revokeTarget.value
  if (!key || saving.value) return
  saving.value = true
  try {
    await revokeAPIKey(key.id)
    toast.success('密钥已撤销')
    revokeOpen.value = false
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    saving.value = false
  }
}

function expiryLabel(ts: number): string {
  return ts ? formatTime(ts) : '长期有效'
}

onMounted(load)
</script>

<template>
  <UiCard :bordered="false" title="API 密钥">
    <template #extra>
      <UiButton type="primary" @click="openCreate">新建密钥</UiButton>
    </template>

    <p class="hint">
      脚本使用 <code>Authorization: Bearer pk_…</code> 调用 API。密钥只在创建时显示一次；
      管理员密钥默认也不能执行危险操作，必须显式勾选。
    </p>
    <UiAlert v-if="error" type="error" title="密钥列表读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiSkeleton v-else-if="loading" :animation="true" />
    <UiEmpty v-else-if="keys.length === 0" description="还没有 API 密钥" />

    <div v-else class="table-wrap">
      <UiTable
        :data="keys"
        :columns="KEY_COLUMNS"
        :pagination="false"
        :scroll="{ x: 980 }"
        row-key="id"
      >
        <template #prefix="{ record }">
          <span class="mono">{{ record.prefix }}…</span>
        </template>
        <template #role="{ record }">
          <UiTag :color="roleColor(record.role)" size="small">{{ roleLabel(record.role) }}</UiTag>
        </template>
        <template #scopes="{ record }">
          <UiTag v-if="record.scopes.includes('destructive')" color="orange" size="small">
            可执行危险操作
          </UiTag>
          <span v-else class="hint">无</span>
        </template>
        <template #used="{ record }">
          <span class="hint">{{ formatTime(record.last_used_at) }}</span>
        </template>
        <template #expires="{ record }">
          <span class="hint">{{ expiryLabel(record.expires_at) }}</span>
        </template>
        <template #actions="{ record }">
          <UiButton size="small" status="danger" @click="askRevoke(record)">撤销</UiButton>
        </template>
      </UiTable>
    </div>
  </UiCard>

  <UiModal v-model:visible="createOpen" title="新建 API 密钥" :footer="false" :width="520">
    <UiForm layout="vertical">
      <UiFormItem label="名称" required>
        <UiInput v-model="form.name" placeholder="例如 ci-deploy" />
      </UiFormItem>
      <UiFormItem label="角色" required>
        <UiSelect v-model="form.role" :options="ROLE_OPTIONS" />
      </UiFormItem>
      <UiFormItem label="有效期（天）">
        <UiInput v-model.number="form.expires_days" type="number" placeholder="0 表示长期有效" />
      </UiFormItem>
      <UiFormItem v-if="form.role === 'admin'" label="危险操作">
        <div class="switch-row">
          <UiSwitch v-model="form.destructive" />
          <span class="hint">允许该密钥执行 Destructive 工具（删除、恢复等）</span>
        </div>
      </UiFormItem>
    </UiForm>
    <div class="modal-actions">
      <UiButton @click="createOpen = false">取消</UiButton>
      <UiButton type="primary" :loading="saving" @click="submitCreate">创建</UiButton>
    </div>
  </UiModal>

  <UiModal
    v-model:visible="tokenOpen"
    :title="`密钥已创建：${tokenName}`"
    :footer="false"
    :width="560"
    :mask-closable="false"
  >
    <UiAlert type="warning" title="只显示一次">
      关闭此窗口后无法再次查看。请立即复制并保存在安全位置。
    </UiAlert>
    <UiInput :model-value="tokenValue" readonly class="token-input" />
    <div class="modal-actions">
      <UiButton @click="copyToken">复制</UiButton>
      <UiButton type="primary" @click="tokenOpen = false">我已保存</UiButton>
    </div>
  </UiModal>

  <UiModal v-model:visible="revokeOpen" title="撤销 API 密钥" :footer="false" :width="460">
    <p>确认撤销 <strong>{{ revokeTarget?.name }}</strong>？使用该密钥的脚本会立即收到 401。</p>
    <div class="modal-actions">
      <UiButton @click="revokeOpen = false">取消</UiButton>
      <UiButton status="danger" :loading="saving" @click="confirmRevoke">撤销</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.hint {
  margin: 0 0 var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.switch-row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.token-input {
  margin-top: var(--sp-8);
}

.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.table-wrap {
  overflow-x: auto;
}

.mono {
  font-family: var(--font-mono, monospace);
}
</style>
