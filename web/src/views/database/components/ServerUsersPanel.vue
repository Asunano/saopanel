<script setup lang="ts">
// One server's accounts. Reads are safe on a read-only server; create and drop
// are hidden unless the server is writable and has a working admin credential.
import { computed, ref, watch } from 'vue'
import {
  EmptyState,
  RowActions,
  StatusTag,
  Toolbar,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  reportError,
  toast,
  type RowActionItem,
} from '../../../components/ui'
import {
  deleteServerUser,
  listServerUsers,
  type DatabaseServer,
  type DatabaseUser,
} from '../../../api/database'
import ServerUserCreateDialog from './ServerUserCreateDialog.vue'
import ServerUserGrantDialog from './ServerUserGrantDialog.vue'
import ServerUserPasswordDialog from './ServerUserPasswordDialog.vue'

const props = defineProps<{ server: DatabaseServer }>()

const users = ref<DatabaseUser[]>([])
const loading = ref(false)
const error = ref('')
const createOpen = ref(false)
const deleteOpen = ref(false)
const deleteTarget = ref<DatabaseUser | null>(null)
const deleteConfirm = ref('')
const deleting = ref(false)
const grantOpen = ref(false)
const grantTarget = ref<DatabaseUser | null>(null)
const passwordOpen = ref(false)
const passwordTarget = ref<DatabaseUser | null>(null)

const manageable = computed(
  () =>
    props.server.management_mode !== 'readonly' &&
    (props.server.auth_mode === 'socket' || props.server.has_admin_secret),
)
const deleteValid = computed(
  () => !!deleteTarget.value && deleteConfirm.value.trim() === deleteTarget.value.name,
)

async function load() {
  loading.value = true
  try {
    users.value = (await listServerUsers(props.server.id)).users
    error.value = ''
  } catch (e) {
    error.value = '读取服务器账号失败，请稍后重试'
    reportError(e)
  } finally {
    loading.value = false
  }
}

function onCreated() {
  void load()
}

function openDelete(user: DatabaseUser) {
  deleteTarget.value = user
  deleteConfirm.value = ''
  deleteOpen.value = true
}

function openGrant(user: DatabaseUser) {
  grantTarget.value = user
  grantOpen.value = true
}

function openPassword(user: DatabaseUser) {
  passwordTarget.value = user
  passwordOpen.value = true
}

async function saveDelete() {
  const user = deleteTarget.value
  if (!user || !deleteValid.value) return
  deleting.value = true
  try {
    await deleteServerUser(
      props.server.id,
      user.name,
      user.host ?? '',
      deleteConfirm.value.trim(),
    )
    toast.success(`已删除账号 ${who(user)}`)
    deleteOpen.value = false
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    deleting.value = false
  }
}

function who(user: DatabaseUser): string {
  return `${user.name}${user.host ? `@${user.host}` : ''}`
}

function status(user: DatabaseUser): string {
  if (user.locked) return '已锁定'
  if (user.can_login === false) return '禁止登录'
  return '正常'
}

function rowActions(user: DatabaseUser): RowActionItem[] {
  return [
    { key: 'grant', label: '授权' },
    { key: 'password', label: '改密码' },
    { key: 'delete', label: '删除账号', danger: true, dividerBefore: true },
  ]
}

function onRowAction(key: string, user: DatabaseUser) {
  if (key === 'grant') openGrant(user)
  else if (key === 'password') openPassword(user)
  else if (key === 'delete') openDelete(user)
}

watch(() => props.server.id, load, { immediate: true })
</script>

<template>
  <div class="panel">
    <Toolbar aria-label="服务器账号工具栏">
      <template #start>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
        <UiButton type="primary" size="small" :disabled="!manageable" @click="createOpen = true">
          创建账号
        </UiButton>
      </template>
      <template #end>
        <span class="hint">受保护的服务器与面板账号只能查看，不能授权、改密或删除。</span>
      </template>
    </Toolbar>

    <div v-if="loading" class="hint">正在读取服务器账号…</div>
    <UiAlert v-else-if="error" type="warning">{{ error }}</UiAlert>
    <template v-else>
      <div class="summary">共 {{ users.length }} 个账号</div>
      <div v-if="users.length" class="table">
        <div class="row-item head">
          <span>账号</span>
          <span>主机</span>
          <span>插件</span>
          <span>状态</span>
          <span>操作</span>
        </div>
        <div v-for="user in users" :key="who(user)" class="row-item">
          <span class="mono">{{ user.name }}</span>
          <span>{{ user.host || '—' }}</span>
          <span>{{ user.plugin || '—' }}</span>
          <span class="status">
            <StatusTag
              :tone="user.locked || user.can_login === false ? 'warning' : 'success'"
              :text="status(user)"
              dot
            />
            <StatusTag v-if="user.super" tone="danger" text="superuser" />
            <StatusTag v-if="user.protected" tone="neutral" text="受保护" />
          </span>
          <span class="account-actions">
            <RowActions
              v-if="!user.protected && manageable"
              :actions="rowActions(user)"
              :max-visible="2"
              @action="onRowAction($event, user)"
            />
            <span v-else class="hint">—</span>
          </span>
        </div>
      </div>
      <EmptyState
        v-else
        kind="empty"
        title="服务器上还没有可显示的账号"
        reason="当前实例没有业务账号，或账号列表不可读。"
        next="创建账号后，可以在同一页授权、改密或删除。"
        :cta="manageable ? '创建账号' : ''"
        @action="createOpen = true"
      />
    </template>
  </div>

  <ServerUserCreateDialog
    v-model:visible="createOpen"
    :server="server"
    @created="onCreated"
  />
  <ServerUserGrantDialog
    v-if="grantTarget"
    v-model:visible="grantOpen"
    :server="server"
    :user="grantTarget"
  />
  <ServerUserPasswordDialog
    v-if="passwordTarget"
    v-model:visible="passwordOpen"
    :server="server"
    :user="passwordTarget"
  />

  <UiModal
    :visible="deleteOpen"
    title="删除账号"
    :width="500"
    :footer="false"
    @cancel="deleteOpen = false"
  >
    <div v-if="deleteTarget" class="form">
      <UiAlert type="warning">
        将删除账号 <strong>{{ who(deleteTarget) }}</strong>。使用该账号的应用会立即失去登录权限。
      </UiAlert>
      <UiInput v-model="deleteConfirm" :placeholder="deleteTarget.name" autocomplete="off" />
      <span class="hint">输入账号名确认删除。</span>
    </div>
    <div class="actions">
      <UiButton @click="deleteOpen = false">取消</UiButton>
      <UiButton
        type="primary"
        status="danger"
        :loading="deleting"
        :disabled="!deleteValid"
        @click="saveDelete"
      >
        删除账号
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.panel-tools,
.row,
.actions,
.row-item,
.status,
.account-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.panel-tools {
  justify-content: space-between;
  margin-bottom: var(--sp-8);
}

.summary {
  margin-bottom: var(--sp-8);
}

.table {
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
}

.row-item {
  display: grid;
  grid-template-columns: minmax(0, 1.3fr) minmax(0, 0.8fr) minmax(0, 0.8fr) minmax(0, 1.2fr) auto;
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.row-item:last-child {
  border-bottom: none;
}

.head {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.status {
  gap: var(--sp-4);
}

.hint,
.empty {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.empty {
  padding: var(--sp-12) 0;
}

.form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

@media (max-width: 720px) {
  .row-item {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
  }

  .row-item > :nth-child(2),
  .row-item > :nth-child(3) {
    display: none;
  }
}
</style>
