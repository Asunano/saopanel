<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  EmptyState,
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
  approveCatalogCreate,
  approveCatalogDrop,
  createCatalog,
  dropCatalog,
  listDatabaseCatalog,
  type DatabaseCatalogEntry,
  type DatabaseSource,
} from '../../../api/database'

const props = defineProps<{ source: DatabaseSource }>()
// A new database is useless until an account can reach it; the panel says so
// once and offers the one click that continues the job on the users section.
const emit = defineEmits<{ (e: 'grant', database: string): void }>()

const catalog = ref<DatabaseCatalogEntry[]>([])
const loading = ref(false)
const busy = ref('')
const created = ref('')
const createOpen = ref(false)
const newDbName = ref('')
const newDbConfirm = ref('')
const dropOpen = ref(false)
const dropName = ref('')
const dropConfirm = ref('')

const supported = computed(() => props.source.engine !== 'sqlite')
const ready = computed(() => supported.value && props.source.management_enabled)

async function load() {
  if (!ready.value) {
    catalog.value = []
    return
  }
  loading.value = true
  try {
    catalog.value = (await listDatabaseCatalog(props.source.id)).databases
  } catch (e) {
    reportError(e)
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
  const name = newDbName.value.trim()
  if (!name || newDbConfirm.value.trim() !== name) return
  busy.value = 'create'
  try {
    const nonce = await approveCatalogCreate(props.source.id, name, newDbConfirm.value.trim())
    await createCatalog(props.source.id, name, nonce)
    toast.success(`已创建 ${name}`)
    createOpen.value = false
    created.value = name
    await load()
  } catch (e) {
    reportError(e)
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
  try {
    const nonce = await approveCatalogDrop(props.source.id, dropName.value, dropConfirm.value.trim())
    await dropCatalog(props.source.id, dropName.value, nonce)
    toast.success(`已删除 ${dropName.value}`)
    if (created.value === dropName.value) created.value = ''
    dropOpen.value = false
    await load()
  } catch (e) {
    reportError(e)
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
watch(
  () => [props.source.id, props.source.management_enabled],
  () => {
    created.value = ''
    load()
  },
)
</script>

<template>
  <div class="catalog">
    <UiAlert v-if="!supported" type="info">
      SQLite 的「数据库」就是一个文件，没有建库/删库这一步。
    </UiAlert>
    <UiAlert v-else-if="!ready" type="warning">
      管理未开启：建库、删库都要用管理员账号执行。先在上面的「管理状态」里一键开启或填管理 DSN。
    </UiAlert>

    <div v-if="created" class="next">
      <span class="next-text">已创建 {{ created }}。要去给某个账号授权吗？</span>
      <UiButton size="small" type="primary" @click="emit('grant', created)">去「用户与库」授权</UiButton>
      <UiButton size="small" @click="created = ''">先不用</UiButton>
    </div>

    <UiCard v-if="ready" :bordered="false" title="数据库">
      <div class="tools">
        <UiButton size="small" type="primary" @click="openCreate">创建数据库</UiButton>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      </div>
      <EmptyState
        v-if="!loading && !catalog.length"
        kind="empty"
        title="暂无数据库"
        reason="当前服务器还没有业务数据库。"
        next="创建数据库后，可以在这里继续授权账号。"
        cta="创建数据库"
        @action="openCreate"
      />
      <div v-for="d in catalog" :key="d.name" class="db">
        <span class="name">{{ d.name }} <UiTag v-if="d.current" size="small" color="green">当前源</UiTag></span>
        <span class="meta">{{ size(d.size_bytes) }}</span>
        <UiButton size="small" status="danger" :disabled="d.current" @click="openDrop(d.name)">删除</UiButton>
      </div>
    </UiCard>
    <EmptyState
      v-else-if="supported"
      kind="empty"
      title="管理未开启"
      reason="开启管理后，这里会列出目标服务器上的数据库。"
      next="管理凭据只用于建库、删库与备份，不会显示在页面上。"
    />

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
.actions,
.next {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.next {
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.next-text {
  flex: 1;
  min-width: 0;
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

.meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
