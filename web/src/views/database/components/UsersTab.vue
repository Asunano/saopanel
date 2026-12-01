<script setup lang="ts">
// Accounts and what they may touch. The list is the primary object: every row
// carries its own actions, so "which account does this apply to" is never a
// question the dialog has to answer from memory.
import { computed, onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiInputPassword,
  UiModal,
  UiPopconfirm,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import {
  approveDatabasePassword,
  approveDatabaseUserDrop,
  changeDatabasePassword,
  dropDatabaseUser,
  listDatabaseGrants,
  listDatabaseUsers,
  type DatabaseAccount,
  type DatabaseGrant,
  type DatabaseSource,
  type DatabaseUser,
} from '../../../api/database'
import CreateUserDialog from './CreateUserDialog.vue'
import GrantDialog from './GrantDialog.vue'
import { randomPassword } from './password'

const props = defineProps<{ source: DatabaseSource; focusDatabase?: string }>()

const users = ref<DatabaseUser[]>([])
const selected = ref<DatabaseUser | null>(null)
const grants = ref<DatabaseGrant[]>([])
const loading = ref(false)
const busy = ref('')
const createOpen = ref(false)

const passwordOpen = ref(false)
const passwordTarget = ref<DatabaseUser | null>(null)
const passwordConfirm = ref('')
const newPassword = ref('')
const grantOpen = ref(false)
const grantRevoke = ref(false)

const supported = computed(() => props.source.engine !== 'sqlite')
const ready = computed(() => supported.value && props.source.management_enabled)
const who = (u: DatabaseUser | null) => (u ? `${u.name}${u.host ? `@${u.host}` : ''}` : '')
const status = (u: DatabaseUser) =>
  u.locked ? '已锁定' : u.can_login === false ? '禁止登录' : '正常'

async function load() {
  if (!ready.value) {
    users.value = []
    return
  }
  loading.value = true
  try {
    users.value = (await listDatabaseUsers(props.source.id)).users
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function select(user: DatabaseUser) {
  selected.value = user
  grants.value = []
  try {
    const res = await listDatabaseGrants(props.source.id, user.name, user.host ?? '')
    grants.value = res.grants
  } catch (e) {
    reportError(e)
  }
}

function openPassword(user: DatabaseUser) {
  passwordTarget.value = user
  passwordConfirm.value = ''
  newPassword.value = ''
  passwordOpen.value = true
}

async function savePassword() {
  const u = passwordTarget.value
  if (!u || passwordConfirm.value.trim() !== u.name) return
  busy.value = 'password'
  try {
    const nonce = await approveDatabasePassword(props.source.id, u.name, u.host ?? '', u.name)
    await changeDatabasePassword(props.source.id, u.name, u.host ?? '', newPassword.value, nonce)
    toast.success(`${who(u)} 的密码已更新`)
    passwordOpen.value = false
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

/**
 * The documented delete carries the account name and no nonce. A server that
 * gates every destructive write answers approval_required; then mint the nonce
 * and retry once, rather than leaving the row undeletable.
 */
async function dropAccount(user: DatabaseUser): Promise<DatabaseAccount> {
  const host = user.host ?? ''
  try {
    return await dropDatabaseUser(props.source.id, user.name, host, user.name)
  } catch (e) {
    if ((e as { code?: string } | null)?.code !== 'database_approval_required') throw e
    const nonce = await approveDatabaseUserDrop(props.source.id, user.name, host, user.name)
    return dropDatabaseUser(props.source.id, user.name, host, user.name, nonce)
  }
}

async function drop(user: DatabaseUser) {
  busy.value = `drop:${user.name}@${user.host ?? ''}`
  try {
    const dropped = await dropAccount(user)
    toast.success(`已删除账号 ${dropped.user}${dropped.host ? `@${dropped.host}` : ''}`)
    if (selected.value?.name === user.name && selected.value?.host === user.host) {
      selected.value = null
      grants.value = []
    }
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

function openGrant(revoke: boolean) {
  if (!selected.value) return
  grantRevoke.value = revoke
  grantOpen.value = true
}

/** A grant changes what the account may do, not the account list. */
async function onGrantSaved() {
  if (selected.value) await select(selected.value)
}

function onCreated() {
  load()
}

onMounted(load)
watch(() => [props.source.id, props.source.management_enabled], load)
</script>

<template>
  <div class="users">
    <UiAlert v-if="!supported" type="info">SQLite 没有账号与授权，数据库就是一个文件。</UiAlert>
    <UiAlert v-else-if="!source.management_enabled" type="warning">
      管理未开启：读账号、建账号、改密、删除账号都要管理员连接。先到「管理」段一键开启或填管理 DSN。
    </UiAlert>

    <template v-if="ready">
      <UiAlert v-if="focusDatabase" type="info">
        刚创建了 {{ focusDatabase }}。点「创建账号」时它会预先勾选，创建完即成可用账号。
      </UiAlert>

      <UiCard :bordered="false" title="账号">
        <div class="tools">
          <UiButton type="primary" @click="createOpen = true">创建账号</UiButton>
          <UiButton :loading="loading" @click="load">刷新</UiButton>
        </div>

        <div class="table">
          <div class="row head">
            <span>用户</span>
            <span>主机</span>
            <span>插件</span>
            <span>状态</span>
            <span>操作</span>
          </div>
          <div v-if="!loading && !users.length" class="empty">暂无账号</div>
          <div v-for="u in users" :key="`${u.name}@${u.host ?? ''}`" class="row">
            <button type="button" class="name" @click="select(u)">{{ u.name }}</button>
            <span class="host">{{ u.host || '—' }}</span>
            <span class="host">{{ u.plugin || '—' }}</span>
            <span>
              <UiTag size="small" :color="u.locked || u.can_login === false ? 'orange' : 'green'">
                {{ status(u) }}
              </UiTag>
              <UiTag v-if="u.super" size="small" color="red">superuser</UiTag>
              <UiTag v-if="u.protected" size="small" color="gray">受保护</UiTag>
            </span>
            <span class="acts">
              <UiButton v-if="!u.protected" size="mini" type="text" @click="openPassword(u)">改密</UiButton>
              <UiButton size="mini" type="text" @click="select(u)">授权</UiButton>
              <UiPopconfirm
                v-if="!u.protected"
                :content="`删除后，所有用 ${who(u)} 连接的应用会立刻失去权限，数据本身不受影响，但账号不可恢复。`"
                @ok="drop(u)"
              >
                <UiButton
                  size="mini"
                  type="text"
                  status="danger"
                  :loading="busy === `drop:${u.name}@${u.host ?? ''}`"
                >删除</UiButton>
              </UiPopconfirm>
            </span>
          </div>
        </div>
      </UiCard>

      <UiCard :bordered="false" :title="selected ? `授权 · ${who(selected)}` : '授权'">
        <UiAlert v-if="!selected" type="info">点用户名（或「授权」）查看这个账号已拿到的权限。</UiAlert>
        <template v-else>
          <UiAlert v-if="selected.protected" type="info">
            这是服务器或面板的系统账号，只能查看权限，不能改密、授权或删除。
          </UiAlert>
          <div v-if="!selected.protected" class="tools">
            <UiButton size="small" @click="openGrant(false)">授权</UiButton>
            <UiButton size="small" status="danger" @click="openGrant(true)">撤权</UiButton>
          </div>
          <div v-if="!grants.length" class="empty">暂无授权</div>
          <div v-for="(g, i) in grants" :key="i" class="grant">
            <code v-if="g.raw">{{ g.raw }}</code>
            <span v-else>{{ g.scope }} · {{ g.object }} · {{ g.privilege }}</span>
          </div>
        </template>
      </UiCard>
    </template>

    <CreateUserDialog
      v-model:visible="createOpen"
      :source="source"
      :focus-database="focusDatabase"
      @created="onCreated"
    />

    <UiModal :visible="passwordOpen" title="修改账号密码" :width="480" :footer="false" @cancel="passwordOpen = false">
      <UiAlert type="warning">密码只提交一次，不会回显、记录到审计或写入日志。</UiAlert>
      <p class="target">{{ who(passwordTarget) }}</p>
      <div class="field">
        <label>新密码</label>
        <div class="row">
          <UiInputPassword v-model="newPassword" autocomplete="new-password" />
          <UiButton size="small" @click="newPassword = randomPassword()">随机生成</UiButton>
        </div>
      </div>
      <div class="field">
        <label>输入账号名确认</label>
        <UiInput v-model="passwordConfirm" :placeholder="passwordTarget?.name" autocomplete="off" />
      </div>
      <div class="actions">
        <UiButton @click="passwordOpen = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy === 'password'"
          :disabled="passwordConfirm.trim() !== passwordTarget?.name || newPassword.length < 8"
          @click="savePassword"
        >审批并改密</UiButton>
      </div>
    </UiModal>

    <GrantDialog
      v-model:visible="grantOpen"
      :source="source"
      :user="selected"
      :revoke="grantRevoke"
      @saved="onGrantSaved"
    />
  </div>
</template>

<style scoped>
.users {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.tools,
.actions,
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.table {
  margin-top: var(--sp-8);
}

.table .row {
  display: grid;
  grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(0, 1fr) minmax(0, 1fr) auto;
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.table .head {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.name {
  padding: 0;
  border: none;
  background: none;
  color: rgb(var(--primary-6));
  font: inherit;
  text-align: left;
  overflow-wrap: anywhere;
  cursor: pointer;
}

.host {
  min-width: 0;
  overflow-wrap: anywhere;
}

.acts {
  display: flex;
  gap: var(--sp-4);
}

.grant {
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.grant code {
  overflow-wrap: anywhere;
}

.empty,
.field {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.field {
  display: block;
  margin: var(--sp-12) 0 var(--sp-4);
}

.target {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  overflow-wrap: anywhere;
}
</style>
