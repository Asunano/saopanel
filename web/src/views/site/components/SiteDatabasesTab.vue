<script setup lang="ts">
// The site detail database tab: association only, never database credentials.
import { onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import {
  listSiteDatabases,
  unbindSiteDatabase,
  type Site,
  type SiteDatabaseBinding,
} from '../../../api/site'
import BindSiteDatabaseDialog from './BindSiteDatabaseDialog.vue'
import CreateSiteDatabaseDialog from './CreateSiteDatabaseDialog.vue'
import { formatDate } from '../format'

const props = defineProps<{ site: Site }>()

const rows = ref<SiteDatabaseBinding[]>([])
const loading = ref(true)
const error = ref('')
const bindOpen = ref(false)
const createOpen = ref(false)
const unbindTarget = ref<SiteDatabaseBinding | null>(null)
const unbindConfirm = ref('')
const unbinding = ref(false)

const engineLabel: Record<string, string> = {
  mysql: 'MariaDB / MySQL',
  postgres: 'PostgreSQL',
}
const modeLabel: Record<string, string> = {
  managed: '面板托管',
  adopted: '宿主接管',
  readonly: '只读',
}

async function load() {
  loading.value = true
  try {
    rows.value = (await listSiteDatabases(props.site.id)).databases
    error.value = ''
  } catch (e) {
    error.value = '读取站点数据库失败，请稍后重试'
    reportError(e)
  } finally {
    loading.value = false
  }
}

function openUnbind(row: SiteDatabaseBinding) {
  unbindTarget.value = row
  unbindConfirm.value = ''
}

async function doUnbind() {
  const row = unbindTarget.value
  if (!row || unbindConfirm.value.trim() !== row.database_name) return
  unbinding.value = true
  try {
    await unbindSiteDatabase(props.site.id, row.database_id, unbindConfirm.value.trim())
    toast.success(`已解除 ${row.database_name} 与站点的关联`)
    unbindTarget.value = null
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    unbinding.value = false
  }
}

onMounted(load)
watch(() => props.site.id, load)
</script>

<template>
  <div class="tab">
    <div class="tools">
      <span class="hint">
        绑定只记录站点与数据库的关系；解绑不会删除数据库，也不会显示数据库账号密码。
      </span>
      <div class="row">
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
        <UiButton size="small" @click="createOpen = true">创建数据库并绑定</UiButton>
        <UiButton type="primary" size="small" @click="bindOpen = true">绑定已有数据库</UiButton>
      </div>
    </div>

    <div v-if="loading" class="hint">正在读取站点数据库…</div>
    <UiAlert v-else-if="error" type="warning">{{ error }}</UiAlert>
    <template v-else>
      <div class="summary">已绑定 {{ rows.length }} 个数据库</div>
      <div v-if="rows.length" class="table">
        <div class="row-item head">
          <span>数据库</span>
          <span>服务器</span>
          <span>引擎</span>
          <span>用途</span>
          <span>操作</span>
        </div>
        <div v-for="row in rows" :key="row.database_id" class="row-item">
          <span class="db">
            <strong>{{ row.database_name }}</strong>
            <span class="hint">
              字符集 {{ row.charset || '—' }} · 绑定于 {{ formatDate(row.created_at) }}
            </span>
          </span>
          <span class="db">
            <strong class="mono">{{ row.server_id }}</strong>
            <span class="hint mono">{{ row.server_listen || '—' }}</span>
          </span>
          <span class="db">
            <UiTag size="small" color="blue">{{ engineLabel[row.engine] ?? row.engine }}</UiTag>
            <span class="hint">{{ modeLabel[row.management_mode] ?? row.management_mode }}</span>
          </span>
          <span>{{ row.purpose || '—' }}</span>
          <span>
            <UiButton size="mini" type="text" status="danger" @click="openUnbind(row)">
              解绑
            </UiButton>
          </span>
        </div>
      </div>
      <div v-else class="empty">
        <p>这个站点还没有绑定数据库。</p>
        <p class="hint">可以从已有目录选择，也可以创建空库后自动绑定。</p>
      </div>
    </template>

    <BindSiteDatabaseDialog v-model:visible="bindOpen" :site-id="site.id" @bound="load" />
    <CreateSiteDatabaseDialog v-model:visible="createOpen" :site-id="site.id" @created="load" />

    <UiModal
      :visible="!!unbindTarget"
      title="解除数据库绑定"
      :width="500"
      :footer="false"
      @cancel="unbindTarget = null"
    >
      <div v-if="unbindTarget" class="form">
        <UiAlert type="warning">
          只会解除站点与 <strong>{{ unbindTarget.database_name }}</strong> 的关联；
          数据库及其中数据全部保留。
        </UiAlert>
        <UiInput v-model="unbindConfirm" :placeholder="unbindTarget.database_name" />
        <span class="hint">输入数据库名确认解绑。</span>
      </div>
      <div class="actions">
        <UiButton @click="unbindTarget = null">取消</UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="unbinding"
          :disabled="!unbindTarget || unbindConfirm.trim() !== unbindTarget.database_name"
          @click="doUnbind"
        >
          解除绑定
        </UiButton>
      </div>
    </UiModal>
  </div>
</template>

<style scoped>
.tools,
.row,
.actions,
.row-item {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.tools {
  justify-content: space-between;
  margin-bottom: var(--sp-8);
}

.summary {
  margin-bottom: var(--sp-8);
}

.table {
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
}

.row-item {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) minmax(0, 1.2fr) minmax(0, 0.8fr) auto;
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

.db {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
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
</style>
