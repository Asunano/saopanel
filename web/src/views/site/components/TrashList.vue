<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { UiButton, UiEmpty, UiPopconfirm, UiTable, UiTag, toast } from '../../../components/ui'
import {
  listSiteTrash,
  purgeSiteTrash,
  restoreSiteTrash,
  SiteError,
  type Site,
  type SiteTrashMeta,
} from '../../../api/site'
import { formatDate } from '../format'

const props = withDefaults(defineProps<{ siteId?: string }>(), { siteId: '' })
const emit = defineEmits<{
  (e: 'restored', site: Site): void
  (e: 'purged'): void
}>()

const entries = ref<SiteTrashMeta[]>([])
const loading = ref(true)
const error = ref('')
const busy = ref('')
const columns = [
  { title: '站点 ID', dataIndex: 'site_id', slotName: 'site' },
  { title: '版本', dataIndex: 'version', slotName: 'version' },
  { title: '删除时间', dataIndex: 'deleted_at', slotName: 'deleted' },
  { title: '到期时间', dataIndex: 'expires_at', slotName: 'expires' },
  { title: '状态', dataIndex: 'restored_at', slotName: 'status' },
  { title: '操作', slotName: 'actions' },
]
const shown = computed(() =>
  props.siteId ? entries.value.filter((entry) => entry.site_id === props.siteId) : entries.value,
)

function expired(entry: SiteTrashMeta): boolean {
  return !entry.restored_at && new Date(entry.expires_at).getTime() < Date.now()
}

async function load() {
  loading.value = true
  try {
    const res = await listSiteTrash()
    entries.value = res.trash
    error.value = ''
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
}

async function restore(entry: SiteTrashMeta) {
  busy.value = entry.id
  try {
    const res = await restoreSiteTrash(entry.id)
    toast.success(`站点 ${res.site.id} 已恢复`)
    emit('restored', res.site)
    await load()
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

async function purge(entry: SiteTrashMeta) {
  busy.value = entry.id
  try {
    await purgeSiteTrash(entry.id)
    toast.success(`已永久删除 ${entry.id}`)
    emit('purged')
    await load()
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

onMounted(load)
watch(() => props.siteId, load)
</script>

<template>
  <div class="trash">
    <p v-if="error" class="error">{{ error }}</p>
    <UiTable
      :columns="columns"
      :data="shown"
      :loading="loading"
      row-key="id"
      :pagination="false"
      :bordered="false"
      stripe
    >
      <template #empty>
        <UiEmpty description="回收站是空的" />
      </template>
      <template #site="{ record }">
        <strong>{{ record.site_id }}</strong>
        <div class="hint">{{ record.id }}</div>
      </template>
      <template #version="{ record }">v{{ record.version }}</template>
      <template #deleted="{ record }">{{ formatDate(record.deleted_at) }}</template>
      <template #expires="{ record }">{{ formatDate(record.expires_at) }}</template>
      <template #status="{ record }">
        <UiTag v-if="record.restored_at" size="small" color="green">已恢复</UiTag>
        <UiTag v-else-if="expired(record)" size="small" color="red">已过期</UiTag>
        <UiTag v-else size="small" color="orange">可恢复</UiTag>
      </template>
      <template #actions="{ record }">
        <UiButton
          size="small"
          :loading="busy === record.id"
          :disabled="!!record.restored_at || expired(record)"
          @click="restore(record)"
        >
          恢复
        </UiButton>
        <UiPopconfirm content="永久删除后不能恢复，继续？" @ok="purge(record)">
          <UiButton size="small" status="danger" :loading="busy === record.id">永久删除</UiButton>
        </UiPopconfirm>
      </template>
    </UiTable>
    <p class="hint">恢复会重新写入配置并 reload nginx；站点文件目录永远不由面板删除。</p>
  </div>
</template>

<style scoped>
.trash {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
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
</style>
