<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  deleteRedisKey,
  getRedisKey,
  getRedisStatus,
  scanRedisKeys,
  type RedisStatus,
  type RedisValue,
} from '../../api/redis'
import {
  PageHeader,
  PageShell,
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiInput,
  UiModal,
  UiTag,
  reportError,
  toast,
} from '../../components/ui'
import RedisBackups from './components/RedisBackups.vue'
import RedisKeyDetail from './components/RedisKeyDetail.vue'
import RedisStatusCard from './components/RedisStatusCard.vue'

const status = ref<RedisStatus | null>(null)
const statusLoading = ref(false)
const statusError = ref('')
const refreshing = ref(false)

const pattern = ref('*')
const keys = ref<string[]>([])
const skipped = ref(0)
const currentCursor = ref('0')
const nextCursor = ref('0')
const history = ref<string[]>([])
const scanLoading = ref(false)
const scanError = ref('')

const selectedKey = ref('')
const detailOpen = ref(false)
const detail = ref<RedisValue | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
const deleteArmed = ref(false)
const deleteConfirm = ref('')
const deleting = ref(false)

const page = computed(() => history.value.length + 1)
const deleteReady = computed(
  () => Boolean(selectedKey.value) && deleteConfirm.value === selectedKey.value,
)

function describe(e: unknown): string {
  const coded = e as { code?: unknown; message?: unknown }
  if (typeof coded?.code === 'string' && typeof coded?.message === 'string') {
    return `${coded.code}: ${coded.message}`
  }
  return e instanceof Error ? e.message : String(e)
}

async function loadStatus() {
  statusLoading.value = true
  try {
    status.value = await getRedisStatus()
    statusError.value = ''
  } catch (e) {
    status.value = null
    statusError.value = describe(e)
  } finally {
    statusLoading.value = false
  }
}

async function loadPage(at: string, push: boolean) {
  scanLoading.value = true
  try {
    const res = await scanRedisKeys(pattern.value, at)
    if (push) history.value = [...history.value, currentCursor.value]
    if (at === '0' && !push) history.value = []
    keys.value = res.keys ?? []
    skipped.value = res.skipped ?? 0
    currentCursor.value = at
    nextCursor.value = res.cursor || '0'
    scanError.value = ''
  } catch (e) {
    scanError.value = describe(e)
  } finally {
    scanLoading.value = false
  }
}

async function search() {
  await loadPage('0', false)
}

async function next() {
  if (nextCursor.value === '0' || scanLoading.value) return
  await loadPage(nextCursor.value, true)
}

async function previous() {
  if (!history.value.length || scanLoading.value) return
  const at = history.value[history.value.length - 1]
  const before = keys.value
  await loadPage(at, false)
  if (!scanError.value) {
    history.value = history.value.slice(0, -1)
  } else {
    keys.value = before
  }
}

async function refresh() {
  refreshing.value = true
  await Promise.all([loadStatus(), loadPage(currentCursor.value, false)])
  refreshing.value = false
}

async function openKey(key: string) {
  selectedKey.value = key
  detailOpen.value = true
  detail.value = null
  detailError.value = ''
  deleteArmed.value = false
  deleteConfirm.value = ''
  detailLoading.value = true
  try {
    detail.value = await getRedisKey(key)
  } catch (e) {
    detailError.value = describe(e)
  } finally {
    detailLoading.value = false
  }
}

function closeDetail() {
  detailOpen.value = false
  detail.value = null
  detailError.value = ''
  deleteArmed.value = false
  deleteConfirm.value = ''
}

async function confirmDelete() {
  if (!deleteReady.value) return
  deleting.value = true
  try {
    const res = await deleteRedisKey(selectedKey.value, deleteConfirm.value)
    toast[res.deleted ? 'success' : 'warning'](
      res.deleted ? `已删除 key ${selectedKey.value}` : '该 key 已不存在',
    )
    closeDetail()
    await Promise.all([loadPage(currentCursor.value, false), loadStatus()])
  } catch (e) {
    reportError(e, '删除 Redis key 失败')
  } finally {
    deleting.value = false
  }
}

onMounted(refresh)
</script>

<template>
  <PageShell>
    <PageHeader
      title="Redis"
      description="Redis 状态、keyspace、key 详情与 RDB 备份。所有接口仅管理员可用，面板不读取明文密码。"
    >
      <template #extra>
        <UiButton :loading="refreshing" @click="refresh">刷新</UiButton>
      </template>
    </PageHeader>

    <UiAlert v-if="statusError" type="error" title="Redis 状态不可用">
      {{ statusError }}
      <p class="hint">请确认 Redis 应用已安装并运行，且内置 redis-cli 与本地 socket 可用。</p>
      <template #action>
        <UiButton size="small" @click="loadStatus">重试</UiButton>
      </template>
    </UiAlert>
    <div v-else-if="statusLoading && !status" class="hint">正在读取 Redis 状态…</div>
    <RedisStatusCard v-else-if="status" :status="status" />

    <UiCard :bordered="false" title="Keyspace">
      <div class="search">
        <UiInput
          v-model="pattern"
          placeholder="MATCH pattern，例如 user:*（最长 128 字节）"
          autocomplete="off"
          @keyup.enter="search"
        />
        <UiButton type="primary" :loading="scanLoading" @click="search">搜索</UiButton>
        <span class="hint">SCAN 每次最多 100 个 key，只读；空格与中文 key 可正常显示。</span>
      </div>
      <UiAlert v-if="scanError" type="error" title="Keyspace 读取失败">
        {{ scanError }}
        <template #action>
          <UiButton size="small" @click="search">重试</UiButton>
        </template>
      </UiAlert>
      <div v-if="scanLoading" class="hint">正在扫描 keyspace…</div>
      <template v-else>
        <UiEmpty v-if="!keys.length" description="当前页没有匹配的 key" />
        <div v-else class="keys">
          <button v-for="key in keys" :key="key" type="button" class="key" @click="openKey(key)">
            <span class="mono">{{ key }}</span>
          </button>
        </div>
        <div class="pager">
          <span class="hint">
            第 {{ page }} 页 · {{ keys.length }} 个 key
            <template v-if="skipped">· 跳过 {{ skipped }} 个含控制字符/超长的 key</template>
          </span>
          <UiButton size="small" :disabled="!history.length || scanLoading" @click="previous">
            上一页
          </UiButton>
          <UiButton
            size="small"
            :disabled="nextCursor === '0' || scanLoading"
            @click="next"
          >
            下一页
          </UiButton>
        </div>
      </template>
    </UiCard>

    <RedisBackups />

    <UiModal
      :visible="detailOpen"
      :title="selectedKey ? `Key 详情 · ${selectedKey}` : 'Key 详情'"
      :width="900"
      :footer="false"
      @cancel="closeDetail"
    >
      <RedisKeyDetail :value="detail" :loading="detailLoading" :error="detailError" />
      <div v-if="!detailLoading" class="danger">
        <UiButton v-if="!deleteArmed" status="danger" @click="deleteArmed = true">
          删除这个 key
        </UiButton>
        <template v-else>
          <UiAlert type="warning" title="不可撤销">
            只执行一次 DEL；不会 FLUSHDB/FLUSHALL，也不会修改 CONFIG。请输入完整 key 名确认。
          </UiAlert>
          <code class="mono key-name">{{ selectedKey }}</code>
          <UiInput v-model="deleteConfirm" :placeholder="selectedKey" autocomplete="off" />
          <div class="actions">
            <UiButton @click="deleteArmed = false">取消</UiButton>
            <UiButton
              type="primary"
              status="danger"
              :loading="deleting"
              :disabled="!deleteReady"
              @click="confirmDelete"
            >
              删除 key
            </UiButton>
          </div>
        </template>
      </div>
      <div class="actions">
        <UiTag color="gray">审计只记录 key 的 sha256 前 12 位和长度</UiTag>
        <UiButton @click="closeDetail">关闭</UiButton>
      </div>
    </UiModal>
  </PageShell>
</template>

<style scoped>
.search,
.pager,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.search {
  margin-bottom: var(--sp-12);
}

.keys {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
  max-height: 420px;
  overflow: auto;
}

.key {
  padding: var(--sp-8);
  border: 0;
  border-bottom: 1px solid var(--color-border-1);
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.key:hover {
  background: var(--color-fill-1);
}

.key:last-child {
  border-bottom: none;
}

.pager {
  justify-content: flex-end;
  margin-top: var(--sp-12);
}

.danger {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-1);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-12);
}

.mono,
.key-name {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
