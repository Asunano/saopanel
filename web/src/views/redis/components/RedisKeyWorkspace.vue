<script setup lang="ts">
// Keyspace and the selected key share one work surface. SCAN is cursor-based,
// so the list keeps the previous page when a request fails instead of clearing
// what the operator was reading.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { getRedisKey, scanRedisKeys, type RedisValue } from '../../../api/redis'
import {
  EmptyState,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiModal,
  UiPageTabs,
} from '../../../components/ui'
import RedisBackups from './RedisBackups.vue'
import RedisKeyPane from './RedisKeyPane.vue'

const emit = defineEmits<{ (e: 'changed'): void; (e: 'refresh'): void }>()

const pattern = ref('*')
const keys = ref<string[]>([])
const skipped = ref(0)
const currentCursor = ref('0')
const nextCursor = ref('0')
const history = ref<string[]>([])
const scanLoading = ref(false)
const scanError = ref('')

const selectedKey = ref('')
const detail = ref<RedisValue | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
const detailOpen = ref(false)
const narrow = ref(false)
const pane = ref('detail')
const backupsOpen = ref(false)

const rightTabs = [
  { key: 'detail', title: 'Key 详情' },
  { key: 'backups', title: '备份' },
]

const page = computed(() => history.value.length + 1)
const filtered = computed(() => pattern.value.trim() !== '' && pattern.value.trim() !== '*')

function describe(e: unknown): string {
  const coded = e as { code?: unknown; message?: unknown }
  if (typeof coded?.code === 'string' && typeof coded?.message === 'string') {
    return `${coded.code}: ${coded.message}`
  }
  return e instanceof Error ? e.message : String(e)
}

async function loadPage(at: string, push: boolean) {
  scanLoading.value = true
  try {
    const result = await scanRedisKeys(pattern.value, at)
    if (push) history.value = [...history.value, currentCursor.value]
    if (at === '0' && !push) history.value = []
    keys.value = result.keys ?? []
    skipped.value = result.skipped ?? 0
    currentCursor.value = at
    nextCursor.value = result.cursor || '0'
    scanError.value = ''
  } catch (e) {
    scanError.value = describe(e)
  } finally {
    scanLoading.value = false
  }
}

async function search() {
  selectedKey.value = ''
  detail.value = null
  detailOpen.value = false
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
  if (!scanError.value) history.value = history.value.slice(0, -1)
  else keys.value = before
}

async function openKey(key: string) {
  selectedKey.value = key
  detail.value = null
  detailError.value = ''
  detailLoading.value = true
  if (narrow.value) detailOpen.value = true
  try {
    detail.value = await getRedisKey(key)
  } catch (e) {
    detailError.value = describe(e)
  } finally {
    detailLoading.value = false
  }
}

function closeDetail() {
  selectedKey.value = ''
  detail.value = null
  detailError.value = ''
  detailOpen.value = false
}

function onDeleted() {
  closeDetail()
  void loadPage(currentCursor.value, false)
  emit('changed')
}

let media: MediaQueryList | null = null

function syncNarrow(event?: MediaQueryListEvent) {
  narrow.value = event ? event.matches : Boolean(media?.matches)
}

async function showAllKeys() {
  pattern.value = '*'
  await search()
}

onMounted(() => {
  media = window.matchMedia('(max-width: 1199px)')
  syncNarrow()
  media.addEventListener('change', syncNarrow)
  void loadPage('0', false)
})

onBeforeUnmount(() => media?.removeEventListener('change', syncNarrow))

defineExpose({ reload: () => loadPage(currentCursor.value, false) })
</script>

<template>
  <div class="workspace">
    <UiCard :bordered="false" class="keyspace" fill>
      <Toolbar aria-label="Keyspace 工具栏">
        <template #start>
          <div class="pattern-field">
            <UiInput
              v-model="pattern"
              placeholder="MATCH pattern，例如 user:*"
              autocomplete="off"
              @keyup.enter="search"
            />
          </div>
          <UiButton type="primary" :loading="scanLoading" @click="search">搜索</UiButton>
        </template>
        <template #context>
          <span class="hint">SCAN 每次最多 100 个 key，只读</span>
        </template>
        <template #end>
          <span class="hint">第 {{ page }} 页 · {{ keys.length }} 个 key</span>
          <UiButton v-if="narrow" @click="backupsOpen = true">备份</UiButton>
          <UiButton
            :loading="scanLoading"
            @click="emit('refresh')"
          >
            刷新
          </UiButton>
        </template>
      </Toolbar>

      <UiAlert v-if="scanError" type="error" title="Keyspace 读取失败">
        {{ scanError }}
        <template #action>
          <UiButton size="small" @click="search">重试</UiButton>
        </template>
      </UiAlert>

      <div class="list-scroll">
        <div v-if="keys.length" class="keys" role="listbox" aria-label="Redis keys">
          <button
            v-for="key in keys"
            :key="key"
            type="button"
            class="key"
            :class="{ 'is-active': key === selectedKey }"
            :aria-current="key === selectedKey ? 'true' : undefined"
            @click="openKey(key)"
          >
            <span class="mono">{{ key }}</span>
          </button>
        </div>
        <EmptyState
          v-else-if="!scanLoading && !scanError"
          :kind="filtered ? 'filtered' : 'empty'"
          :title="filtered ? '没有匹配的 key' : 'keyspace 为空'"
          :reason="filtered ? '当前 MATCH pattern 下没有 key。' : '当前 Redis 实例还没有任何 key。'"
          :next="filtered ? '调整 pattern 后重新搜索。' : '写入数据后重新扫描。'"
          :cta="filtered ? '查看全部 key' : '重新扫描'"
          @action="filtered ? showAllKeys() : loadPage('0', false)"
        />
        <div v-else-if="scanLoading && !keys.length" class="hint">正在扫描 keyspace…</div>
      </div>

      <footer class="pager">
        <span class="hint">
          <template v-if="skipped">跳过 {{ skipped }} 个含控制字符/超长的 key · </template>
          游标 {{ currentCursor }} → {{ nextCursor }}
        </span>
        <UiButton size="small" :disabled="!history.length || scanLoading" @click="previous">
          上一页
        </UiButton>
        <UiButton size="small" :disabled="nextCursor === '0' || scanLoading" @click="next">
          下一页
        </UiButton>
      </footer>
    </UiCard>

    <UiCard v-if="!narrow" :bordered="false" class="detail-pane" fill>
      <UiPageTabs v-model:active-key="pane" :items="rightTabs" fill aria-label="Redis 右侧面板">
        <template #tab-detail>
          <div class="redis-tab">
            <RedisKeyPane
              :key-name="selectedKey"
              :value="detail"
              :loading="detailLoading"
              :error="detailError"
              @deleted="onDeleted"
            />
          </div>
        </template>
        <template #tab-backups>
          <div class="redis-tab">
            <RedisBackups embedded />
          </div>
        </template>
      </UiPageTabs>
    </UiCard>
  </div>

  <UiModal
    :visible="detailOpen"
    :title="selectedKey ? `Key 详情 · ${selectedKey}` : 'Key 详情'"
    :width="900"
    :footer="false"
    @cancel="closeDetail"
  >
    <RedisKeyPane
      :key-name="selectedKey"
      :value="detail"
      :loading="detailLoading"
      :error="detailError"
      @deleted="onDeleted"
    />
  </UiModal>

  <UiModal
    :visible="backupsOpen"
    title="Redis 备份"
    :width="900"
    :footer="false"
    @cancel="backupsOpen = false"
  >
    <RedisBackups embedded />
  </UiModal>
</template>

<style scoped>
.workspace {
  display: grid;
  /* The page puts this surface in a flex column, so the workspace owns the
     fill rules itself instead of redis/index.vue piercing in with :deep. */
  flex: 1 1 auto;
  height: 100%;
  min-height: 0;
  grid-template-columns: minmax(0, 1fr) 420px;
  gap: var(--sp-16);
  align-items: stretch;
  min-width: 0;
}

.keyspace,
.detail-pane {
  display: flex;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  overflow: hidden;
}

.redis-tab {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
  min-height: 0;
  overflow: auto;
}

.pattern-field {
  flex: 0 1 var(--size-320);
  width: var(--size-320);
  max-width: 100%;
}

.list-scroll {
  flex: 1 1 auto;
  min-height: 0;
  margin-top: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
}

.keys {
  display: flex;
  flex-direction: column;
}

.key {
  min-height: var(--row-height);
  padding: var(--sp-8) var(--sp-12);
  border: 0;
  border-bottom: 1px solid var(--color-border-1);
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.key:last-child {
  border-bottom: none;
}

.key:hover {
  background: var(--color-fill-1);
}

.key.is-active {
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.pager {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.pager .hint {
  margin-right: auto;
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

@media (max-width: 1199px) {
  .workspace {
    grid-template-columns: minmax(0, 1fr);
  }

  .pattern-field {
    flex: 1 1 100%;
    width: 100%;
  }
}
</style>
