<script setup lang="ts">
// The server-first section: the app store's MariaDB/PostgreSQL are discovered
// by the API and opened here. The legacy read-only source registry stays below
// this component; server details and account actions live in focused panels.
import { computed, onMounted, ref } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiModal,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import {
  listDatabaseServers,
  unregisterDatabaseServer,
  type DatabaseServer,
} from '../../../api/database'
import ServerAdoptDialog from './ServerAdoptDialog.vue'
import ServerDatabasePanel from './ServerDatabasePanel.vue'
import ServerUsersPanel from './ServerUsersPanel.vue'

type DetailTab = 'databases' | 'users'

const servers = ref<DatabaseServer[]>([])
const loading = ref(true)
const error = ref('')
const detailOpen = ref(false)
const detailTab = ref<DetailTab>('databases')
const selected = ref<DatabaseServer | null>(null)
const adoptOpen = ref(false)
const unregisterOpen = ref(false)
const unregisterTarget = ref<DatabaseServer | null>(null)
const unregisterConfirm = ref('')
const unregisterBusy = ref(false)

const engineLabel: Record<string, string> = {
  mysql: 'MariaDB / MySQL',
  postgres: 'PostgreSQL',
}

const modeLabel: Record<string, string> = {
  managed: '面板托管',
  adopted: '宿主接管',
  readonly: '只读',
}

async function refresh() {
  loading.value = true
  try {
    const res = await listDatabaseServers()
    servers.value = res.servers
    error.value = ''
  } catch (e) {
    error.value = '读取数据库服务器失败；已安装的 MariaDB/PostgreSQL 会在刷新后自动登记。'
    reportError(e)
  } finally {
    loading.value = false
  }
}

function openDetails(server: DatabaseServer) {
  selected.value = server
  detailTab.value = 'databases'
  detailOpen.value = true
}

async function onAdopted(server: DatabaseServer) {
  adoptOpen.value = false
  await refresh()
  openDetails(server)
}

function stateColor(state: string): string {
  if (state === 'running') return 'green'
  if (state === 'degraded') return 'orange'
  return 'gray'
}

function stateLabel(state: string): string {
  if (state === 'running') return '运行中'
  if (state === 'degraded') return '连接异常'
  return '未知'
}

function canManage(server: DatabaseServer): boolean {
  return (
    server.management_mode !== 'readonly' &&
    (server.auth_mode === 'socket' || server.has_admin_secret)
  )
}

function authLabel(server: DatabaseServer): string {
  if (server.auth_mode === 'socket') return '本机 socket 认证'
  return server.has_admin_secret ? '管理凭据已就绪' : '缺少管理凭据'
}

const canConfirmUnregister = computed(() => {
  const target = unregisterTarget.value
  return !!target && !unregisterBusy.value && unregisterConfirm.value.trim() === target.id
})

function openUnregister(server: DatabaseServer) {
  unregisterTarget.value = server
  unregisterConfirm.value = ''
  unregisterOpen.value = true
}

function closeUnregister() {
  if (unregisterBusy.value) return
  unregisterOpen.value = false
  unregisterConfirm.value = ''
  unregisterTarget.value = null
}

async function submitUnregister() {
  const target = unregisterTarget.value
  if (!target || unregisterConfirm.value.trim() !== target.id) return
  unregisterBusy.value = true
  try {
    const result = await unregisterDatabaseServer(target.id, target.id)
    toast.success(`已解除纳管服务器 ${target.id}`)
    if (result.warnings.length) toast.warning(result.warnings.join('；'))
    if (selected.value?.id === target.id) {
      selected.value = null
      detailOpen.value = false
    }
    unregisterOpen.value = false
    unregisterConfirm.value = ''
    unregisterTarget.value = null
    await refresh()
  } catch (e) {
    reportError(e)
  } finally {
    unregisterBusy.value = false
  }
}

onMounted(refresh)
</script>

<template>
  <UiCard :bordered="false" title="数据库服务器">
    <div class="server-tools">
      <span class="hint">
        面板安装的 MariaDB / PostgreSQL 会自动登记为托管服务器；创建、删除数据库与账号由当前管理员直接执行。
      </span>
      <div class="server-actions">
        <UiButton type="primary" size="small" @click="adoptOpen = true">纳管已有服务器</UiButton>
        <UiButton size="small" :loading="loading" @click="refresh">刷新服务器</UiButton>
      </div>
    </div>

    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
    <div v-if="loading" class="hint">正在发现本机数据库服务…</div>
    <div v-else-if="!servers.length" class="empty">
      <p>还没有可管理的数据库服务器。</p>
      <p class="hint">
        可以从应用商店安装 MariaDB 或 PostgreSQL，也可以纳管已有服务器或登记只读服务器。
      </p>
    </div>
    <div v-else class="server-grid">
      <article v-for="server in servers" :key="server.id" class="server-card">
        <div class="server-head">
          <div>
            <strong>{{ engineLabel[server.engine] ?? server.engine }}</strong>
            <UiTag size="small" color="blue">{{ modeLabel[server.management_mode] ?? server.management_mode }}</UiTag>
          </div>
          <UiTag size="small" :color="stateColor(server.state)">{{ stateLabel(server.state) }}</UiTag>
        </div>
        <div class="server-meta mono">{{ server.listen || '未报告监听地址' }}</div>
        <div class="server-meta">
          应用 {{ server.app_id || '—' }} · {{ authLabel(server) }}
          <span v-if="server.version"> · {{ server.version }}</span>
        </div>
        <div class="server-actions">
          <UiButton type="primary" size="small" @click="openDetails(server)">管理服务器</UiButton>
          <UiButton
            v-if="server.management_mode !== 'managed'"
            status="danger"
            size="small"
            @click="openUnregister(server)"
          >
            解除纳管
          </UiButton>
          <span v-if="!canManage(server)" class="hint">只读或缺少管理凭据</span>
        </div>
      </article>
    </div>
  </UiCard>

  <ServerAdoptDialog v-model:visible="adoptOpen" @adopted="onAdopted" />

  <UiModal
    :visible="unregisterOpen"
    title="解除纳管数据库服务器"
    :width="560"
    :footer="false"
    @cancel="closeUnregister"
  >
    <UiAlert type="warning">
      不会停止或删除数据库服务、真实数据库或备份文件；只移除面板登记、数据库目录和备份记录；若仍有站点绑定会被拒绝。
    </UiAlert>

    <div class="field">
      <label>输入服务器 ID 确认</label>
      <UiInput
        v-model="unregisterConfirm"
        :placeholder="unregisterTarget?.id ?? '服务器 ID'"
        autocomplete="off"
      />
      <span class="hint">
        当前服务器：<span class="mono">{{ unregisterTarget?.id }}</span>。
        备份文件会保留在 state/backups/databases/{{ unregisterTarget?.id }}。
      </span>
    </div>

    <div class="modal-actions">
      <UiButton :disabled="unregisterBusy" @click="closeUnregister">取消</UiButton>
      <UiButton
        status="danger"
        :loading="unregisterBusy"
        :disabled="!canConfirmUnregister"
        @click="submitUnregister"
      >
        确认解除
      </UiButton>
    </div>
  </UiModal>

  <UiModal
    :visible="detailOpen"
    :title="selected ? `服务器管理 · ${engineLabel[selected.engine] ?? selected.engine}` : '服务器管理'"
    :width="760"
    :footer="false"
    @cancel="detailOpen = false"
  >
    <div class="detail-toolbar">
      <div class="detail-tabs">
        <UiButton
          size="small"
          :type="detailTab === 'databases' ? 'primary' : 'secondary'"
          @click="detailTab = 'databases'"
        >
          数据库
        </UiButton>
        <UiButton
          size="small"
          :type="detailTab === 'users' ? 'primary' : 'secondary'"
          @click="detailTab = 'users'"
        >
          账号
        </UiButton>
      </div>
      <span class="hint">{{ selected?.node_id === 'local' ? '本机服务器' : selected?.node_id }}</span>
    </div>

    <ServerDatabasePanel v-if="selected && detailTab === 'databases'" :server="selected" />
    <ServerUsersPanel v-else-if="selected" :server="selected" />

    <div class="modal-actions">
      <UiButton @click="detailOpen = false">关闭</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.server-tools,
.detail-toolbar,
.server-head,
.server-actions,
.modal-actions,
.detail-tabs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.server-tools,
.detail-toolbar,
.server-head {
  justify-content: space-between;
}

.server-tools {
  margin-bottom: var(--sp-12);
}

.detail-toolbar {
  margin-bottom: var(--sp-12);
}

.detail-tabs {
  gap: var(--sp-4);
}

.server-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: var(--sp-12);
}

.server-card {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-8);
  background: var(--color-fill-1);
}

.server-meta,
.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.empty {
  padding: var(--sp-12) 0;
  color: var(--color-text-2);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-12);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.modal-actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}
</style>
