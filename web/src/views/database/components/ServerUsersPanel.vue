<script setup lang="ts">
// One server's accounts in the same dense table used by its databases. Reads
// stay available on a read-only server; create, grant, password and drop are
// only offered when the server is writable and has a working admin credential.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  EmptyState,
  RowActions,
  Toolbar,
  UiAlert,
  UiButton,
  UiTable,
  UiTag,
  UiTypedConfirm,
  reportError,
  statusColor,
  toast,
  type RowActionItem,
} from '../../../components/ui'
import {
  deleteServerUser,
  listServerUsers,
  type DatabaseServer,
  type DatabaseUser,
} from '../../../api/database'
import PasswordRevealButton from './PasswordRevealButton.vue'
import ServerRootCredential from './ServerRootCredential.vue'
import ServerUserCreateDialog from './ServerUserCreateDialog.vue'
import ServerUserGrantDialog from './ServerUserGrantDialog.vue'
import ServerUserPasswordDialog from './ServerUserPasswordDialog.vue'

const props = defineProps<{ server: DatabaseServer }>()

const users = ref<DatabaseUser[]>([])
const loading = ref(false)
const error = ref('')
const createOpen = ref(false)
const deleteTarget = ref<DatabaseUser | null>(null)
const deleteVisible = computed({
  get: () => Boolean(deleteTarget.value),
  set: (open: boolean) => {
    if (!open) deleteTarget.value = null
  },
})
const deleting = ref(false)
let loadToken = 0
const grantOpen = ref(false)
const grantTarget = ref<DatabaseUser | null>(null)
const passwordOpen = ref(false)
const passwordTarget = ref<DatabaseUser | null>(null)
const compact = ref(false)

const desktopColumns = [
  { title: '账号', slotName: 'name', width: 200 },
  { title: '主机', slotName: 'host', width: 120 },
  { title: '密码', slotName: 'password', width: 260 },
  { title: '状态', slotName: 'state', width: 160 },
  { title: '操作', slotName: 'actions', width: 150, fixed: 'right' as const },
]
const mobileColumns = [
  { title: '账号', slotName: 'name', width: 150 },
  { title: '密码', slotName: 'password', width: 150 },
  { title: '操作', slotName: 'actions', width: 84, fixed: 'right' as const },
]
let media: MediaQueryList | null = null
const columns = computed(() => (compact.value ? mobileColumns : desktopColumns))
const scrollX = computed(() => (compact.value ? 386 : 900))

const manageable = computed(
  () =>
    props.server.management_mode !== 'readonly' &&
    (props.server.auth_mode === 'socket' || props.server.has_admin_secret),
)
const deleteExpected = computed(() => deleteTarget.value?.name ?? '')

async function load() {
  const token = ++loadToken
  loading.value = true
  error.value = ''
  try {
    const result = await listServerUsers(props.server.id)
    if (token !== loadToken) return
    users.value = result.users
  } catch (e) {
    if (token !== loadToken) return
    error.value = '读取服务器账号失败，请稍后重试'
    reportError(e)
  } finally {
    if (token === loadToken) loading.value = false
  }
}

function who(user: DatabaseUser): string {
  return `${user.name}${user.host ? `@${user.host}` : ''}`
}

// A MySQL account is name@host, so the name alone repeats (root@localhost,
// root@127.0.0.1, ...). Arco's row-key names a field on the record, so the
// pair is materialised on each row to keep the keys unique.
const rows = computed(() => users.value.map((user) => ({ ...user, row_key: who(user) })))

function status(user: DatabaseUser): string {
  if (user.locked) return '已锁定'
  if (user.can_login === false) return '禁止登录'
  return '正常'
}

function tone(user: DatabaseUser): 'warning' | 'success' {
  return user.locked || user.can_login === false ? 'warning' : 'success'
}

function openDelete(user: DatabaseUser) {
  deleteTarget.value = user
}

function openGrant(user: DatabaseUser) {
  grantTarget.value = user
  grantOpen.value = true
}

function openPassword(user: DatabaseUser) {
  passwordTarget.value = user
  passwordOpen.value = true
}

function rowActions(): RowActionItem[] {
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

async function saveDelete() {
  const user = deleteTarget.value
  if (!user || deleting.value) return
  deleting.value = true
  try {
    await deleteServerUser(
      props.server.id,
      user.name,
      user.host ?? '',
      user.name,
    )
    toast.success(`已删除账号 ${who(user)}`)
    deleteTarget.value = null
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    deleting.value = false
  }
}

function syncNarrow(event?: MediaQueryListEvent) {
  compact.value = event ? event.matches : Boolean(media?.matches)
}

watch(
  () => props.server.id,
  (id, previous) => {
    if (id !== previous) {
      users.value = []
      deleteTarget.value = null
      grantTarget.value = null
      passwordTarget.value = null
      createOpen.value = false
    }
    void load()
  },
  { immediate: true },
)
onMounted(() => {
  media = window.matchMedia('(max-width: 720px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
})
onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))
</script>

<template>
  <div class="panel">
    <ServerRootCredential
      v-if="server.engine !== 'sqlite'"
      :server="server"
      :manageable="manageable"
    />
    <Toolbar aria-label="服务器账号工具栏">
      <template #start>
        <UiButton type="primary" :disabled="!manageable" @click="createOpen = true">
          创建账号
        </UiButton>
        <UiButton :loading="loading" @click="load">刷新</UiButton>
      </template>
      <template #end>
        <span class="hint">共 {{ users.length }} 个账号</span>
      </template>
    </Toolbar>

    <UiAlert v-if="error && users.length" type="warning">{{ error }}</UiAlert>

    <div class="table-scroll">
      <UiTable
        :columns="columns"
        :data="rows"
        :loading="loading"
        :pagination="false"
        :scroll="{ x: '100%', minWidth: scrollX }"
        row-key="row_key"
        stripe
      >
        <template #name="{ record }">
          <div class="account">
            <strong class="mono">{{ record.name }}</strong>
            <span v-if="compact && record.host" class="hint">{{ record.host }}</span>
            <UiTag v-if="record.super" size="small" color="red">superuser</UiTag>
          </div>
        </template>
        <template #host="{ record }">
          <span class="mono">{{ record.host || '—' }}</span>
        </template>
        <template #password="{ record }">
          <PasswordRevealButton
            v-if="!record.protected"
            :server-id="server.id"
            :user="record.name"
            :host="record.host ?? ''"
            resettable
            @missing="openPassword(record)"
          />
          <span v-else class="hint">受保护账号</span>
        </template>
        <template #state="{ record }">
          <div class="state">
            <UiTag size="small" :color="statusColor(tone(record))">{{ status(record) }}</UiTag>
            <UiTag v-if="record.protected" size="small" color="gray">受保护</UiTag>
          </div>
        </template>
        <template #actions="{ record }">
          <RowActions
            v-if="!record.protected && manageable"
            :actions="rowActions()"
            :max-visible="compact ? 1 : 2"
            @action="onRowAction($event, record)"
          />
          <span v-else class="hint">—</span>
        </template>
        <template #empty>
          <EmptyState
            v-if="error"
            kind="error"
            title="读取账号列表失败"
            :reason="error"
            next="确认节点在线、当前账号是管理员，然后重试。"
          >
            <template #actions>
              <UiButton type="primary" :loading="loading" @click="load">重试</UiButton>
            </template>
          </EmptyState>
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
      </UiTable>
    </div>
  </div>

  <ServerUserCreateDialog
    v-model:visible="createOpen"
    :server="server"
    @created="load"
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

  <UiTypedConfirm
    v-model:visible="deleteVisible"
    title="删除账号"
    :expected="deleteExpected"
    :description="`将删除账号 ${deleteTarget ? who(deleteTarget) : ''}。使用该账号的应用会立即失去登录权限。`"
    confirm-label="删除账号"
    danger
    :busy="deleting"
    @confirm="saveDelete"
  >
    <p class="hint">输入账号名确认删除。</p>
  </UiTypedConfirm>
</template>

<style scoped>
.panel {
  display: flex;
  flex: 1 1 auto;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  overscroll-behavior-x: contain;
}

.account,
.state,
.form,
.actions {
  display: flex;
  gap: var(--sp-4) var(--sp-8);
}

.account,
.form {
  min-width: 0;
  flex-direction: column;
}

.account {
  align-items: flex-start;
}

.state,
.actions {
  flex-wrap: wrap;
  align-items: center;
}

.form {
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

</style>
