<script setup lang="ts">
// Manage saved remote Redis connections. Passwords are write-only: the list
// only reports has_password, adding PING-tests the target, and there is no edit
// flow (delete and re-add instead). Failures are reported as toasts.
import { computed, ref, watch } from 'vue'
import {
  createRedisConnection,
  deleteRedisConnection,
  listRedisConnections,
  type RedisConnection,
} from '../../../../api/redis'
import { describeApiError } from '../../../../errors'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiModal,
  UiPopconfirm,
  UiSpin,
  UiTag,
  toast,
} from '../../../../components/ui'

const props = defineProps<{ visible: boolean; selected: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'select', id: string): void
  (e: 'update:connections', connections: RedisConnection[]): void
}>()

const connections = ref<RedisConnection[]>([])
const loading = ref(false)
const loadFailed = ref(false)
const deleting = ref('')
const submitting = ref(false)
const connId = ref('')
const connName = ref('')
const connHost = ref('')
const connPort = ref('6379')
const connPassword = ref('')
let loadToken = 0

const idIssue = computed(() => {
  const id = connId.value.trim()
  if (!id) return '请输入连接 ID'
  if (!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(id)) {
    return 'ID 仅支持小写字母、数字、_、-，以字母或数字开头，最长 32 位'
  }
  if (id === 'local') return 'ID 不能为 local'
  return ''
})
const nameIssue = computed(() => (connName.value.trim() ? '' : '请输入名称'))
const hostIssue = computed(() => {
  const host = connHost.value.trim()
  if (!host) return '请输入主机地址'
  if (/\s/.test(host) || host.includes('://') || host.includes('/')) {
    return '主机只填 IP 或域名，不含协议、路径或空格'
  }
  return ''
})
const portIssue = computed(() => {
  const raw = connPort.value.trim()
  if (!/^\d+$/.test(raw)) return '端口需为 1 到 65535 的数字'
  const port = Number(raw)
  if (port < 1 || port > 65535) return '端口需为 1 到 65535 的数字'
  return ''
})
const formHint = computed(
  () => idIssue.value || nameIssue.value || hostIssue.value || portIssue.value,
)
const canSubmit = computed(() => !submitting.value && !formHint.value)

function resetForm() {
  connId.value = ''
  connName.value = ''
  connHost.value = ''
  connPort.value = '6379'
  connPassword.value = ''
}

async function load() {
  const current = ++loadToken
  loading.value = true
  try {
    const result = await listRedisConnections()
    if (current !== loadToken) return
    connections.value = result.connections ?? []
    loadFailed.value = false
    emit('update:connections', connections.value)
  } catch (e) {
    if (current !== loadToken) return
    loadFailed.value = true
    toast.error(`读取远程数据库失败：${describeApiError(e)}`)
  } finally {
    if (current === loadToken) loading.value = false
  }
}

watch(
  () => props.visible,
  (open) => {
    if (!open) {
      loadToken += 1
      return
    }
    resetForm()
    void load()
  },
  { immediate: true },
)

function close() {
  if (submitting.value || deleting.value) return
  emit('update:visible', false)
}

function useConnection(row: RedisConnection) {
  emit('select', row.id)
  emit('update:visible', false)
}

async function add() {
  if (!canSubmit.value) return
  submitting.value = true
  try {
    const id = connId.value.trim()
    const name = connName.value.trim()
    const host = connHost.value.trim()
    const port = Number(connPort.value.trim())
    const password = connPassword.value
    await createRedisConnection({
      id,
      name,
      host,
      port,
      ...(password ? { password } : {}),
    })
    toast.success(`远程数据库已添加：${name}`)
    resetForm()
    await load()
  } catch (e) {
    toast.error(`添加远程数据库失败：${describeApiError(e)}`)
  } finally {
    submitting.value = false
  }
}

async function remove(row: RedisConnection) {
  if (deleting.value) return
  deleting.value = row.id
  try {
    await deleteRedisConnection(row.id)
    toast.success(`已删除远程数据库：${row.name}`)
    if (props.selected === row.id) emit('select', '')
    await load()
  } catch (e) {
    toast.error(`删除远程数据库失败：${describeApiError(e)}`)
  } finally {
    deleting.value = ''
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="远程数据库"
    :width="720"
    :footer="false"
    :mask-closable="!submitting && !deleting"
    @cancel="close"
  >
    <div class="dialog-body">
      <UiAlert type="info">
        配置需要管理的远程 Redis 服务器（当前面板本机 Redis 始终可用）；添加时会先测试连通性与认证。
      </UiAlert>

      <section class="section" aria-label="已配置的远程连接">
        <header class="section-head">
          <strong>已有连接</strong>
          <UiButton
            size="small"
            :loading="loading"
            :disabled="submitting || !!deleting"
            @click="load"
          >
            刷新
          </UiButton>
        </header>

        <UiSpin v-if="loading && !connections.length" tip="正在读取远程连接…" />
        <div v-else-if="loadFailed && !connections.length" class="placeholder">
          <p class="hint">读取远程连接失败。</p>
          <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
        </div>
        <p v-else-if="!connections.length" class="hint">还没有配置远程数据库。</p>
        <ul v-else class="connections">
          <li v-for="row in connections" :key="row.id" class="connection-row">
            <div class="conn-main">
              <strong class="conn-name">{{ row.name }}</strong>
              <span class="hint mono">{{ `${row.host}:${row.port}` }}</span>
              <UiTag size="small" :color="row.has_password ? 'green' : 'gray'">
                {{ row.has_password ? '已设置密码' : '无密码' }}
              </UiTag>
              <span class="hint">ID {{ row.id }}</span>
            </div>
            <div class="conn-actions">
              <UiButton
                size="small"
                type="primary"
                :disabled="submitting || !!deleting"
                @click="useConnection(row)"
              >
                使用
              </UiButton>
              <UiPopconfirm :content="`删除远程连接 ${row.name}？`" @ok="remove(row)">
                <UiButton
                  size="small"
                  status="danger"
                  :loading="deleting === row.id"
                >
                  删除
                </UiButton>
              </UiPopconfirm>
            </div>
          </li>
        </ul>
      </section>

      <section class="section" aria-label="添加远程连接">
        <strong>添加远程连接</strong>
        <form class="form" @submit.prevent="add">
          <div class="grid">
            <label class="field">
              <span>ID</span>
              <UiInput
                v-model="connId"
                placeholder="例如 prod-cache"
                autocomplete="off"
                :disabled="submitting"
              />
              <span class="hint">小写字母、数字、_、-，最长 32 位，不能为 local。</span>
            </label>
            <label class="field">
              <span>名称</span>
              <UiInput
                v-model="connName"
                placeholder="例如 生产缓存"
                autocomplete="off"
                :disabled="submitting"
              />
            </label>
            <label class="field">
              <span>主机</span>
              <UiInput
                v-model="connHost"
                placeholder="IP 或域名"
                autocomplete="off"
                :disabled="submitting"
              />
            </label>
            <label class="field">
              <span>端口</span>
              <UiInput
                v-model="connPort"
                placeholder="6379"
                autocomplete="off"
                :disabled="submitting"
              />
            </label>
          </div>
          <label class="field">
            <span>密码（可选）</span>
            <UiInputPassword
              v-model="connPassword"
              placeholder="未设置可留空"
              autocomplete="new-password"
              :disabled="submitting"
            />
            <span class="hint">密码只提交一次，保存后不会回显。</span>
          </label>
          <p v-if="formHint" class="hint">{{ formHint }}</p>
          <div class="actions">
            <UiButton :disabled="submitting" @click="close">取消</UiButton>
            <UiButton
              type="primary"
              html-type="submit"
              :loading="submitting"
              :disabled="!canSubmit"
            >
              添加
            </UiButton>
          </div>
        </form>
      </section>
    </div>
  </UiModal>
</template>

<style scoped>
.dialog-body,
.section,
.form,
.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.section {
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
}

.section-head,
.connection-row,
.conn-main,
.conn-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  min-width: 0;
}

.section-head,
.connection-row {
  justify-content: space-between;
}

.connection-row {
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.conn-actions {
  gap: var(--sp-4);
}

.connections {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.conn-name {
  overflow-wrap: anywhere;
}

.placeholder {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(var(--size-220), 1fr));
  gap: var(--sp-12);
  min-width: 0;
}

.field {
  gap: var(--sp-4);
  color: var(--color-text-2);
  font-size: var(--fs-body);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
}
</style>
