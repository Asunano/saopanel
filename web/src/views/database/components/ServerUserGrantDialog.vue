<script setup lang="ts">
// Server-first grant/revoke for one account. MySQL can reach any database from
// one admin session; PostgreSQL switches to the selected database and only
// operates on its public schema in this slice.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiSelect,
  reportError,
  toast,
} from '../../../components/ui'
import {
  grantServerUser,
  listServerDatabases,
  listServerUserGrants,
  revokeServerUser,
  type DatabaseGrant,
  type DatabaseServer,
  type DatabaseUser,
} from '../../../api/database'

const props = defineProps<{
  visible: boolean
  server: DatabaseServer
  user: DatabaseUser
}>()
const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()

const MYSQL_PRIVILEGES = [
  'SELECT', 'INSERT', 'UPDATE', 'DELETE', 'CREATE', 'DROP', 'ALTER', 'INDEX',
  'REFERENCES', 'CREATE TEMPORARY TABLES', 'LOCK TABLES', 'EXECUTE', 'CREATE VIEW',
  'SHOW VIEW', 'CREATE ROUTINE', 'ALTER ROUTINE', 'EVENT', 'TRIGGER',
]
const PG_PRIVILEGES = ['SELECT', 'INSERT', 'UPDATE', 'DELETE', 'TRUNCATE', 'REFERENCES', 'TRIGGER']
const READ = ['SELECT']
const READ_WRITE = ['SELECT', 'INSERT', 'UPDATE', 'DELETE']

const databases = ref<string[]>([])
const database = ref('')
const privileges = ref<string[]>(READ_WRITE)
const grants = ref<DatabaseGrant[]>([])
const loadingCatalog = ref(false)
const loadingGrants = ref(false)
const busy = ref('')
const error = ref('')
const confirm = ref('')

const isPg = computed(() => props.server.engine === 'postgres')
const privilegeOptions = computed(() =>
  (isPg.value ? PG_PRIVILEGES : MYSQL_PRIVILEGES).map((p) => ({ label: p, value: p })),
)
const databaseOptions = computed(() => databases.value.map((d) => ({ label: d, value: d })))
const canApply = computed(() => !!database.value && privileges.value.length > 0)
const canRevoke = computed(() => canApply.value && confirm.value.trim() === props.user.name)

function reset() {
  databases.value = []
  database.value = ''
  privileges.value = READ_WRITE
  grants.value = []
  error.value = ''
  confirm.value = ''
}

async function loadCatalog() {
  loadingCatalog.value = true
  try {
    const res = await listServerDatabases(props.server.id)
    databases.value = res.databases
      .map((d) => d.name)
      .filter((name) => !(isPg.value && name === 'postgres'))
    database.value = databases.value[0] ?? ''
    if (!database.value) error.value = '服务器上还没有可授权的业务数据库。'
  } catch (e) {
    error.value = '读取数据库列表失败'
    reportError(e)
  } finally {
    loadingCatalog.value = false
  }
}

async function loadGrants() {
  if (!database.value) {
    grants.value = []
    return
  }
  loadingGrants.value = true
  try {
    const target = isPg.value ? database.value : ''
    grants.value = (
      await listServerUserGrants(props.server.id, props.user.name, props.user.host ?? '', target)
    ).grants
    error.value = ''
  } catch (e) {
    error.value = '读取当前授权失败'
    reportError(e)
  } finally {
    loadingGrants.value = false
  }
}

function preset(values: string[]) {
  privileges.value = [...values]
}

function input() {
  return {
    host: isPg.value ? '' : props.user.host ?? '',
    database: database.value,
    privileges: privileges.value,
  }
}

async function grant() {
  if (!canApply.value) return
  busy.value = 'grant'
  try {
    await grantServerUser(props.server.id, props.user.name, input())
    toast.success(`已授权 ${database.value}`)
    await loadGrants()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

async function revoke() {
  if (!canRevoke.value) return
  busy.value = 'revoke'
  try {
    await revokeServerUser(props.server.id, props.user.name, {
      ...input(),
      confirm: confirm.value.trim(),
    })
    toast.success(`已撤销 ${database.value} 的授权`)
    confirm.value = ''
    await loadGrants()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

function describe(grant: DatabaseGrant): string {
  if (grant.raw) return grant.raw
  return [grant.scope, grant.object, grant.privilege].filter(Boolean).join(' · ')
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    reset()
    void loadCatalog()
  },
)

watch(database, () => {
  if (props.visible) void loadGrants()
})
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`授权 · ${user.name}${user.host ? `@${user.host}` : ''}`"
    :width="660"
    :footer="false"
    @cancel="close"
  >
    <div class="toolbar">
      <UiSelect
        v-model="database"
        :options="databaseOptions"
        :loading="loadingCatalog"
        placeholder="选择数据库"
      />
      <UiButton size="small" :loading="loadingGrants" @click="loadGrants">刷新授权</UiButton>
    </div>
    <UiAlert v-if="isPg" type="info">
      PostgreSQL 会连接到所选数据库，只操作 <code>public</code> schema 的现有表，并为当前管理账号创建的新表设置默认权限。
    </UiAlert>
    <UiAlert v-else type="info">
      MariaDB/MySQL 的授权作用于所选数据库；下方列出该账号在服务器上的全部授权。
    </UiAlert>
    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>

    <div class="field">
      <label>权限</label>
      <div class="row">
        <UiButton size="small" @click="preset(READ)">只读</UiButton>
        <UiButton size="small" @click="preset(READ_WRITE)">读写</UiButton>
        <UiButton
          size="small"
          @click="preset(isPg ? PG_PRIVILEGES : MYSQL_PRIVILEGES)"
        >全部</UiButton>
      </div>
      <UiSelect v-model="privileges" multiple :options="privilegeOptions" placeholder="选择权限" />
    </div>
    <div class="row">
      <UiButton
        type="primary"
        :loading="busy === 'grant'"
        :disabled="!canApply || !!busy"
        @click="grant"
      >授权</UiButton>
      <span class="hint">授权是增量操作，不会移除已有权限。</span>
    </div>

    <div class="revoke">
      <label>撤权确认</label>
      <UiInput v-model="confirm" :placeholder="user.name" autocomplete="off" />
      <UiButton
        status="danger"
        :loading="busy === 'revoke'"
        :disabled="!canRevoke || !!busy"
        @click="revoke"
      >撤销所选权限</UiButton>
      <span class="hint">输入账号名确认；撤销与授权使用同一组数据库和权限。</span>
    </div>

    <div class="grants">
      <div class="hint">当前授权</div>
      <div v-if="isPg" class="hint">
        列表显示现有对象授权；默认权限会随授权写入，但不在 information_schema 中单列。
      </div>
      <div v-if="loadingGrants" class="hint">正在读取当前授权…</div>
      <div v-else-if="grants.length" class="grant-list">
        <code v-for="(g, i) in grants" :key="i">{{ describe(g) }}</code>
      </div>
      <div v-else class="hint">暂无可见授权。</div>
    </div>

    <div class="actions">
      <UiButton @click="close">关闭</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.toolbar,
.row,
.revoke,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toolbar {
  margin-bottom: var(--sp-8);
}

.toolbar > *:first-child {
  flex: 1;
  min-width: var(--size-180);
}

.field,
.revoke {
  margin-top: var(--sp-12);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.field label,
.revoke label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.revoke {
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-1);
}

.grants {
  margin-top: var(--sp-16);
}

.grant-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-8);
}

.grant-list code {
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}
</style>
