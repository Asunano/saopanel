<script setup lang="ts">
// Account list and CRUD. The last-admin rule is enforced by the server; the
// UI mirrors it so a click that cannot succeed is disabled and explained.
import { computed, onMounted, reactive, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  createUser,
  deleteUser,
  listUsers,
  resetUserPassword,
  updateUser,
  type AdminUser,
  type UserRole,
} from '../../../api/users'
import {
  SettingsRow,
  SettingsSection,
  StatusTag,
  UiAlert,
  UiButton,
  UiEmpty,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  UiSelect,
  UiSkeleton,
  UiTable,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'
import {
  formatTime,
  roleLabel,
  roleTone,
  ROLE_OPTIONS,
  USER_COLUMNS,
} from './usersModel'

const users = ref<AdminUser[]>([])
const loading = ref(true)
const error = ref('')
const saving = ref(false)

const createOpen = ref(false)
const createForm = reactive({ username: '', password: '', role: 'viewer' as UserRole })

const editTarget = ref<AdminUser | null>(null)
const editRole = ref<UserRole>('viewer')
const editOpen = ref(false)

const pwdTarget = ref<AdminUser | null>(null)
const pwdValue = ref('')
const pwdOpen = ref(false)

const deleteTarget = ref<AdminUser | null>(null)
const deleteOpen = ref(false)

const adminCount = computed(
  () => users.value.filter((u) => u.role === 'admin' && !u.disabled).length,
)

function isLastAdmin(u: AdminUser): boolean {
  return u.role === 'admin' && !u.disabled && adminCount.value <= 1
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError) return e.message
  return e instanceof Error ? e.message : '请求失败'
}

async function load() {
  loading.value = true
  try {
    users.value = await listUsers()
    error.value = ''
  } catch (e) {
    users.value = []
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  createForm.username = ''
  createForm.password = ''
  createForm.role = 'viewer'
  createOpen.value = true
}

async function submitCreate() {
  if (saving.value) return
  saving.value = true
  try {
    await createUser({ ...createForm })
    toast.success('用户已创建')
    createOpen.value = false
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    saving.value = false
  }
}

function openEdit(u: AdminUser) {
  editTarget.value = u
  editRole.value = u.role
  editOpen.value = true
}

async function saveRole() {
  const u = editTarget.value
  if (!u || saving.value) return
  if (isLastAdmin(u) && editRole.value !== 'admin') {
    toast.error('至少保留一个启用的管理员')
    return
  }
  saving.value = true
  try {
    await updateUser(u.id, { role: editRole.value })
    toast.success('角色已更新')
    editOpen.value = false
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    saving.value = false
  }
}

async function toggleDisabled(u: AdminUser) {
  if (isLastAdmin(u) && !u.disabled) {
    toast.error('不能禁用最后一个管理员')
    return
  }
  try {
    await updateUser(u.id, { disabled: !u.disabled })
    toast.success(u.disabled ? '用户已启用' : '用户已禁用')
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  }
}

function openPassword(u: AdminUser) {
  pwdTarget.value = u
  pwdValue.value = ''
  pwdOpen.value = true
}

async function savePassword() {
  const u = pwdTarget.value
  if (!u || saving.value) return
  saving.value = true
  try {
    await resetUserPassword(u.id, pwdValue.value)
    toast.success('密码已重置，该用户已有会话已下线')
    pwdOpen.value = false
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    saving.value = false
  }
}

function askDelete(u: AdminUser) {
  if (u.self) return
  deleteTarget.value = u
  deleteOpen.value = true
}

async function confirmDelete() {
  const u = deleteTarget.value
  if (!u || saving.value) return
  saving.value = true
  try {
    await deleteUser(u.id)
    toast.success('用户已删除')
    deleteOpen.value = false
    await load()
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <SettingsSection
    title="面板用户"
    description="管理员拥有全部权限；运维可读和普通写，但不能执行危险操作；只读不能修改任何内容。"
    :show-footer="false"
  >
    <template #header>
      <UiButton type="primary" @click="openCreate">新建用户</UiButton>
    </template>

    <SettingsRow
      label="角色规则"
      hint="至少保留一个启用的管理员；删除用户后其会话立即失效。"
    >
      <span>管理员全权，运维可写但禁危险操作，只读不能修改。</span>
    </SettingsRow>

    <UiAlert v-if="error" type="error" title="用户列表读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiSkeleton v-else-if="loading" :animation="true" />
    <UiEmpty v-else-if="users.length === 0" description="没有用户" />

    <div v-else class="table-wrap">
      <UiTable
        :data="users"
        :columns="USER_COLUMNS"
        :pagination="false"
        :scroll="{ x: 900 }"
        row-key="id"
      >
        <template #username="{ record }">
          <span class="mono">{{ record.username }}</span>
          <UiTag v-if="record.self" size="small" class="self-tag">当前</UiTag>
        </template>
        <template #role="{ record }">
          <StatusTag :tone="roleTone(record.role)" :text="roleLabel(record.role)" />
        </template>
        <template #status="{ record }">
          <StatusTag
            :tone="record.disabled ? 'neutral' : 'success'"
            :text="record.disabled ? '已禁用' : '正常'"
            dot
          />
        </template>
        <template #login="{ record }">
          <span class="hint">{{ record.last_login_at ? formatTime(record.last_login_at) : '从未登录' }}</span>
        </template>
        <template #actions="{ record }">
          <div class="row-actions">
            <UiButton size="small" @click="openEdit(record)">改角色</UiButton>
            <UiButton
              size="small"
              :status="record.disabled ? 'success' : 'warning'"
              :disabled="isLastAdmin(record) && !record.disabled"
              @click="toggleDisabled(record)"
            >
              {{ record.disabled ? '启用' : '禁用' }}
            </UiButton>
            <UiButton size="small" @click="openPassword(record)">重置密码</UiButton>
            <UiButton size="small" status="danger" :disabled="record.self" @click="askDelete(record)">
              删除
            </UiButton>
          </div>
        </template>
      </UiTable>
    </div>
  </SettingsSection>

  <UiModal v-model:visible="createOpen" title="新建用户" :width="520">
    <UiForm layout="vertical">
      <UiFormItem label="用户名" required>
        <UiInput v-model="createForm.username" placeholder="3-32 位，字母/数字/._-" />
      </UiFormItem>
      <UiFormItem label="初始密码" required>
        <UiInputPassword v-model="createForm.password" placeholder="至少 10 位，混合三类字符" />
      </UiFormItem>
      <UiFormItem label="角色" required>
        <UiSelect v-model="createForm.role" :options="ROLE_OPTIONS" />
      </UiFormItem>
    </UiForm>
    <template #footer>
      <div class="modal-actions">
        <UiButton @click="createOpen = false">取消</UiButton>
        <UiButton type="primary" :loading="saving" @click="submitCreate">创建</UiButton>
      </div>
    </template>
  </UiModal>

  <UiModal v-model:visible="editOpen" :title="`修改角色：${editTarget?.username ?? ''}`" :width="480">
    <UiForm layout="vertical">
      <UiFormItem label="角色">
        <UiSelect v-model="editRole" :options="ROLE_OPTIONS" />
      </UiFormItem>
    </UiForm>
    <p v-if="editTarget && isLastAdmin(editTarget)" class="hint">
      这是最后一个启用的管理员，不能降级或禁用。
    </p>
    <template #footer>
      <div class="modal-actions">
        <UiButton @click="editOpen = false">取消</UiButton>
        <UiButton type="primary" :loading="saving" @click="saveRole">保存</UiButton>
      </div>
    </template>
  </UiModal>

  <UiModal v-model:visible="pwdOpen" :title="`重置密码：${pwdTarget?.username ?? ''}`" :width="480">
    <UiForm layout="vertical">
      <UiFormItem label="新密码" required>
        <UiInputPassword v-model="pwdValue" placeholder="至少 10 位，混合三类字符" />
      </UiFormItem>
    </UiForm>
    <p class="hint">重置后该用户的所有会话会立即下线。</p>
    <template #footer>
      <div class="modal-actions">
        <UiButton @click="pwdOpen = false">取消</UiButton>
        <UiButton type="primary" :loading="saving" @click="savePassword">重置</UiButton>
      </div>
    </template>
  </UiModal>

  <UiTypedConfirm
    v-model:visible="deleteOpen"
    title="删除用户"
    :expected="deleteTarget?.username ?? ''"
    :description="`确认删除用户 ${deleteTarget?.username ?? ''}？其会话会立即失效，此操作不可撤销。`"
    confirm-label="删除"
    danger
    :busy="saving"
    @confirm="confirmDelete"
  />
</template>

<style scoped>
.hint {
  margin: 0 0 var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.self-tag {
  margin-left: var(--sp-4);
}

.row-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.table-wrap {
  overflow-x: auto;
}

.mono {
  font-family: var(--font-mono, monospace);
}
</style>
