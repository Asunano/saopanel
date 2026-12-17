<script setup lang="ts">
// Account list and CRUD. The last-admin rule is enforced by the server; the
// UI mirrors it so a click that cannot succeed is disabled and explained.
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import {
  createUser,
  deleteUser,
  listUsers,
  updateUser,
  type AdminUser,
  type UserRole,
} from '../../../api/users'
import {
  RowActions,
  SettingsRow,
  SettingsSection,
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
  UiTag,
  UiTypedConfirm,
  statusColor,
  toast,
} from '../../../components/ui'
import { useNarrow } from '../../../composables/useNarrow'
import SelfPasswordDialog from './SelfPasswordDialog.vue'
import UserPasswordResetDialog from './UserPasswordResetDialog.vue'
import UserResetTokenDialog from './UserResetTokenDialog.vue'
import {
  formatTime,
  messageOf,
  roleLabel,
  roleTone,
  ROLE_OPTIONS,
  USER_COLUMNS,
  USER_MOBILE_COLUMNS,
  userRowActions,
} from './usersModel'
import { userCreateRules } from './usersFormRules'

const users = ref<AdminUser[]>([])
const loading = ref(true)
const error = ref('')
const saving = ref(false)
const createOpen = ref(false)
const createFormRef = ref<InstanceType<typeof UiForm> | null>(null)
const createForm = reactive({ username: '', password: '', role: 'viewer' as UserRole })
const createRules = userCreateRules(createForm)
const editTarget = ref<AdminUser | null>(null)
const editRole = ref<UserRole>('viewer')
const editOpen = ref(false)

const pwdTarget = ref<AdminUser | null>(null)
const pwdOpen = ref(false)
const tokenTarget = ref<AdminUser | null>(null)
const tokenOpen = ref(false)
const selfOpen = ref(false)
const selfName = ref('')
const deleteTarget = ref<AdminUser | null>(null)
const deleteOpen = ref(false)
const adminCount = computed(() => users.value.filter((u) => u.role === 'admin' && !u.disabled).length)
const narrow = useNarrow()
const columns = computed(() => (narrow.value ? USER_MOBILE_COLUMNS : USER_COLUMNS))

function isLastAdmin(u: AdminUser): boolean {
  return u.role === 'admin' && !u.disabled && adminCount.value <= 1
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

function onRowAction(u: AdminUser, key: string) {
  if (key === 'role') openEdit(u)
  else if (key === 'toggle') void toggleDisabled(u)
  else if (key === 'password') openPassword(u)
  else if (key === 'token') openResetToken(u)
  else if (key === 'delete') askDelete(u)
}

function openCreate() {
  createForm.username = ''
  createForm.password = ''
  createForm.role = 'viewer'
  createOpen.value = true
  void nextTick(() => createFormRef.value?.clearValidate())
}

async function submitCreate() {
  if (saving.value) return
  if (await createFormRef.value?.validate()) return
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
  // Resetting yourself through the admin endpoint would revoke the browser
  // doing the reset; use the self endpoint instead.
  if (u.self) {
    selfName.value = u.username
    selfOpen.value = true
    return
  }
  pwdTarget.value = u
  pwdOpen.value = true
}

function openResetToken(u: AdminUser) {
  tokenTarget.value = u
  tokenOpen.value = true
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
    description="管理员全权；运维可写但禁危险操作；只读不能修改。"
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

    <SettingsRow
      label="密码与重置"
      hint="管理员无法查看或找回用户旧密码；重置会覆盖旧密码并下线目标全部会话，需要管理员自己的当前密码确认。"
    >
      <span>自助改密保留当前设备；管理员重置会退出目标用户的所有设备。</span>
    </SettingsRow>

    <UiAlert v-if="error" type="error" title="用户列表读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiSkeleton v-else-if="loading" :animation="true" />
    <UiEmpty v-else-if="users.length === 0" description="没有用户" />

    <UiTable
      v-else
      :data="users"
      :columns="columns"
      :pagination="false"
      :scroll="narrow ? { x: '100%' } : { x: 900 }"
      row-key="id"
    >
      <template #username="{ record }">
        <span class="mono">{{ record.username }}</span>
        <UiTag v-if="record.self" size="small" class="self-tag">当前</UiTag>
        <UiTag v-if="record.must_change_password" size="small" class="flag-tag">
          需改密
        </UiTag>
      </template>
      <template #role="{ record }">
        <UiTag size="small" :color="statusColor(roleTone(record.role))">
          {{ roleLabel(record.role) }}
        </UiTag>
      </template>
      <template #status="{ record }">
        <UiTag size="small" :color="statusColor(record.disabled ? 'neutral' : 'success')">
          {{ record.disabled ? '已禁用' : '正常' }}
        </UiTag>
      </template>
      <template #login="{ record }">
        <span class="hint">{{ record.last_login_at ? formatTime(record.last_login_at) : '从未登录' }}</span>
      </template>
      <template #actions="{ record }">
        <RowActions
          v-if="narrow"
          :actions="userRowActions(record, isLastAdmin(record))"
          :max-visible="1"
          @action="onRowAction(record, $event)"
        />
        <div v-else class="row-actions">
          <UiButton size="small" @click="openEdit(record)">改角色</UiButton>
          <UiButton
            size="small"
            :status="record.disabled ? 'success' : 'warning'"
            :disabled="isLastAdmin(record) && !record.disabled"
            @click="toggleDisabled(record)"
          >
            {{ record.disabled ? '启用' : '禁用' }}
          </UiButton>
          <UiButton size="small" @click="openPassword(record)">
            {{ record.self ? '修改我的密码' : '重置密码' }}
          </UiButton>
          <UiButton size="small" @click="openResetToken(record)">生成一次性重置码</UiButton>
          <UiButton size="small" status="danger" :disabled="record.self" @click="askDelete(record)">
            删除
          </UiButton>
        </div>
      </template>
    </UiTable>
  </SettingsSection>

  <UiModal v-model:visible="createOpen" title="新建用户" :width="520" :busy="saving">
    <UiForm ref="createFormRef" :model="createForm" :rules="createRules" layout="vertical" @submit.prevent>
      <UiFormItem field="username" label="用户名" required>
        <UiInput v-model="createForm.username" placeholder="3-32 位，字母/数字/._-" />
      </UiFormItem>
      <UiFormItem field="password" label="初始密码" required>
        <UiInputPassword v-model="createForm.password" placeholder="至少 10 位，混合三类字符" />
      </UiFormItem>
      <UiFormItem field="role" label="角色" required>
        <UiSelect v-model="createForm.role" :options="ROLE_OPTIONS" aria-label="角色" />
      </UiFormItem>
    </UiForm>
    <template #footer>
      <div class="modal-actions">
        <UiButton @click="createOpen = false">取消</UiButton>
        <UiButton type="primary" :loading="saving" @click="submitCreate">创建</UiButton>
      </div>
    </template>
  </UiModal>

  <UiModal v-model:visible="editOpen" :title="`修改角色：${editTarget?.username ?? ''}`" :width="480" :busy="saving">
    <!-- Arco's form requires a model; this one has a single field. -->
    <UiForm :model="{ role: editRole }" :rules="{ role: [{ required: true, message: '请选择角色' }] }" layout="vertical" @submit.prevent>
      <UiFormItem field="role" label="角色">
        <UiSelect v-model="editRole" :options="ROLE_OPTIONS" aria-label="角色" />
      </UiFormItem>
    </UiForm>
    <p v-if="editTarget && isLastAdmin(editTarget)" class="hint">
      这是最后一个启用的管理员，不能降级或禁用。
    </p>
    <template #footer>
      <div class="modal-actions">
        <UiButton :disabled="saving" @click="editOpen = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="saving"
          :disabled="!!(editTarget && isLastAdmin(editTarget) && editRole !== 'admin')"
          @click="saveRole"
        >
          保存
        </UiButton>
      </div>
    </template>
  </UiModal>

  <UserPasswordResetDialog v-model:visible="pwdOpen" :user="pwdTarget" @done="load" />
  <UserResetTokenDialog v-model:visible="tokenOpen" :user="tokenTarget" />
  <SelfPasswordDialog v-model:visible="selfOpen" :username="selfName" @done="load" />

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

.self-tag,
.flag-tag {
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

</style>
