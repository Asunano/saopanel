<script setup lang="ts">
// One-time connection of an external database server the panel did not
// install. The DSN is a write-only input: it is cleared after submit and never
// rendered from the Server response.
import { computed, ref, useId, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiModal,
  UiSelect,
  reportError,
  toast,
} from '../../../components/ui'
import {
  adoptDatabaseServer,
  type DatabaseServer,
} from '../../../api/database'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'adopted', server: DatabaseServer): void
}>()

const ID_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/
const engineOptions = [
  { label: 'MariaDB / MySQL', value: 'mysql' },
  { label: 'PostgreSQL', value: 'postgres' },
]
const modeOptions = [
  { label: 'adopted · 可管理', value: 'adopted' },
  { label: 'readonly · 只读', value: 'readonly' },
]

const serverId = ref('')
const engine = ref<'mysql' | 'postgres'>('mysql')
const dsn = ref('')
const mode = ref<'adopted' | 'readonly'>('adopted')
const confirm = ref('')
const busy = ref(false)

const valid = computed(
  () =>
    ID_PATTERN.test(serverId.value.trim()) &&
    dsn.value.trim().length > 0 &&
    confirm.value.trim() === serverId.value.trim(),
)

function reset() {
  serverId.value = ''
  engine.value = 'mysql'
  dsn.value = ''
  mode.value = 'adopted'
  confirm.value = ''
}

function close() {
  if (busy.value) return
  dsn.value = ''
  confirm.value = ''
  emit('update:visible', false)
}

async function submit() {
  if (!valid.value || busy.value) return
  busy.value = true
  try {
    const server = await adoptDatabaseServer({
      id: serverId.value.trim(),
      engine: engine.value,
      dsn: dsn.value.trim(),
      management_mode: mode.value,
      confirm: confirm.value.trim(),
    })
    dsn.value = ''
    toast.success(`已连接外部数据库 ${server.id}`)
    emit('update:visible', false)
    emit('adopted', server)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

// Two instances of this dialog can be mounted at once (the page keeps one
// and DatabaseServers keeps another), so label ids are per instance.
const uid = useId()
const fieldId = (name: string) => `${name}-${uid}`

watch(
  () => props.visible,
  (visible) => {
    if (visible) reset()
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    title="连接外部数据库"
    :width="580"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <UiAlert type="info">
      连接会先实际验证 DSN，成功后以 0600 文件保存；接口不会回传 DSN。
      同一 ID / 名称已存在会冲突（409）；更换凭据需先断开连接后重连；managed 不由这里切换。
    </UiAlert>

    <div class="field">
      <label>服务器 ID</label>
      <UiInput v-model="serverId" placeholder="prod-db" autocomplete="off" />
      <span class="hint">小写字母或数字开头，只能包含小写字母、数字、下划线和连字符。</span>
    </div>

    <div class="grid">
      <div class="field" role="group" :aria-labelledby="fieldId('engine')">
        <label :id="fieldId('engine')">引擎</label>
        <UiSelect v-model="engine" :options="engineOptions" />
      </div>
      <div class="field" role="group" :aria-labelledby="fieldId('mode')">
        <label :id="fieldId('mode')">管理模式</label>
        <UiSelect v-model="mode" :options="modeOptions" />
      </div>
    </div>

    <div class="field">
      <label>管理 DSN</label>
      <UiInputPassword
        v-model="dsn"
        placeholder="mysql://user:pass@host:3306/db 或 postgres://..."
        autocomplete="off"
      />
      <span class="hint">
        DSN 只提交这一次；成功后立即清空，不会在服务器详情或列表中回显。
      </span>
    </div>

    <div class="field">
      <label>输入服务器 ID 确认</label>
      <UiInput v-model="confirm" :placeholder="serverId || '服务器 ID'" autocomplete="off" />
    </div>

    <UiAlert v-if="mode === 'readonly'" type="warning">
      readonly 仍保存管理 DSN，用于列出数据库和账号；创建/删除数据库、授权、改密都会被拒绝。
    </UiAlert>
    <UiAlert v-else type="info">
      adopted 使用该管理凭据直接管理服务器；凭据不足时具体操作会返回明确错误。
    </UiAlert>

    <div class="actions">
      <UiButton :disabled="busy" @click="close">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!valid" @click="submit">
        验证并连接
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-12);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-12);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

</style>
