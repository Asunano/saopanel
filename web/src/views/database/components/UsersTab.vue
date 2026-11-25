<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiInputPassword,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'
import {
  applyDatabaseGrant,
  approveDatabaseGrant,
  approveDatabasePassword,
  changeDatabasePassword,
  DatabaseError,
  listDatabaseGrants,
  listDatabaseUsers,
  type DatabaseGrant,
  type DatabaseSource,
  type DatabaseUser,
} from '../../../api/database'
import CatalogPanel from './CatalogPanel.vue'

const props = defineProps<{ source: DatabaseSource }>()

const users = ref<DatabaseUser[]>([])
const selected = ref<DatabaseUser | null>(null)
const grants = ref<DatabaseGrant[]>([])
const loading = ref(false)
const busy = ref('')
const error = ref('')

const passwordOpen = ref(false)
const passwordConfirm = ref('')
const newPassword = ref('')
const grantOpen = ref(false)
const grantRevoke = ref(false)
const grantScope = ref('')
const grantPrivileges = ref('')
const grantConfirm = ref('')

const supported = computed(() => props.source.engine !== 'sqlite')
const ready = computed(() => supported.value && props.source.management_enabled)
const target = computed(() => props.source.database || '')

function fail(e: unknown) {
  error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
}

async function load() {
  if (!ready.value) return
  loading.value = true
  error.value = ''
  try {
    users.value = (await listDatabaseUsers(props.source.id)).users
  } catch (e) {
    fail(e)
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
    fail(e)
  }
}

function openPassword() {
  passwordConfirm.value = ''
  newPassword.value = ''
  passwordOpen.value = true
}

async function savePassword() {
  const u = selected.value
  if (!u || passwordConfirm.value.trim() !== u.name) return
  busy.value = 'password'
  error.value = ''
  try {
    const nonce = await approveDatabasePassword(props.source.id, u.name, u.host ?? '', passwordConfirm.value.trim())
    await changeDatabasePassword(props.source.id, u.name, u.host ?? '', newPassword.value, nonce)
    toast.success('密码已更新')
    passwordOpen.value = false
  } catch (e) {
    fail(e)
  } finally {
    busy.value = ''
  }
}

function openGrant(revoke: boolean) {
  const u = selected.value
  if (!u) return
  grantRevoke.value = revoke
  grantScope.value = props.source.engine === 'postgres' ? 'public.' : `${target.value || 'appdb'}.`
  grantPrivileges.value = 'SELECT'
  grantConfirm.value = ''
  grantOpen.value = true
}

function privilegeList(): string[] {
  return grantPrivileges.value
    .split(',')
    .map((p) => p.trim().toUpperCase())
    .filter(Boolean)
}

async function saveGrant() {
  const u = selected.value
  if (!u || grantConfirm.value.trim() !== u.name) return
  busy.value = grantRevoke.value ? 'revoke' : 'grant'
  error.value = ''
  try {
    const input = {
      user: u.name,
      host: u.host ?? '',
      scope: grantScope.value.trim(),
      privileges: privilegeList(),
      confirm: grantConfirm.value.trim(),
    }
    const nonce = await approveDatabaseGrant(props.source.id, input, grantRevoke.value)
    await applyDatabaseGrant(props.source.id, input, nonce, grantRevoke.value)
    toast.success(grantRevoke.value ? '授权已撤销' : '授权已添加')
    grantOpen.value = false
    await select(u)
  } catch (e) {
    fail(e)
  } finally {
    busy.value = ''
  }
}

onMounted(load)
watch(() => [props.source.id, props.source.management_enabled], load)
</script>

<template>
  <div class="users">
    <UiAlert v-if="!supported" type="info">SQLite 没有用户、授权或数据库文件管理。</UiAlert>
    <UiAlert v-else-if="!source.management_enabled" type="warning">
      管理未开启。先在“管理”tab 开启管理，用户与授权操作才可用。
    </UiAlert>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>

    <template v-if="ready">
      <UiCard :bordered="false" title="账号">
        <div class="tools">
          <UiButton :loading="loading" @click="load">刷新</UiButton>
        </div>
        <div v-if="!loading && !users.length" class="empty">暂无账号</div>
        <div class="list">
          <button
            v-for="u in users"
            :key="`${u.name}@${u.host || ''}`"
            type="button"
            class="user"
            :class="{ active: selected?.name === u.name && selected?.host === u.host }"
            @click="select(u)"
          >
            <span class="name">{{ u.name }}<span v-if="u.host">@{{ u.host }}</span></span>
            <span class="tags">
              <UiTag v-if="u.super" size="small" color="red">superuser</UiTag>
              <UiTag v-if="u.locked" size="small" color="orange">locked</UiTag>
              <UiTag v-if="u.can_login === false" size="small">no login</UiTag>
              <UiTag v-if="u.plugin" size="small">{{ u.plugin }}</UiTag>
            </span>
          </button>
        </div>
      </UiCard>

      <UiCard :bordered="false" :title="selected ? `授权 · ${selected.name}` : '授权'">
        <UiAlert v-if="!selected" type="info">选择一个账号查看授权。</UiAlert>
        <template v-else>
          <div class="tools">
            <UiButton size="small" @click="openPassword">改密</UiButton>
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

      <CatalogPanel :source="source" />
    </template>

    <UiModal :visible="passwordOpen" title="修改账号密码" :width="480" :footer="false" @cancel="passwordOpen = false">
      <UiAlert type="warning">密码只提交一次，不会回显、记录到审计或写入日志。</UiAlert>
      <p class="target">{{ selected?.name }}<span v-if="selected?.host">@{{ selected.host }}</span></p>
      <UiInput v-model="passwordConfirm" :placeholder="selected?.name" autocomplete="off" />
      <UiInputPassword v-model="newPassword" placeholder="新密码（8..256 字节）" autocomplete="new-password" />
      <div class="actions">
        <UiButton @click="passwordOpen = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy === 'password'"
          :disabled="passwordConfirm.trim() !== selected?.name || newPassword.length < 8"
          @click="savePassword"
        >审批并改密</UiButton>
      </div>
    </UiModal>

    <UiModal :visible="grantOpen" :title="grantRevoke ? '撤销授权' : '添加授权'" :width="560" :footer="false" @cancel="grantOpen = false">
      <p class="target">{{ selected?.name }}<span v-if="selected?.host">@{{ selected.host }}</span></p>
      <label class="field">Scope</label>
      <UiInput v-model="grantScope" placeholder="appdb.* / appdb.users / public.users" autocomplete="off" />
      <label class="field">权限（逗号分隔）</label>
      <UiInput v-model="grantPrivileges" placeholder="SELECT, INSERT" autocomplete="off" />
      <label class="field">输入账号名确认</label>
      <UiInput v-model="grantConfirm" :placeholder="selected?.name" autocomplete="off" />
      <div class="actions">
        <UiButton @click="grantOpen = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy === 'grant' || busy === 'revoke'"
          :disabled="grantConfirm.trim() !== selected?.name || !grantScope.trim() || !privilegeList().length"
          @click="saveGrant"
        >审批并{{ grantRevoke ? '撤权' : '授权' }}</UiButton>
      </div>
    </UiModal>

  </div>
</template>

<style scoped>
.users {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.tools,
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.list {
  display: flex;
  flex-direction: column;
  margin-top: var(--sp-8);
}

.user,
.grant {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
  background: none;
  color: inherit;
  text-align: left;
}

.user {
  cursor: pointer;
}

.user.active {
  background: var(--color-fill-2);
}

.name {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.tags {
  display: flex;
  gap: var(--sp-4);
}

.meta,
.empty,
.field {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.field {
  display: block;
  margin: var(--sp-12) 0 var(--sp-4);
}

.grant code {
  overflow-wrap: anywhere;
}

.target {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  overflow-wrap: anywhere;
}
</style>
