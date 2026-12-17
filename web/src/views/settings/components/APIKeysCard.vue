<script setup lang="ts">
// Script credentials. A key's plaintext is shown once; the list is prefix-only,
// so the screen cannot become a place to recover an old secret.
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import {
  createAPIKey,
  listAPIKeys,
  revokeAPIKey,
  type APIKeyInfo,
  type UserRole,
} from '../../../api/users'
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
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
  UiTypedConfirm,
  statusColor,
  toast,
} from '../../../components/ui'
import { useNarrow } from '../../../composables/useNarrow'
import {
  formatTime,
  KEY_COLUMNS,
  messageOf,
  roleLabel,
  roleTone,
  ROLE_OPTIONS,
} from './usersModel'
import { apiKeyCreateRules } from './usersFormRules'

const narrow = useNarrow()
// A phone keeps the identity of the key and the one action that matters; the
// role/scopes/last-used columns move out of the 980px table instead of
// forcing a horizontal scroll.
const MOBILE_COLUMNS = [
  { title: '前缀', dataIndex: 'prefix', slotName: 'prefix' },
  { title: '角色', dataIndex: 'role', slotName: 'role', width: 90 },
  { title: '操作', dataIndex: 'id', slotName: 'actions', width: 80 },
]
const columns = computed(() => (narrow.value ? MOBILE_COLUMNS : KEY_COLUMNS))
const scroll = computed(() => (narrow.value ? { x: '100%' } : { x: 980 }))

const keys = ref<APIKeyInfo[]>([])
const loading = ref(true)
const error = ref('')
const saving = ref(false)

const createOpen = ref(false)
const createFormRef = ref<InstanceType<typeof UiForm> | null>(null)
const form = reactive({
  name: '',
  role: 'viewer' as UserRole,
  destructive: false,
  expires_days: 0,
})
const rules = apiKeyCreateRules()

const tokenOpen = ref(false)
const tokenValue = ref('')
const tokenName = ref('')

const revokeTarget = ref<APIKeyInfo | null>(null)
const revokeOpen = ref(false)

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
  void nextTick(() => createFormRef.value?.clearValidate())
}

function scopes(): string[] {
  return form.destructive && form.role === 'admin' ? ['destructive'] : []
}

async function submitCreate() {
  if (saving.value) return
  if (await createFormRef.value?.validate()) return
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
  <SettingsSection
    title="API 密钥"
    description="脚本使用 Bearer 密钥；明文只在创建时显示一次。"
    :show-footer="false"
  >
    <template #header>
      <UiButton type="primary" @click="openCreate">新建密钥</UiButton>
    </template>

    <SettingsRow label="权限边界" hint="撤销后使用该密钥的脚本会立即收到 401。">
      <code>Authorization: Bearer pk_…</code>
    </SettingsRow>

    <UiAlert v-if="error" type="error" title="密钥列表读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiSkeleton v-else-if="loading" :animation="true" />
    <UiEmpty v-else-if="keys.length === 0" description="还没有 API 密钥" />

    <UiTable
      v-else
      :data="keys"
      :columns="columns"
      :pagination="false"
      :scroll="scroll"
      row-key="id"
    >
      <template #prefix="{ record }">
        <span class="mono">{{ record.prefix }}…</span>
      </template>
      <template #role="{ record }">
        <UiTag size="small" :color="statusColor(roleTone(record.role))">
          {{ roleLabel(record.role) }}
        </UiTag>
      </template>
      <template #scopes="{ record }">
        <UiTag v-if="record.scopes.includes('destructive')" size="small" color="orange">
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
  </SettingsSection>

  <UiModal v-model:visible="createOpen" title="新建 API 密钥" :width="520" :busy="saving">
    <UiForm ref="createFormRef" :model="form" :rules="rules" layout="vertical" @submit.prevent>
      <UiFormItem field="name" label="名称" required>
        <UiInput v-model="form.name" placeholder="例如 ci-deploy" />
      </UiFormItem>
      <UiFormItem field="role" label="角色" required>
        <UiSelect v-model="form.role" :options="ROLE_OPTIONS" aria-label="角色" />
      </UiFormItem>
      <UiFormItem field="expires_days" label="有效期（天）">
        <UiInput v-model.number="form.expires_days" type="number" placeholder="0 表示长期有效" />
      </UiFormItem>
      <UiFormItem v-if="form.role === 'admin'" field="destructive" label="危险操作">
        <div class="switch-row">
          <UiSwitch v-model="form.destructive" aria-label="允许该密钥执行危险操作" />
          <span class="hint">允许该密钥执行 Destructive 工具（删除、恢复等）</span>
        </div>
      </UiFormItem>
    </UiForm>
    <template #footer>
      <div class="modal-actions">
        <UiButton @click="createOpen = false">取消</UiButton>
        <UiButton type="primary" :loading="saving" @click="submitCreate">创建</UiButton>
      </div>
    </template>
  </UiModal>

  <UiModal
    v-model:visible="tokenOpen"
    :title="`密钥已创建：${tokenName}`"
    :width="560"
    :mask-closable="false"
    :esc-to-close="false"
    :closable="false"
  >
    <UiAlert type="warning" title="只显示一次">
      关闭此窗口后无法再次查看。请立即复制并保存在安全位置。
    </UiAlert>
    <UiInput :model-value="tokenValue" readonly class="token-input" aria-label="API 密钥明文" />
    <template #footer>
      <div class="modal-actions">
        <UiButton @click="copyToken">复制</UiButton>
        <UiButton type="primary" @click="tokenOpen = false">我已保存</UiButton>
      </div>
    </template>
  </UiModal>

  <UiTypedConfirm
    v-model:visible="revokeOpen"
    title="撤销 API 密钥"
    :expected="revokeTarget?.name ?? ''"
    :description="`确认撤销 ${revokeTarget?.name ?? ''}？使用该密钥的脚本会立即收到 401，且无法恢复。`"
    confirm-label="撤销"
    danger
    :busy="saving"
    @confirm="confirmRevoke"
  />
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
}

</style>
