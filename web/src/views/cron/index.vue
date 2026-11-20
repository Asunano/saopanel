<script setup lang="ts">
// 计划任务: one row per task, a form for creating or editing one, run-now, and
// the history of what ran. The frame is ListPage, so the page inherits the same
// header, table and spacing as every other list.

import { computed, onMounted, ref } from 'vue'
import { ListPage, UiButton, UiInput, UiModal, UiSelect, UiSwitch, UiTag, toast } from '../../components/ui'
import {
  CronError,
  deleteTask,
  listTasks,
  runTask,
  saveTask,
  taskHistory,
  toggleTask,
  type CronBackends,
  type CronJob,
  type CronTask,
} from '../../api/cron'

const tasks = ref<CronTask[]>([])
const backends = ref<CronBackends>({ internal: true, system: false })
const error = ref('')
const loading = ref(true)
const busy = ref('')

const editing = ref(false)
const form = ref<Partial<CronTask>>({ expr: '* * * * *', backend: 'internal', overlap: 'skip', timeout_sec: 300, enabled: true })
const formError = ref('')

const historyFor = ref<CronTask | null>(null)
const history = ref<CronJob[]>([])

const columns = [
  { title: '任务', dataIndex: 'name', slotName: 'name' },
  { title: '表达式', dataIndex: 'expr', slotName: 'expr' },
  { title: '后端', dataIndex: 'backend', slotName: 'backend' },
  { title: '下次运行', dataIndex: 'next_run', slotName: 'next' },
  { title: '上次结果', dataIndex: 'last_status', slotName: 'last' },
  { title: '启用', dataIndex: 'enabled', slotName: 'enabled' },
  { title: '操作', dataIndex: 'id', slotName: 'actions' },
]

const backendOptions = computed(() => [
  { label: '内置调度（不依赖 crond）', value: 'internal' },
  {
    label: backends.value.system ? '系统 crond（实验性）' : '系统 crond（实验性，M2 不发布）',
    value: 'system',
    disabled: !backends.value.system,
  },
])

const statusText: Record<string, string> = {
  submitted: '已提交',
  skipped_overlap: '上次未结束，已跳过',
  succeeded: '成功',
  failed: '失败',
}

async function refresh() {
  try {
    const res = await listTasks()
    tasks.value = res.tasks
    backends.value = res.backends
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取失败'
  } finally {
    loading.value = false
  }
}

function startCreate() {
  form.value = { expr: '* * * * *', backend: 'internal', overlap: 'skip', timeout_sec: 300, enabled: true }
  formError.value = ''
  editing.value = true
}

function startEdit(task: CronTask) {
  form.value = { ...task }
  formError.value = ''
  editing.value = true
}

async function submit() {
  formError.value = ''
  try {
    await saveTask(form.value)
    editing.value = false
    await refresh()
    toast.success('已保存')
  } catch (e) {
    // The parser names the field, so the message goes to the form as-is.
    formError.value = e instanceof CronError ? `${e.code}: ${e.message}` : String(e)
  }
}

async function toggle(task: CronTask, enabled: boolean) {
  busy.value = task.id
  try {
    await toggleTask(task.id, enabled)
    await refresh()
  } catch (e) {
    error.value = e instanceof Error ? e.message : '切换失败'
  } finally {
    busy.value = ''
  }
}

async function remove(task: CronTask) {
  busy.value = task.id
  try {
    await deleteTask(task.id)
    await refresh()
  } catch (e) {
    error.value = e instanceof Error ? e.message : '删除失败'
  } finally {
    busy.value = ''
  }
}

async function runNow(task: CronTask) {
  busy.value = task.id
  try {
    const job = await runTask(task.id)
    toast.success(`已提交 ${job.id}`)
    await refresh()
  } catch (e) {
    error.value = e instanceof CronError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

async function openHistory(task: CronTask) {
  historyFor.value = task
  history.value = []
  try {
    history.value = await taskHistory(task.id)
  } catch (e) {
    error.value = e instanceof Error ? e.message : '读取历史失败'
  }
}

const when = (iso?: string) => (iso ? new Date(iso).toLocaleString() : '—')

onMounted(refresh)
</script>

<template>
  <ListPage
    title="计划任务"
    description="内置调度不依赖 crond；表达式为五段标准 cron。"
    :columns="columns"
    :data="tasks"
    :loading="loading"
    :error="error"
    row-key="id"
  >
    <template #toolbar>
      <UiButton type="primary" @click="startCreate">新建任务</UiButton>
    </template>

    <template #name="{ record }">
      <div class="task">
        <strong>{{ record.name || record.id }}</strong>
        <code class="cmd">{{ record.command }}</code>
      </div>
    </template>

    <template #expr="{ record }">
      <code>{{ record.expr }}</code>
    </template>

    <template #backend="{ record }">
      <UiTag size="small" :color="record.backend === 'internal' ? 'green' : 'gray'">
        {{ record.backend === 'internal' ? '内置' : 'crond' }}
      </UiTag>
      <span v-if="record.cron_unavailable" class="hint">{{ record.cron_unavailable }}</span>
    </template>

    <template #next="{ record }">
      <span>{{ record.enabled ? when(record.next_run) : '已停用' }}</span>
    </template>

    <template #last="{ record }">
      <UiTag v-if="record.last_status" size="small" :color="record.last_status === 'succeeded' ? 'green' : 'orange'">
        {{ statusText[record.last_status] ?? record.last_status }}
      </UiTag>
      <span v-else>—</span>
    </template>

    <template #enabled="{ record }">
      <UiSwitch
        :model-value="record.enabled"
        :loading="busy === record.id"
        size="small"
        @change="(v: boolean) => toggle(record, v)"
      />
    </template>

    <template #actions="{ record }">
      <UiButton size="small" :loading="busy === record.id" @click="runNow(record)">运行一次</UiButton>
      <UiButton size="small" @click="openHistory(record)">历史</UiButton>
      <UiButton size="small" @click="startEdit(record)">编辑</UiButton>
      <UiButton size="small" status="danger" :loading="busy === record.id" @click="remove(record)">删除</UiButton>
    </template>
  </ListPage>

  <UiModal v-model:visible="editing" title="计划任务" :width="560" @ok="submit">
    <div class="form">
      <label>标识<input v-model="form.id" :disabled="!!form.created_at" placeholder="backup-nightly" /></label>
      <label>名称<input v-model="form.name" placeholder="夜间备份" /></label>
      <label>
        表达式
        <UiInput v-model="form.expr" placeholder="*/5 * * * *" />
        <span class="hint">五段（分 时 日 月 周）或 @daily / @hourly / @weekly / @monthly / @reboot / @every 90m</span>
      </label>
      <label>命令<UiInput v-model="form.command" placeholder="/usr/bin/uptime" /><span class="hint">不经过 shell：不能使用管道与重定向</span></label>
      <label>
        后端
        <UiSelect v-model="form.backend" :options="backendOptions" />
      </label>
      <label>
        并发
        <UiSelect
          v-model="form.overlap"
          :options="[
            { label: '上次未结束则跳过', value: 'skip' },
            { label: '允许并行', value: 'allow' },
          ]"
        />
      </label>
      <label>超时（秒）<input v-model.number="form.timeout_sec" type="number" min="1" max="7200" /></label>
      <label class="row">
        <UiSwitch v-model="form.catch_up" size="small" />
        <span>错过窗口后补跑（默认跳过）</span>
      </label>
      <p v-if="formError" class="error">{{ formError }}</p>
    </div>
  </UiModal>

  <UiModal :visible="!!historyFor" title="运行历史" :width="720" @cancel="historyFor = null" @ok="historyFor = null">
    <p v-if="history.length === 0" class="hint">还没有运行记录。</p>
    <table v-else class="history">
      <thead>
        <tr><th>job</th><th>状态</th><th>开始</th><th>结束</th><th>消息</th></tr>
      </thead>
      <tbody>
        <tr v-for="j in history" :key="j.id">
          <td><code>{{ j.id }}</code></td>
          <td>{{ statusText[j.status] ?? j.status }}</td>
          <td>{{ when(j.created_at) }}</td>
          <td>{{ when(j.finished_at) }}</td>
          <td>{{ j.message || '—' }}</td>
        </tr>
      </tbody>
    </table>
  </UiModal>
</template>

<style scoped>
.task {
  display: flex;
  flex-direction: column;
}
.cmd {
  color: var(--color-text-3);
  font-size: 12px;
}
.hint {
  color: var(--color-text-3);
  font-size: 12px;
  margin-left: 8px;
}
.form {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.form .row {
  flex-direction: row;
  align-items: center;
  gap: 8px;
}
.form label {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12px;
}
.error {
  color: rgb(var(--danger-6));
}
.history {
  width: 100%;
  border-collapse: collapse;
  font-size: 12px;
}
.history th,
.history td {
  text-align: left;
  padding: 4px 8px;
  border-bottom: 1px solid var(--color-border-2);
}
</style>
