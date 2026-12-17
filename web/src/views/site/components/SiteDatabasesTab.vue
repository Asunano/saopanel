<script setup lang="ts">
// The site detail database tab: association only, never database credentials.
// A v1 binding is the link row (site, database, server, purpose, created_at),
// so the table shows the two ids it was given: the schema name and engine live
// on the database page, not in the link.
import { onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiEmpty,
  UiInput,
  UiModal,
  UiTable,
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

// A v1 binding is the link row only: the database id, the server id, the
// optional purpose and when the link was made. The engine and the schema name
// belong to the database page's catalogue, not to this link.
const columns = [
  { title: '数据库', dataIndex: 'database_id', slotName: 'database' },
  { title: '服务器', dataIndex: 'server_id', slotName: 'server' },
  { title: '用途', dataIndex: 'purpose', slotName: 'purpose' },
  { title: '操作', slotName: 'actions', width: 96 },
]

const rows = ref<SiteDatabaseBinding[]>([])
const loading = ref(true)
const error = ref('')
const bindOpen = ref(false)
const createOpen = ref(false)
const unbindTarget = ref<SiteDatabaseBinding | null>(null)
const unbindConfirm = ref('')
const unbinding = ref(false)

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
  // v1's confirm is the database id, not a schema name: the binding row is the
  // link and does not carry the name.
  if (!row || unbindConfirm.value.trim() !== row.database_id) return
  unbinding.value = true
  try {
    await unbindSiteDatabase(props.site.id, row.database_id, unbindConfirm.value.trim())
    toast.success(`已解除 ${row.database_id} 与站点的关联`)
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
        绑定只记录站点与数据库的关联；库名与引擎在数据库页查看，解绑不会删除数据库。
      </span>
      <div class="row">
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
        <UiButton size="small" @click="createOpen = true">创建数据库并绑定</UiButton>
        <UiButton type="primary" size="small" @click="bindOpen = true">绑定已有数据库</UiButton>
      </div>
    </div>

    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
    <UiTable
      :columns="columns"
      :data="rows"
      :loading="loading"
      row-key="database_id"
      :pagination="false"
      size="small"
      stripe
    >
      <template #empty>
        <UiEmpty description="这个站点还没有绑定数据库">
          <p class="hint">可以从已有目录选择，也可以创建空库后自动绑定。</p>
        </UiEmpty>
      </template>
      <template #database="{ record }">
        <div class="stack">
          <strong class="mono">{{ record.database_id }}</strong>
          <span class="hint">绑定于 {{ formatDate(record.created_at) }}</span>
        </div>
      </template>
      <template #server="{ record }">
        <strong class="mono">{{ record.server_id }}</strong>
      </template>
      <template #purpose="{ record }">
        <span>{{ record.purpose || '—' }}</span>
      </template>
      <template #actions="{ record }">
        <UiButton size="mini" type="text" status="danger" @click="openUnbind(record)">
          解绑
        </UiButton>
      </template>
    </UiTable>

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
          只会解除站点与 <strong>{{ unbindTarget.database_id }}</strong> 的关联；
          数据库及其中数据全部保留。
        </UiAlert>
        <div class="field">
          <label for="site-db-unbind-confirm">输入数据库 ID 确认</label>
          <UiInput
            id="site-db-unbind-confirm"
            v-model="unbindConfirm"
            :placeholder="unbindTarget.database_id"
            aria-label="输入数据库 ID 确认解绑"
          />
          <span class="hint">输入数据库 ID 确认解绑。</span>
        </div>
      </div>
      <div class="actions">
        <UiButton @click="unbindTarget = null">取消</UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="unbinding"
          :disabled="!unbindTarget || unbindConfirm.trim() !== unbindTarget.database_id"
          @click="doUnbind"
        >
          解除绑定
        </UiButton>
      </div>
    </UiModal>
  </div>
</template>

<style scoped>
/* The table is Arco's own: header, rows, borders and the loading overlay all
   come from UiTable. Only the toolbar, the two-line ids inside a cell and the
   modal body are laid out here. */
.tab {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.tools,
.row,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.tools {
  justify-content: space-between;
}

.stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.form,
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.field {
  gap: var(--sp-4);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}
</style>
