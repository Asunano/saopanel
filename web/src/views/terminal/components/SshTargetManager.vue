<script setup lang="ts">
// External SSH targets (P9-4): list, probe/confirm and delete. The create/edit
// form is a child component; this one never holds a password or private key.
import { ref, watch } from 'vue'
import {
  EmptyState,
  UiAlert,
  UiButton,
  UiEmpty,
  UiModal,
  UiPopconfirm,
  UiSkeleton,
  UiTable,
  UiTag,
  toast,
} from '../../../components/ui'
import {
  confirmSshHostKey,
  deleteSshTarget,
  listSshTargets,
  probeSshTarget,
  type SshProbe,
  type SshTarget,
} from '../../../api/ssh'
import { describeApiError } from '../../../errors'
import SshTargetFormDialog from './SshTargetFormDialog.vue'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'changed'): void
}>()

const targets = ref<SshTarget[]>([])
const loading = ref(false)
const error = ref('')
const probeError = ref('')
const formOpen = ref(false)
const editing = ref<SshTarget | null>(null)
const probeOpen = ref(false)
const probing = ref(false)
const probe = ref<SshProbe | null>(null)
const probeTarget = ref<SshTarget | null>(null)
let loadToken = 0

// A target is one row: name, the address it dials, its two states and the
// three actions. Density is the library's own `size`, not a row skin.
const columns = [
  { title: '名称', dataIndex: 'name', slotName: 'name', width: 140 },
  { title: '目标', dataIndex: 'host', slotName: 'target' },
  { title: '认证与主机密钥', slotName: 'state', width: 190 },
  { title: '操作', slotName: 'actions', width: 210 },
]

async function load() {
  const token = ++loadToken
  loading.value = true
  error.value = ''
  try {
    const result = await listSshTargets()
    if (token !== loadToken) return
    targets.value = result
  } catch (e) {
    if (token !== loadToken) return
    error.value = describeApiError(e)
  } finally {
    if (token === loadToken) loading.value = false
  }
}

function openCreate() {
  editing.value = null
  formOpen.value = true
}

function openEdit(target: SshTarget) {
  editing.value = target
  formOpen.value = true
}

async function afterSave() {
  await load()
  emit('changed')
}

async function remove(target: SshTarget) {
  try {
    await deleteSshTarget(target.id)
    toast.success('SSH 目标已删除')
    await afterSave()
  } catch (e) {
    toast.error(describeApiError(e))
  }
}

async function runProbe(target: SshTarget) {
  probeTarget.value = target
  probe.value = null
  probing.value = true
  probeError.value = ''
  error.value = ''
  try {
    probe.value = await probeSshTarget(target.id)
    probeOpen.value = true
  } catch (e) {
    error.value = describeApiError(e)
  } finally {
    probing.value = false
  }
}

async function confirmProbe() {
  if (!probe.value || !probeTarget.value || probing.value) return
  probing.value = true
  probeError.value = ''
  try {
    await confirmSshHostKey(probeTarget.value.id, probe.value.fingerprint)
    toast.success('主机密钥已确认')
    probeOpen.value = false
    await afterSave()
  } catch (e) {
    probeError.value = describeApiError(e)
  } finally {
    probing.value = false
  }
}

watch(
  () => props.visible,
  (open) => {
    if (open) void load()
  },
)

function close() {
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="外部 SSH 目标"
    :width="760"
    :mask-closable="false"
    @cancel="close"
  >
    <UiAlert v-if="error && targets.length" type="error" title="读取 SSH 目标失败">
      {{ error }}
    </UiAlert>

    <p class="hint">
      密码/私钥仅在保存时提交一次，面板加密存储且不再回显；连接前必须先探测并确认主机密钥。
    </p>

    <div class="toolbar">
      <UiButton type="primary" @click="openCreate">添加 SSH 目标</UiButton>
      <UiButton :loading="loading" @click="load">刷新</UiButton>
    </div>

    <UiTable
      :columns="columns"
      :data="targets"
      :loading="loading"
      :pagination="false"
      row-key="id"
      size="small"
    >
      <template #name="{ record }">
        <strong>{{ record.name }}</strong>
      </template>
      <template #target="{ record }">
        <span class="mono">{{ record.user }}@{{ record.host }}:{{ record.port }}</span>
      </template>
      <template #state="{ record }">
        <div class="state">
          <UiTag size="small" :color="record.auth_type === 'key' ? 'arcoblue' : 'gray'">
            {{ record.auth_type === 'key' ? '私钥' : '密码' }}
          </UiTag>
          <UiTag size="small" :color="record.host_fingerprint ? 'green' : 'orange'">
            {{ record.host_fingerprint ? '主机密钥已确认' : '主机密钥未确认' }}
          </UiTag>
          <span v-if="record.proxy_jump" class="hint">经跳板</span>
        </div>
      </template>
      <template #actions="{ record }">
        <div class="row-actions">
          <UiButton
            size="small"
            :loading="probing"
            :aria-label="`${record.host_fingerprint ? '重新探测' : '探测并确认'} SSH 目标 ${record.name}`"
            @click="runProbe(record)"
          >
            {{ record.host_fingerprint ? '重新探测' : '探测并确认' }}
          </UiButton>
          <UiButton size="small" :aria-label="`编辑 SSH 目标 ${record.name}`" @click="openEdit(record)">
            编辑
          </UiButton>
          <UiPopconfirm content="删除该 SSH 目标并断开它的会话？" @ok="remove(record)">
            <UiButton size="small" status="danger" :aria-label="`删除 SSH 目标 ${record.name}`">
              删除
            </UiButton>
          </UiPopconfirm>
        </div>
      </template>
      <template #empty>
        <!-- A bare "正在读取…" named nothing: the placeholder is the table's own shape. -->
        <UiSkeleton v-if="loading" :animation="true" />
        <EmptyState
          v-else-if="error"
          kind="error"
          title="读取 SSH 目标失败"
          :reason="error"
          next="确认节点在线与管理员权限后重试。"
        >
          <template #actions>
            <UiButton type="primary" :loading="loading" @click="load">重试</UiButton>
          </template>
        </EmptyState>
        <UiEmpty v-else description="还没有外部 SSH 目标" />
      </template>
    </UiTable>

    <template #footer>
      <div class="actions">
        <UiButton @click="close">关闭</UiButton>
      </div>
    </template>
  </UiModal>

  <SshTargetFormDialog
    v-model:visible="formOpen"
    :target="editing"
    :targets="targets"
    @saved="afterSave"
  />

  <UiModal
    v-model:visible="probeOpen"
    title="确认主机密钥"
    :width="520"
    :mask-closable="false"
    :busy="probing"
  >
    <p class="hint">
      请与服务器管理员核对下面的 SHA256 指纹。确认后该密钥会被固定，之后不匹配的连接会被拒绝。
    </p>
    <p v-if="probeTarget" class="mono probe-target">
      {{ probeTarget.user }}@{{ probe?.host }}:{{ probe?.port }}
    </p>
    <p v-if="probe" class="fingerprint">{{ probe.fingerprint }}</p>
    <UiAlert v-if="probeError" type="error" title="探测或确认失败">
      {{ probeError }}
    </UiAlert>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="probing" @click="probeOpen = false">取消</UiButton>
        <UiButton type="primary" :loading="probing" @click="confirmProbe">确认并保存</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped src="./SshTargetManager.css"></style>
