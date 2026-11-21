<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiEmpty, UiPopconfirm, UiTable, UiTag, toast } from '../../../components/ui'
import {
  getSiteVersion,
  listSiteVersions,
  restoreSiteVersion,
  SiteError,
  type Site,
  type SiteVersionMeta,
  type SiteVersionStatus,
} from '../../../api/site'
import { formatDate, statusColor, statusText } from '../format'
import PreviewDialog from './PreviewDialog.vue'

const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ (e: 'restored', site: Site): void }>()

const versions = ref<SiteVersionMeta[]>([])
const loading = ref(true)
const error = ref('')
const restoring = ref(0)
const previewOpen = ref(false)
const previewTitle = ref('')
const previewConf = ref('')
const previewSha = ref('')

const columns = [
  { title: '版本', dataIndex: 'version', slotName: 'version' },
  { title: '状态', dataIndex: 'status', slotName: 'status' },
  { title: '模板', dataIndex: 'template', slotName: 'template' },
  { title: '来源', dataIndex: 'actor', slotName: 'actor' },
  { title: '时间', dataIndex: 'created_at', slotName: 'created' },
  { title: '操作', slotName: 'actions' },
]

function versionStatus(record: SiteVersionMeta): SiteVersionStatus {
  return record.status
}

async function load() {
  loading.value = true
  try {
    const res = await listSiteVersions(props.site.id)
    versions.value = res.versions
    error.value = ''
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
}

async function view(version: SiteVersionMeta) {
  try {
    const detail = await getSiteVersion(props.site.id, version.version)
    previewTitle.value = `版本 v${detail.version} · ${statusText[detail.status]}`
    previewConf.value = detail.conf
    previewSha.value = detail.sha256
    previewOpen.value = true
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  }
}

async function restore(version: SiteVersionMeta) {
  restoring.value = version.version
  try {
    const res = await restoreSiteVersion(props.site.id, version.version)
    toast.success(`已恢复到 v${version.version}，新版本 v${res.site.version}`)
    emit('restored', res.site)
    await load()
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    restoring.value = 0
  }
}

onMounted(load)
watch(() => props.site.version, load)
</script>

<template>
  <div class="versions">
    <p v-if="error" class="error">{{ error }}</p>
    <UiAlert type="warning">
      仅恢复配置字节，不恢复站点行字段。域名、root、runtime 等保持当前值。
    </UiAlert>
    <UiTable
      :columns="columns"
      :data="versions"
      :loading="loading"
      row-key="version"
      :pagination="false"
      :bordered="false"
      stripe
    >
      <template #empty>
        <UiEmpty description="还没有版本记录" />
      </template>
      <template #version="{ record }">
        <strong>v{{ record.version }}</strong>
        <UiTag v-if="record.version === site.version" size="small" color="green">当前</UiTag>
      </template>
      <template #status="{ record }">
        <UiTag :color="statusColor(versionStatus(record))" size="small">
          {{ statusText[versionStatus(record)] }}
        </UiTag>
      </template>
      <template #template="{ record }">{{ record.template }}@{{ record.template_version }}</template>
      <template #actor="{ record }">
        <div class="actor">
          <span>{{ record.tool || 'unknown' }}</span>
          <span class="hint">{{ record.actor || '—' }}</span>
        </div>
      </template>
      <template #created="{ record }">
        <span class="hint">{{ formatDate(record.created_at) }}</span>
      </template>
      <template #actions="{ record }">
        <UiButton size="small" @click="view(record)">查看</UiButton>
        <UiPopconfirm
          content="仅恢复配置字节，不恢复站点行字段；会生成新版本，继续？"
          :disabled="record.version === site.version"
          @ok="restore(record)"
        >
          <UiButton
            size="small"
            status="warning"
            :loading="restoring === record.version"
            :disabled="record.version === site.version"
          >
            恢复
          </UiButton>
        </UiPopconfirm>
      </template>
    </UiTable>
    <PreviewDialog v-model:visible="previewOpen" :title="previewTitle" :conf="previewConf" :sha="previewSha" />
  </div>
</template>

<style scoped>
.versions {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.actor {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  font-size: var(--fs-hint);
}

.hint,
.error {
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
}

.error {
  margin: 0;
  color: rgb(var(--danger-6));
}
</style>
