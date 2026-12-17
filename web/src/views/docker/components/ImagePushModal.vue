<script setup lang="ts">
// Push one image. The credential comes either from a saved panel registry
// (only its id crosses the network) or from the temporary fields the previous
// form offered. The progress poller lives here so the row menu stays small.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  cancelPush,
  describeDockerError,
  getPushStatus,
  pushImage,
  type DockerPushProgress,
} from '../../../api/docker'
import { listDockerRegistries, registryHost, type DockerRegistryView } from '../../../api/dockerRegistries'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiModal,
  UiProgress,
  UiSelect,
  UiTag,
  toast,
} from '../../../components/ui'

const props = defineProps<{ image: string }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'changed'): void }>()

const pushRef = ref('')
const pushUser = ref('')
const pushPass = ref('')
const registryId = ref('')
const registries = ref<DockerRegistryView[]>([])
const progress = ref<DockerPushProgress | null>(null)
const timer = ref<number | null>(null)
const busy = ref(false)
const error = ref('')
let unmounted = false

const savedOptions = computed(() => [
  { label: '临时凭据（不保存）', value: '' },
  ...registries.value
    .filter((item) => item.has_password)
    .map((item) => ({ label: `${item.name || item.url} · ${item.username}`, value: item.id })),
])
const usesSaved = computed(() => registryId.value !== '')

// The registry host a reference will really reach. A Docker Hub short name
// (`nginx`, `myuser/app:1.0`) carries no host in its text and Docker resolves
// it to docker.io, so it is not a mismatch against a saved Hub row. A
// qualified first segment keeps registryHost's own normalization.
function referenceHost(reference: string): string {
  const value = reference.trim().toLowerCase()
  if (!value.includes('/')) return 'docker.io'
  const first = value.split('/')[0]
  const qualified = first.includes('.') || first.includes(':') || first === 'localhost'
  return qualified ? registryHost(value) : 'docker.io'
}

// The host a saved row's credential belongs to. Stored rows are host[:port]; a
// scheme is stripped in case an older row kept one. A single-label row stays ''
// on purpose: it matches no reference, so its credential is never injected.
function savedRegistryHost(item: DockerRegistryView): string {
  return registryHost(item.url.replace(/^https?:\/\//i, ''))
}

// A saved credential belongs to one registry host. When the target reference
// names another host, the selection must not travel with the push: the panel
// would inject the old registry's password for the new host. The agent refuses
// that with a 422; the dialog drops the selection before it can be submitted.
const hostMismatch = computed(() => {
  const item = registries.value.find((row) => row.id === registryId.value)
  if (!item) return false
  return referenceHost(pushRef.value) !== savedRegistryHost(item)
})
const reselectNotice = ref('')

watch(hostMismatch, (mismatch) => {
  if (!mismatch) return
  registryId.value = ''
  reselectNotice.value =
    '目标引用的仓库主机与所选仓库不一致，已清空凭据来源；请重新选择仓库，或改用临时凭据。'
})

watch(registryId, (id) => {
  if (id) reselectNotice.value = ''
})

watch(visible, (open) => {
  if (!open) return
  pushRef.value = props.image
  pushUser.value = ''
  pushPass.value = ''
  progress.value = null
  error.value = ''
  registryId.value = ''
  reselectNotice.value = ''
  void loadRegistries()
  void attachRunning()
})

function loadRegistries() {
  listDockerRegistries()
    .then((rows) => {
      registries.value = rows
      // Preselect the saved row that matches the host the reference reaches;
      // the operator can still switch to temporary credentials.
      const host = referenceHost(pushRef.value)
      const match = rows.find((item) => item.has_password && savedRegistryHost(item) === host)
      if (match) registryId.value = match.id
    })
    .catch(() => {
      // A registry list failure must not block a push with temporary
      // credentials, which is the pre-T3 behaviour.
      registries.value = []
    })
}

function stopTimer() {
  if (timer.value !== null) {
    window.clearInterval(timer.value)
    timer.value = null
  }
}

function startTimer() {
  stopTimer()
  timer.value = window.setInterval(() => void poll(), 1000)
}

// Re-attach to a push that is still running on the agent: the dialog can be
// left behind by a route change, and the agent keeps uploading. Without this
// the operator could neither see it nor cancel it.
async function attachRunning(): Promise<void> {
  try {
    const status = await getPushStatus()
    if (unmounted || !visible.value || busy.value || progress.value) return
    if (!status.running) return
    progress.value = status
    busy.value = true
    startTimer()
  } catch {
    // A status failure must not block a push with fresh credentials.
  }
}

onBeforeUnmount(stopTimer)
onBeforeUnmount(() => {
  unmounted = true
})

async function poll() {
  try {
    const status = await getPushStatus()
    progress.value = status
    if (status.running) return
    stopTimer()
    busy.value = false
    if (status.done) {
      toast.success(`已推送 ${status.reference}`)
      visible.value = false
      emit('changed')
    } else if (status.failed) {
      // The dialog stays open and shows this inline; a toast would repeat it.
      error.value = status.error || '推送失败'
    }
  } catch (e) {
    stopTimer()
    busy.value = false
    error.value = describeDockerError(e)
  }
}

async function submit() {
  const ref = pushRef.value.trim()
  if (!ref || busy.value || hostMismatch.value) return
  busy.value = true
  error.value = ''
  try {
    progress.value = await pushImage(
      ref,
      usesSaved.value ? '' : pushUser.value,
      usesSaved.value ? '' : pushPass.value,
      registryId.value,
    )
    startTimer()
  } catch (e) {
    busy.value = false
    error.value = describeDockerError(e)
  }
}

async function cancel() {
  try {
    progress.value = await cancelPush()
  } catch (e) {
    error.value = describeDockerError(e)
  }
}
</script>

<template>
  <UiModal
    v-model:visible="visible"
    title="推送镜像"
    :width="620"
    :busy="busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert type="info" title="推送需要仓库主机">
      地址必须带仓库主机，例如 <code>registry.example.com/team/app:1.0</code>。
      选择已保存仓库时，浏览器只发送仓库 id，密码由面板注入。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="推送失败" role="alert">{{ error }}</UiAlert>

    <template v-if="!progress">
      <label class="field">
        <span>目标引用</span>
        <UiInput v-model="pushRef" :disabled="busy" />
      </label>
      <label class="field">
        <span>凭据来源</span>
        <UiSelect v-model="registryId" :options="savedOptions" :disabled="busy" />
        <span class="hint">
          已保存仓库在「仓库」标签管理；没有匹配项时仍可用临时凭据。
        </span>
        <span v-if="reselectNotice" class="hint" role="status">{{ reselectNotice }}</span>
      </label>
      <template v-if="!usesSaved">
        <label class="field">
          <span>用户名（临时，不落库）</span>
          <UiInput v-model="pushUser" :disabled="busy" autocomplete="off" />
        </label>
        <label class="field">
          <span>密码 / Token（临时，不落库、不写审计）</span>
          <UiInputPassword v-model="pushPass" :disabled="busy" autocomplete="new-password" />
        </label>
      </template>
    </template>

    <template v-else>
      <div class="progress" aria-live="polite">
        <div class="progress-head">
          <span class="mono">{{ progress.reference }}</span>
          <UiTag v-if="progress.done" size="small" color="green">完成</UiTag>
          <UiTag v-else-if="progress.failed" size="small" color="red">失败</UiTag>
          <UiTag v-else-if="progress.canceled" size="small" color="orange">已取消</UiTag>
          <UiTag v-else size="small" color="arcoblue">{{ progress.phase }}</UiTag>
        </div>
        <!-- Arco's percent is a 0–1 ratio; the agent reports 0–100. -->
        <UiProgress
          :percent="Math.min(1, Math.max(0, Math.round(progress.percent) / 100))"
          :show-text="false"
          size="large"
        />
        <div class="facts">
          <span>层 {{ progress.layers_done }}/{{ progress.layers_total }}</span>
          <span v-if="progress.status" class="mono">{{ progress.status }}</span>
        </div>
      </div>
    </template>

    <template #footer>
      <div v-if="!progress" class="actions">
        <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy"
          :disabled="!pushRef.trim() || hostMismatch"
          @click="submit"
        >
          开始推送
        </UiButton>
      </div>
      <div v-else class="actions">
        <UiButton v-if="progress.running" size="small" @click="cancel">取消推送</UiButton>
        <UiButton v-else size="small" @click="visible = false">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.field > span:first-child {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.progress {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.progress-head,
.facts,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.facts {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}
</style>
