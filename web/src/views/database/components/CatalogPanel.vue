<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'
import {
  approveCatalogCreate,
  approveCatalogDrop,
  createCatalog,
  DatabaseError,
  dropCatalog,
  listDatabaseCatalog,
  type DatabaseCatalogEntry,
  type DatabaseSource,
} from '../../../api/database'

const props = defineProps<{ source: DatabaseSource }>()

const catalog = ref<DatabaseCatalogEntry[]>([])
const loading = ref(false)
const busy = ref('')
const error = ref('')
const createOpen = ref(false)
const newDbName = ref('')
const newDbConfirm = ref('')
const dropOpen = ref(false)
const dropName = ref('')
const dropConfirm = ref('')

const ready = computed(() => props.source.engine !== 'sqlite' && props.source.management_enabled)

function fail(e: unknown) {
  error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
}

async function load() {
  if (!ready.value) return
  loading.value = true
  error.value = ''
  try {
    catalog.value = (await listDatabaseCatalog(props.source.id)).databases
  } catch (e) {
    fail(e)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  newDbName.value = ''
  newDbConfirm.value = ''
  createOpen.value = true
}

async function saveCreate() {
  if (!newDbName.value.trim() || newDbConfirm.value.trim() !== newDbName.value.trim()) return
  busy.value = 'create'
  error.value = ''
  try {
    const name = newDbName.value.trim()
    const nonce = await approveCatalogCreate(props.source.id, name, newDbConfirm.value.trim())
    await createCatalog(props.source.id, name, nonce)
    toast.success(`已创建 ${name}`)
    createOpen.value = false
    await load()
  } catch (e) {
    fail(e)
  } finally {
    busy.value = ''
  }
}

function openDrop(name: string) {
  dropName.value = name
  dropConfirm.value = ''
  dropOpen.value = true
}

async function saveDrop() {
  if (dropConfirm.value.trim() !== dropName.value) return
  busy.value = 'drop'
  error.value = ''
  try {
    const nonce = await approveCatalogDrop(props.source.id, dropName.value, dropConfirm.value.trim())
    await dropCatalog(props.source.id, dropName.value, nonce)
    toast.success(`已删除 ${dropName.value}`)
    dropOpen.value = false
    await load()
  } catch (e) {
    fail(e)
  } finally {
    busy.value = ''
  }
}

function size(bytes: number): string {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
}

onMounted(load)
watch(() => [props.source.id, props.source.management_enabled], load)
</script>

<template>
  <div class="catalog">
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiCard :bordered="false" title="数据库">
      <div class="tools">
        <UiButton size="small" type="primary" @click="openCreate">创建数据库</UiButton>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      </div>
      <div v-if="!loading && !catalog.length" class="empty">暂无数据库</div>
      <div v-for="d in catalog" :key="d.name" class="db">
        <span class="name">{{ d.name }} <UiTag v-if="d.current" size="small" color="green">当前源</UiTag></span>
        <span class="meta">{{ size(d.size_bytes) }}</span>
        <UiButton size="small" status="danger" :disabled="d.current" @click="openDrop(d.name)">删除</UiButton>
      </div>
    </UiCard>

    <UiModal :visible="createOpen" title="创建数据库" :width="480" :footer="false" @cancel="createOpen = false">
      <UiInput v-model="newDbName" placeholder="数据库名" autocomplete="off" />
      <UiInput v-model="newDbConfirm" placeholder="再次输入数据库名" autocomplete="off" />
      <div class="actions">
        <UiButton @click="createOpen = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy === 'create'"
          :disabled="!newDbName.trim() || newDbConfirm.trim() !== newDbName.trim()"
          @click="saveCreate"
        >审批并创建</UiButton>
      </div>
    </UiModal>

    <UiModal :visible="dropOpen" title="删除数据库" :width="480" :footer="false" @cancel="dropOpen = false">
      <UiAlert type="warning">删除数据库不可恢复。输入数据库名 {{ dropName }} 确认。</UiAlert>
      <UiInput v-model="dropConfirm" :placeholder="dropName" autocomplete="off" />
      <div class="actions">
        <UiButton @click="dropOpen = false">取消</UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="busy === 'drop'"
          :disabled="dropConfirm.trim() !== dropName"
          @click="saveDrop"
        >审批并删除</UiButton>
      </div>
    </UiModal>
  </div>
</template>

<style scoped>
.catalog {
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

.db {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border-bottom: 1px solid var(--color-border-1);
}

.name {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.meta,
.empty {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
