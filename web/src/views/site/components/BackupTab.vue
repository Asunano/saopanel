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
  reportError, toast,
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
} from '../../../api/site'
import { formatDate } from '../format'
import BackupCreateDialog from './BackupCreateDialog.vue'
import {
  backupState,
  backupStateColor as stateColor,
  backupStateText as stateText,
  formatBytes as bytes,
  restoreWarning,
} from './backupFormat'
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{
  (e: 'restored', site: Site): void
  (e: 'cloned', site: Site): void
}>()

const backups = ref<SiteBackupMeta[]>([])
const loading = ref(true)
const busy = ref('')
const createOpen = ref(false)
const includeDB = ref(false)
const createError = ref('')
const restoreOpen = ref(false)
const restoreTarget = ref<SiteBackupMeta | null>(null)
const restoreConfirm = ref('')
const restoreError = ref('')
const restoreResultWarning = ref('')
const cloneOpen = ref(false)
const cloneTarget = ref<SiteBackupMeta | null>(null)
const cloneID = ref('')
const cloneName = ref('')
const cloneDomains = ref('')
const cloneRoot = ref('')
const cloneError = ref('')

function errorText(e: unknown): string {
  return e instanceof SiteError ? `${e.code}: ${e.message}` : e instanceof Error ? e.message : String(e)
}

const columns = [
  { title: '创建时间', dataIndex: 'created_at', slotName: 'created' },
  { title: '状态', dataIndex: 'state', slotName: 'state' },
  { title: '大小', dataIndex: 'size_bytes', slotName: 'size' },
  { title: '文件', dataIndex: 'files_count', slotName: 'files' },
  { title: '数据库', slotName: 'databases' },
  { title: '校验', dataIndex: 'sha256', slotName: 'sha' },
  { title: '操作', slotName: 'actions' },
]

async function load() {
  loading.value = true
  try {
    backups.value = (await listSiteBackups(props.site.id)).backups
    } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  includeDB.value = false
  createError.value = ''
  createOpen.value = true
}

async function create() {
  busy.value = 'create'
  try {
    const res = await createSiteBackup(props.site.id, includeDB.value)
    toast.success(res.backup.db_included ? '备份已创建，包含数据库' : '备份已创建')
    createOpen.value = false
    await load()
  } catch (e) {
    createError.value = reportError(e)
  } finally {
    busy.value = ''
  }
}

function openRestore(row: SiteBackupMeta) {
  restoreTarget.value = row
  restoreConfirm.value = ''
  restoreError.value = ''
  restoreResultWarning.value = ''
  restoreOpen.value = true
}

async function restore() {
  if (!restoreTarget.value) return
  restoreError.value = ''
  if (restoreConfirm.value.trim() !== restoreTarget.value.id) {
    restoreError.value = 'confirm_required: 请输入这份备份的 ID'
    return
  }
  busy.value = 'restore'
  try {
    const res = await restoreSiteBackup(props.site.id, restoreTarget.value.id, restoreConfirm.value.trim())
    if (res.state === 'partial') {
      restoreResultWarning.value = restoreWarning(res)
      toast.warning('恢复为部分成功，请查看数据库状态')
      await load()
      return
    }
    if (res.warnings?.length) {
      toast.warning(`站点已恢复；${res.warnings.join('；')}`)
    } else {
      toast.success('站点已恢复，配置写入新版本')
    }
    restoreOpen.value = false
    emit('restored', res.site)
    await load()
  } catch (e) {
    restoreError.value = errorText(e)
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
  cloneError.value = ''
  const domains = cloneDomains.value.split(/[\s,]+/).map((v) => v.trim()).filter(Boolean)
  if (!cloneID.value.trim() || domains.length === 0) {
    cloneError.value = '克隆必须手输新站点 ID 和至少一个新域名'
    return
  }
  busy.value = 'clone'
  try {
    const res = await cloneSiteBackup(props.site.id, cloneTarget.value.id, {
      id: cloneID.value.trim(),
      name: cloneName.value.trim() || undefined,
      domains,
      root: cloneRoot.value.trim() || undefined,
    })
    if (res.warnings?.length) {
      toast.warning(`${res.site.id} 已创建；${res.warnings.join('；')}`)
    } else {
      toast.success(`已克隆为 ${res.site.id}`)
    }
    cloneOpen.value = false
    emit('cloned', res.site)
    await load()
  } catch (e) {
    cloneError.value = errorText(e)
  } finally {
    busy.value = ''
  }
}

async function remove(row: SiteBackupMeta) {
  busy.value = row.id
  try {
    await deleteSiteBackup(props.site.id, row.id)
    toast.success('备份已删除')
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

onMounted(load)
watch(() => props.site.id, load)
</script>

<template>
  <div class="backups">
    <UiAlert type="info">
      备份包含站点配置与 <code>{{ site.root }}</code> 下的文件，可选择同时导出已绑定的数据库。
      恢复会先 staging 校验，再走六步配置变更；克隆只复制文件与配置，不会导入数据库。
    </UiAlert>

    <div class="toolbar">
      <UiButton type="primary" :loading="busy === 'create'" @click="openCreate">创建备份</UiButton>
      <UiButton :loading="loading" @click="load">刷新</UiButton>
      <span class="hint">默认保留 7 份，备份文件在本机 data/backups。</span>
    </div>

    <UiTable
      :columns="columns"
      :data="backups"
      :loading="loading"
      row-key="id"
      :pagination="false"
      size="small"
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
      <template #databases="{ record }">
        <div v-if="record.db_included && record.databases?.length" class="stack">
          <span v-for="db in record.databases" :key="`${db.server_id}:${db.database_name}`">
            {{ db.server_id }}:{{ db.database_name }} · {{ bytes(db.size_bytes) }}
          </span>
        </div>
        <span v-else class="hint">未包含</span>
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
    <BackupCreateDialog
      v-model:includeDB="includeDB"
      :visible="createOpen"
      :busy="busy === 'create'"
      :error="createError"
      @cancel="createOpen = false"
      @create="create"
    />
    <UiModal
      :visible="restoreOpen"
      title="恢复备份"
      :width="520"
      :footer="false"
      @cancel="restoreOpen = false"
    >
      <div class="dialog">
        <UiAlert type="warning">
          恢复会用备份里的配置和文件覆盖当前站点。请输入这份备份的 ID
          <code>{{ restoreTarget?.id }}</code> 确认。
        </UiAlert>
        <UiAlert v-if="restoreTarget?.databases?.length" type="warning">
          将覆盖以下数据库：
          <span
            v-for="db in restoreTarget.databases"
            :key="`${db.server_id}:${db.database_name}`"
            class="db-risk"
          >
            {{ db.server_id }}:{{ db.database_name }}
          </span>
          每个库导入前会创建安全 dump；任一库失败时站点文件不会被替换。
        </UiAlert>
        <UiAlert v-if="restoreResultWarning" type="warning">{{ restoreResultWarning }}</UiAlert>
        <UiAlert v-if="restoreError" type="error" title="恢复失败" role="alert">
          {{ restoreError }}
        </UiAlert>
        <div class="field">
          <label for="site-backup-restore-confirm">输入备份 ID 确认恢复</label>
          <UiInput
            id="site-backup-restore-confirm"
            v-model="restoreConfirm"
            :placeholder="restoreTarget?.id || ''"
            aria-label="输入备份 ID 确认恢复"
          />
        </div>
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
        <UiAlert v-if="cloneTarget?.db_included" type="warning">
          这份备份包含 {{ cloneTarget.databases?.length || 0 }} 个数据库 dump；克隆只复制文件与配置，
          不会导入数据库，也不会覆盖同名库。
        </UiAlert>
        <UiAlert v-if="cloneError" type="error" title="克隆失败" role="alert">
          {{ cloneError }}
        </UiAlert>
        <div class="field">
          <label for="site-backup-clone-id">新站点 ID</label>
          <UiInput id="site-backup-clone-id" v-model="cloneID" placeholder="例如 blog-copy" aria-label="新站点 ID" />
        </div>
        <div class="field">
          <label for="site-backup-clone-name">名称（可选）</label>
          <UiInput id="site-backup-clone-name" v-model="cloneName" placeholder="例如 Blog Copy" aria-label="名称（可选）" />
        </div>
        <div class="field">
          <label for="site-backup-clone-domains">新域名（空格或逗号分隔）</label>
          <UiInput id="site-backup-clone-domains" v-model="cloneDomains" placeholder="copy.example.com" aria-label="新域名" />
        </div>
        <div class="field">
          <label for="site-backup-clone-root">根目录（可选）</label>
          <UiInput id="site-backup-clone-root" v-model="cloneRoot" :placeholder="`/www/${cloneID || '<新 ID>'}`" aria-label="根目录（可选）" />
        </div>
        <div class="row actions">
          <UiButton @click="cloneOpen = false">取消</UiButton>
          <UiButton type="primary" :loading="busy === 'clone'" @click="clone">确认克隆</UiButton>
        </div>
      </div>
    </UiModal>
  </div>
</template>

<style scoped>
.backups { display: flex; flex-direction: column; gap: var(--sp-8); }
.toolbar, .row { display: flex; flex-wrap: wrap; align-items: center; gap: var(--sp-8); }
.actions { justify-content: flex-end; }
.stack, .dialog, .field { display: flex; flex-direction: column; gap: var(--sp-4); }
.field label { color: var(--color-text-2); font-size: var(--fs-hint); }
.db-risk { display: inline-block; margin-right: var(--sp-8); font-family: var(--font-mono); }
.dialog { gap: var(--sp-12); }
.hint { color: var(--color-text-3); }
.sha { font-size: var(--fs-hint); }
</style>
