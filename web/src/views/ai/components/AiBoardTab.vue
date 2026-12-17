<script setup lang="ts">
// Project memory as a board, not a hidden JSON row. The three columns are the
// only statuses the store accepts; a blocked card keeps its reason visible
// instead of hiding it behind a detail click.
import { computed, onMounted, ref } from 'vue'
import { describeApiError } from '../../../errors'
import {
  UiAlert, UiButton, UiCard, UiForm, UiFormItem, UiInput, UiModal, UiSelect, UiSkeleton, UiTag,
  UiTextarea, reportError, statusColor, toast,
} from '../../../components/ui'
import {
  createAiDoc, listAiDocs, patchAiDoc,
  type AiDoc, type DocStatus,
} from '../../../api/aiAdmin'

const docs = ref<AiDoc[]>([])
const loading = ref(true)
const error = ref('')
const selected = ref<AiDoc | null>(null)
const createOpen = ref(false)
const busy = ref(false)
const form = ref({ title: '', goal: '', node_id: '', site_id: '', status: 'active' as DocStatus })

const columns = [
  { key: 'active' as DocStatus, title: '进行中', hint: '正在推进的任务' },
  { key: 'blocked' as DocStatus, title: '阻塞', hint: '需要人处理的卡点' },
  { key: 'done' as DocStatus, title: '完成', hint: '可回看的执行记录' },
]
const statusOptions = columns.map((column) => ({ label: column.title, value: column.key }))

const grouped = computed(() =>
  columns.map((column) => ({
    ...column,
    items: docs.value.filter((doc) => doc.status === column.key),
  })),
)

async function load() {
  loading.value = true
  try {
    docs.value = await listAiDocs({ limit: 200 })
    error.value = ''
  } catch (e) {
    error.value = describeApiError(e, '读取任务看板失败')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { title: '', goal: '', node_id: '', site_id: '', status: 'active' }
  createOpen.value = true
}

async function create() {
  if (busy.value || !form.value.title.trim()) return
  busy.value = true
  try {
    const doc = await createAiDoc({
      title: form.value.title.trim(),
      goal: form.value.goal.trim(),
      node_id: form.value.node_id.trim(),
      site_id: form.value.site_id.trim(),
      status: form.value.status,
    })
    docs.value = [doc, ...docs.value]
    createOpen.value = false
    toast.success('任务已创建')
  } catch (e) {
    toast.error(reportError(e, '创建任务失败'))
  } finally {
    busy.value = false
  }
}

async function move(doc: AiDoc, status: DocStatus) {
  if (busy.value || doc.status === status) return
  busy.value = true
  try {
    const updated = await patchAiDoc(doc.id, { status })
    replace(updated)
    if (selected.value?.id === updated.id) selected.value = updated
  } catch (e) {
    toast.error(reportError(e, '更新状态失败'))
  } finally {
    busy.value = false
  }
}

function mark(status: DocStatus) {
  if (selected.value) void move(selected.value, status)
}

function replace(doc: AiDoc) {
  docs.value = docs.value.map((item) => (item.id === doc.id ? doc : item))
}

function fmt(ms: number): string {
  if (!ms) return '—'
  return new Date(ms).toLocaleString('zh-CN', { hour12: false })
}

function statusTitle(status: DocStatus): string {
  return columns.find((column) => column.key === status)?.title ?? status
}

onMounted(load)
</script>

<template>
  <div class="board-head">
    <div>
      <h2 class="section-title">任务看板</h2>
      <p class="hint">
        AI 每完成一步会追加时间、结果和耗时；换设备后仍可从这里续接。
      </p>
    </div>
    <div class="board-actions">
      <UiButton :loading="loading" @click="load">刷新</UiButton>
      <UiButton type="primary" @click="openCreate">新建任务</UiButton>
    </div>
  </div>

  <UiAlert v-if="error" type="error" title="任务看板读取失败">
    {{ error }}
    <template #action><UiButton size="small" @click="load">重试</UiButton></template>
  </UiAlert>

  <UiSkeleton v-if="loading && !docs.length" :animation="true" />
  <div v-else class="board-grid">
    <!-- The board is a kanban Arco does not ship: three page-level cards hold
         the columns, and each task is a bordered card inside them. -->
    <UiCard v-for="column in grouped" :key="column.key" class="board-column" :bordered="false">
      <div class="column-body">
        <div class="column-head">
          <span class="column-title">{{ column.title }}</span>
          <UiTag
            size="small"
            :color="statusColor(column.key === 'blocked' ? 'danger' : column.key === 'done' ? 'success' : 'info')"
          >
            {{ String(column.items.length) }}
          </UiTag>
        </div>
        <p class="hint column-hint">{{ column.hint }}</p>

        <UiCard v-for="doc in column.items" :key="doc.id" class="doc-card" hoverable flush>
          <button type="button" class="doc" @click="selected = doc">
            <span class="doc-title">{{ doc.title }}</span>
            <span class="doc-goal">{{ doc.goal || '未填写目标' }}</span>
            <span v-if="doc.blockers && doc.status === 'blocked'" class="doc-blocker">
              阻塞：{{ doc.blockers }}
            </span>
            <span class="doc-meta">
              {{ doc.steps.length }} 步 · {{ fmt(doc.updated_at) }}
            </span>
            <span v-if="doc.node_id || doc.site_id" class="doc-context">
              {{ doc.node_id || '本机' }}<template v-if="doc.site_id"> / {{ doc.site_id }}</template>
            </span>
          </button>
        </UiCard>

        <p v-if="!column.items.length" class="board-empty">暂无任务</p>
      </div>
    </UiCard>
  </div>

  <UiModal
    :visible="!!selected"
    :title="selected?.title ?? '任务详情'"
    :width="720"
    @cancel="selected = null"
  >
    <div v-if="selected" class="detail">
      <div class="detail-row">
        <UiTag
          size="small"
          :color="statusColor(selected.status === 'blocked' ? 'danger' : selected.status === 'done' ? 'success' : 'info')"
        >
          {{ statusTitle(selected.status) }}
        </UiTag>
        <span class="hint">更新于 {{ fmt(selected.updated_at) }}</span>
      </div>
      <section class="detail-section">
        <div class="detail-label">目标</div>
        <p class="detail-text">{{ selected.goal || '未填写' }}</p>
      </section>
      <section v-if="selected.blockers" class="detail-section">
        <div class="detail-label">阻塞</div>
        <p class="detail-text danger">{{ selected.blockers }}</p>
      </section>
      <section class="detail-section">
        <div class="detail-label">步骤</div>
        <ol v-if="selected.steps.length" class="step-list">
          <li v-for="(step, index) in selected.steps" :key="`${step.at}-${index}`">
            <div class="step-head">
              <strong>{{ step.title }}</strong>
              <span class="hint">{{ fmt(step.at) }}<template v-if="step.duration_ms"> · {{ step.duration_ms }} ms</template></span>
            </div>
            <p v-if="step.result" class="step-result">{{ step.result }}</p>
          </li>
        </ol>
        <p v-else class="hint">还没有步骤记录。</p>
      </section>
    </div>
    <template #footer>
      <UiButton @click="selected = null">关闭</UiButton>
      <UiButton v-if="selected?.status !== 'active'" :loading="busy" @click="mark('active')">
        标记进行中
      </UiButton>
      <UiButton v-if="selected?.status !== 'blocked'" :loading="busy" @click="mark('blocked')">
        标记阻塞
      </UiButton>
      <UiButton v-if="selected?.status !== 'done'" type="primary" :loading="busy" @click="mark('done')">
        标记完成
      </UiButton>
    </template>
  </UiModal>

  <UiModal :visible="createOpen" title="新建任务" :width="640" @cancel="createOpen = false">
    <UiForm :model="form" layout="vertical">
      <UiFormItem label="任务标题" required>
        <UiInput v-model="form.title" placeholder="例如：把博客升级到 PHP 8.3" allow-clear />
      </UiFormItem>
      <UiFormItem label="目标">
        <UiTextarea v-model="form.goal" placeholder="完成标准、约束和回滚要求" :auto-size="{ minRows: 3, maxRows: 6 }" />
      </UiFormItem>
      <div class="form-grid">
        <UiFormItem label="节点">
          <UiInput v-model="form.node_id" placeholder="留空表示本机" allow-clear />
        </UiFormItem>
        <UiFormItem label="站点">
          <UiInput v-model="form.site_id" placeholder="可留空" allow-clear />
        </UiFormItem>
      </div>
      <UiFormItem label="状态">
        <UiSelect v-model="form.status" :options="statusOptions" />
      </UiFormItem>
    </UiForm>
    <template #footer>
      <UiButton @click="createOpen = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!form.title.trim()" @click="create">
        创建任务
      </UiButton>
    </template>
  </UiModal>
</template>

<style scoped src="./AiBoardTab.css"></style>

