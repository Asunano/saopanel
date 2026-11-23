<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiEmpty,
  UiInput,
  UiModal,
  UiPopconfirm,
  UiTable,
  UiTag,
  toast,
} from '../../../components/ui'
import {
  cloneSiteBackup,
  createSiteBackup,
  deleteSiteBackup,
  listSiteBackups,
  restoreSiteBackup,
  SiteError,
  type Site,
  type SiteBackupMeta,
  type SiteBackupState,
} from '../../../api/site'
import { formatDate } from '../format'

const props = defineProps<{ site: Site }>()
const emit = defineEmits<{
  (e: 'restored', site: Site): void
  (e: 'cloned', site: Site): void
}>()

const backups = ref<SiteBackupMeta[]>([])
const loading = ref(true)
const busy = ref('')
const error = ref('')
const restoreOpen = ref(false)
const restoreTarget = ref<SiteBackupMeta | null>(null)
const restoreConfirm = ref('')
const restoreError = ref('')
const cloneOpen = ref(false)
const cloneTarget = ref<SiteBackupMeta | null>(null)
const cloneID = ref('')
const cloneName = ref('')
const cloneDomains = ref('')
const cloneRoot = ref('')
const cloneError = ref('')

const columns = [
  { title: '创建时间', dataIndex: 'created_at', slotName: 'created' },
  { title: '状态', dataIndex: 'state', slotName: 'state' },
  { title: '大小', dataIndex: 'size_bytes', slotName: 'size' },
  { title: '文件', dataIndex: 'files_count', slotName: 'files' },
  { title: '校验', dataIndex: 'sha256', slotName: 'sha' },
  { title: '操作', slotName: 'actions' },
]

const stateText: Record<SiteBackupState, string> = {
  creating: '创建中',
  ready: '可恢复',
  failed: '失败',
  deleted: '已删除',
}

const stateColor: Record<SiteBackupState, string> = {
  creating: 'orange',
  ready: 'green',
  failed: 'red',
  deleted: 'gray',
}

function backupState(record: SiteBackupMeta): SiteBackupState {
  return record.state
}

function bytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  if (value < 1024 * 1024 * 1024) return `${(value / (1024 * 1024)).toFixed(1)} MiB`
  return `${(value / (1024 * 1024 * 1024)).toFixed(1)} GiB`
}

async function load() {
  loading.value = true
  try {
    backups.value = (await listSiteBackups(props.site.id)).backups
    error.value = ''
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
}

async function create() {
  busy.value = 'create'
  error.value = ''
  try {
    await createSiteBackup(props.site.id)
    toast.success('备份已创建')
    await load()
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

function openRestore(row: SiteBackupMeta) {
  restoreTarget.value = row
  restoreConfirm.value = ''
  restoreError.value = ''
  restoreOpen.value = true
}

async function restore() {
  if (!restoreTarget.value) return
  if (restoreConfirm.value.trim() !== props.site.id) {
    restoreError.value = 'confirm_required: 请输入当前站点 ID'
    return
  }
  busy.value = 'restore'
  try {
    const res = await restoreSiteBackup(restoreTarget.value.id, restoreConfirm.value.trim())
    toast.success('站点已恢复，配置写入新版本')
    restoreOpen.value = false
    emit('restored', res.site)
    await load()
  } catch (e) {
    restoreError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

function openClone(row: SiteBackupMeta) {
  cloneTarget.value = row
  cloneID.value = ''
  cloneName.value = ''
  cloneDomains.value = ''
  cloneRoot.value = ''
  cloneError.value = ''
  cloneOpen.value = true
}

async function clone() {
  if (!cloneTarget.value) return
  const domains = cloneDomains.value.split(/[\s,]+/).map((v) => v.trim()).filter(Boolean)
  if (!cloneID.value.trim() || domains.length === 0) {
    cloneError.value = '克隆必须手输新站点 ID 和至少一个新域名'
    return
  }
  busy.value = 'clone'
  try {
    const res = await cloneSiteBackup(cloneTarget.value.id, {
      id: cloneID.value.trim(),
      name: cloneName.value.trim() || undefined,
      domains,
      root: cloneRoot.value.trim() || undefined,
    })
    toast.success(`已克隆为 ${res.site.id}`)
    cloneOpen.value = false
    emit('cloned', res.site)
    await load()
  } catch (e) {
    cloneError.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

async function remove(row: SiteBackupMeta) {
  busy.value = row.id
  try {
    await deleteSiteBackup(row.id)
    toast.success('备份已删除')
    await load()
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

onMounted(load)
watch(() => props.site.id, load)
</script>

<template>
  <div class="backups">
    <p v-if="error" class="error">{{ error }}</p>
    <UiAlert type="info">
      备份包含站点配置与 <code>{{ site.root }}</code> 下的文件；数据库备份暂不可用。
      恢复会先 staging 校验，再走六步配置变更；克隆必须使用新 ID 和新域名。
    </UiAlert>

    <div class="toolbar">
      <UiButton type="primary" :loading="busy === 'create'" @click="create">创建备份</UiButton>
      <UiButton :loading="loading" @click="load">刷新</UiButton>
      <span class="hint">默认保留 7 份，备份文件在本机 data/backups。</span>
    </div>

    <UiTable
      :columns="columns"
      :data="backups"
      :loading="loading"
      row-key="id"
      :pagination="false"
      :bordered="false"
      stripe
    >
      <template #empty>
        <UiEmpty description="还没有备份" />
      </template>
      <template #created="{ record }">
        <div class="stack">
          <span>{{ formatDate(record.created_at) }}</span>
          <span class="hint">{{ record.tool || 'site.backup' }} · {{ record.actor || 'panel' }}</span>
        </div>
      </template>
      <template #state="{ record }">
        <UiTag :color="stateColor[backupState(record)]" size="small">
          {{ stateText[backupState(record)] }}
        </UiTag>
        <span v-if="record.message" class="hint">{{ record.message }}</span>
      </template>
      <template #size="{ record }">
        <span>{{ bytes(record.size_bytes) }}</span>
      </template>
      <template #files="{ record }">
        <span>{{ record.files_count }}</span>
      </template>
      <template #sha="{ record }">
        <code class="sha" :title="record.sha256">{{ record.sha256.slice(0, 12) || '—' }}</code>
      </template>
      <template #actions="{ record }">
        <UiButton
          size="small"
          type="primary"
          :disabled="record.state !== 'ready'"
          @click="openRestore(record)"
        >
          恢复
        </UiButton>
        <UiButton
          size="small"
          :disabled="record.state !== 'ready'"
          @click="openClone(record)"
        >
          克隆
        </UiButton>
        <UiPopconfirm content="永久删除这份备份？" @ok="remove(record)">
          <UiButton
            size="small"
            status="danger"
            :loading="busy === record.id"
            :disabled="record.state === 'creating'"
          >
            删除
          </UiButton>
        </UiPopconfirm>
      </template>
    </UiTable>

    <UiModal
      :visible="restoreOpen"
      title="恢复备份"
      :width="520"
      :footer="false"
      @cancel="restoreOpen = false"
    >
      <div class="dialog">
        <UiAlert type="warning">
          恢复会用备份里的配置和文件覆盖当前站点。请输入站点 ID
          <code>{{ site.id }}</code> 确认。
        </UiAlert>
        <UiInput v-model="restoreConfirm" :placeholder="site.id" />
        <p v-if="restoreError" class="error">{{ restoreError }}</p>
        <div class="row actions">
          <UiButton @click="restoreOpen = false">取消</UiButton>
          <UiButton type="primary" :loading="busy === 'restore'" @click="restore">确认恢复</UiButton>
        </div>
      </div>
    </UiModal>

    <UiModal
      :visible="cloneOpen"
      title="克隆备份"
      :width="560"
      :footer="false"
      @cancel="cloneOpen = false"
    >
      <div class="dialog">
        <UiAlert type="info">
          克隆只支持同节点；目标 ID 和域名必须重新输入，root 默认取
          <code>/www/&lt;新 ID&gt;</code>。
        </UiAlert>
        <label class="field">
          <span>新站点 ID</span>
          <UiInput v-model="cloneID" placeholder="例如 blog-copy" />
        </label>
        <label class="field">
          <span>名称（可选）</span>
          <UiInput v-model="cloneName" placeholder="例如 Blog Copy" />
        </label>
        <label class="field">
          <span>新域名（空格或逗号分隔）</span>
          <UiInput v-model="cloneDomains" placeholder="copy.example.com" />
        </label>
        <label class="field">
          <span>根目录（可选）</span>
          <UiInput v-model="cloneRoot" :placeholder="`/www/${cloneID || '<新 ID>'}`" />
        </label>
        <p v-if="cloneError" class="error">{{ cloneError }}</p>
        <div class="row actions">
          <UiButton @click="cloneOpen = false">取消</UiButton>
          <UiButton type="primary" :loading="busy === 'clone'" @click="clone">确认克隆</UiButton>
        </div>
      </div>
    </UiModal>
  </div>
</template>

<style scoped>
.backups {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.toolbar,
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
}

.stack,
.dialog,
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.dialog {
  gap: var(--sp-12);
}

.hint,
.error {
  margin: 0;
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
}

.error {
  color: rgb(var(--danger-6));
}

.sha {
  font-size: var(--fs-hint);
}
</style>
