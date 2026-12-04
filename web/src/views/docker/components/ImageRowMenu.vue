<script setup lang="ts">
// One row's image actions: mark, push, export, delete. They live in their own
// component so the images tab keeps one button per row and the tab script stays
// inside its budget.
import { computed, ref, watch } from 'vue'
import {
  cancelPush,
  describeDockerError,
  getPushStatus,
  imageExportUrl,
  pushImage,
  removeImage,
  saveImage,
  tagImage,
  type DockerImage,
  type DockerPushProgress,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiCheckbox,
  UiInput,
  UiModal,
  UiProgress,
  UiTag,
  toast,
} from '../../../components/ui'
import { imageReference } from '../format'

const props = defineProps<{ image: DockerImage }>()
const emit = defineEmits<{ (e: 'changed'): void }>()

const menuVisible = ref(false)
const tagVisible = ref(false)
const pushVisible = ref(false)
const removeVisible = ref(false)
const exportVisible = ref(false)

const reference = computed(() => imageReference(props.image))
const busy = ref(false)
const error = ref('')

const tagTarget = ref('')
const pushRef = ref('')
const pushUser = ref('')
const pushPass = ref('')
const pushProgress = ref<DockerPushProgress | null>(null)
const pushTimer = ref<number | null>(null)

const typed = ref('')
const force = ref(false)

const exportResult = ref('')

watch(menuVisible, (open) => {
  if (open) error.value = ''
})

function openTag() {
  menuVisible.value = false
  tagTarget.value = reference.value
  error.value = ''
  tagVisible.value = true
}

function openPush() {
  menuVisible.value = false
  pushRef.value = reference.value
  pushUser.value = ''
  pushPass.value = ''
  pushProgress.value = null
  error.value = ''
  pushVisible.value = true
}

function openRemove() {
  menuVisible.value = false
  typed.value = ''
  force.value = false
  error.value = ''
  removeVisible.value = true
}

async function submitTag() {
  if (!tagTarget.value.trim() || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const out = await tagImage(reference.value, tagTarget.value.trim())
    toast.success(`已标记 ${out.target}`)
    tagVisible.value = false
    emit('changed')
  } catch (e) {
    error.value = describeDockerError(e)
    toast.error(`标记失败：${error.value}`)
  } finally {
    busy.value = false
  }
}

function stopTimer() {
  if (pushTimer.value !== null) {
    window.clearInterval(pushTimer.value)
    pushTimer.value = null
  }
}

async function pollPush() {
  try {
    const status = await getPushStatus()
    pushProgress.value = status
    if (!status.running) {
      stopTimer()
      busy.value = false
      if (status.done) {
        toast.success(`已推送 ${status.reference}`)
        pushVisible.value = false
        emit('changed')
      } else if (status.failed) {
        error.value = status.error || '推送失败'
        toast.error(`推送失败：${error.value}`)
      }
    }
  } catch (e) {
    stopTimer()
    busy.value = false
    error.value = describeDockerError(e)
  }
}

async function submitPush() {
  if (!pushRef.value.trim() || busy.value) return
  busy.value = true
  error.value = ''
  try {
    pushProgress.value = await pushImage(pushRef.value.trim(), pushUser.value, pushPass.value)
    pushTimer.value = window.setInterval(() => {
      void pollPush()
    }, 1000)
  } catch (e) {
    busy.value = false
    error.value = describeDockerError(e)
    toast.error(`推送失败：${error.value}`)
  }
}

async function cancelPushRun() {
  try {
    pushProgress.value = await cancelPush()
  } catch (e) {
    error.value = describeDockerError(e)
  }
}

async function submitExport() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  exportResult.value = ''
  try {
    const out = await saveImage(reference.value)
    exportResult.value = `${out.name} · ${out.bytes} 字节`
    const link = document.createElement('a')
    link.href = imageExportUrl(out.name)
    link.download = out.name
    document.body.appendChild(link)
    link.click()
    link.remove()
    toast.success(`已导出 ${out.name}，开始下载`)
  } catch (e) {
    error.value = describeDockerError(e)
    toast.error(`导出失败：${error.value}`)
  } finally {
    busy.value = false
  }
}

async function submitRemove() {
  if (typed.value.trim() !== reference.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await removeImage(reference.value, typed.value.trim(), force.value)
    toast.success(`已删除镜像 ${reference.value}`)
    removeVisible.value = false
    emit('changed')
  } catch (e) {
    error.value = describeDockerError(e)
    toast.error(`删除镜像失败：${error.value}`)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiButton size="mini" @click="menuVisible = true">操作</UiButton>

  <UiModal
    v-model:visible="menuVisible"
    :title="`镜像操作 · ${reference}`"
    :width="520"
    :footer="false"
  >
    <div class="grid">
      <UiButton long @click="openTag">标记（tag）</UiButton>
      <UiButton long @click="openPush">推送到仓库</UiButton>
      <UiButton long :loading="busy" @click="submitExport">导出 tar 并下载</UiButton>
      <UiButton long status="danger" @click="openRemove">删除镜像</UiButton>
    </div>
    <UiAlert v-if="error" type="error" title="操作失败">{{ error }}</UiAlert>
    <p v-if="exportResult" class="hint">已生成 {{ exportResult }}</p>
    <div class="actions">
      <UiButton @click="menuVisible = false">关闭</UiButton>
    </div>
  </UiModal>

  <UiModal
    v-model:visible="tagVisible"
    title="标记镜像"
    :width="560"
    :footer="false"
    :mask-closable="false"
  >
    <UiAlert v-if="error" type="error" title="标记失败">{{ error }}</UiAlert>
    <label class="field">
      <span>新引用（repo:tag）</span>
      <UiInput v-model="tagTarget" :disabled="busy" @keyup.enter="submitTag" />
    </label>
    <p class="hint">标记只是给同一个镜像再加一个名字，不复制层。</p>
    <div class="actions">
      <UiButton :disabled="busy" @click="tagVisible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!tagTarget.trim()" @click="submitTag">
        标记
      </UiButton>
    </div>
  </UiModal>

  <UiModal
    v-model:visible="pushVisible"
    title="推送镜像"
    :width="620"
    :footer="false"
    :mask-closable="false"
  >
    <UiAlert type="info" title="推送需要仓库主机">
      地址必须带仓库主机，例如 <code>registry.example.com/team/app:1.0</code>；
      不填凭据时使用 daemon 已有的登录状态。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="推送失败">{{ error }}</UiAlert>

    <template v-if="!pushProgress">
      <label class="field">
        <span>目标引用</span>
        <UiInput v-model="pushRef" :disabled="busy" />
      </label>
      <label class="field">
        <span>用户名（可选）</span>
        <UiInput v-model="pushUser" :disabled="busy" autocomplete="off" />
      </label>
      <label class="field">
        <span>密码 / Token（可选，不落库、不写审计）</span>
        <UiInput v-model="pushPass" type="password" :disabled="busy" autocomplete="new-password" />
      </label>
      <div class="actions">
        <UiButton :disabled="busy" @click="pushVisible = false">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!pushRef.trim()" @click="submitPush">
          开始推送
        </UiButton>
      </div>
    </template>

    <template v-else>
      <div class="progress">
        <div class="progress-head">
          <span class="mono">{{ pushProgress.reference }}</span>
          <UiTag v-if="pushProgress.done" size="small" color="green">完成</UiTag>
          <UiTag v-else-if="pushProgress.failed" size="small" color="red">失败</UiTag>
          <UiTag v-else-if="pushProgress.canceled" size="small" color="orange">已取消</UiTag>
          <UiTag v-else size="small" color="arcoblue">{{ pushProgress.phase }}</UiTag>
        </div>
        <UiProgress :percent="Math.round(pushProgress.percent)" :show-text="false" size="large" />
        <div class="facts">
          <span>层 {{ pushProgress.layers_done }}/{{ pushProgress.layers_total }}</span>
          <span v-if="pushProgress.status" class="mono">{{ pushProgress.status }}</span>
        </div>
        <div class="actions">
          <UiButton v-if="pushProgress.running" size="small" @click="cancelPushRun">取消推送</UiButton>
          <UiButton v-else size="small" @click="pushVisible = false">关闭</UiButton>
        </div>
      </div>
    </template>
  </UiModal>

  <UiModal
    v-model:visible="exportVisible"
    title="导出镜像"
    :width="520"
    :footer="false"
  >
    <UiAlert v-if="error" type="error" title="导出失败">{{ error }}</UiAlert>
    <p class="hint">导出会生成一个 tar 并开始下载，文件在面板目录保留 24 小时。</p>
    <div class="actions">
      <UiButton @click="exportVisible = false">关闭</UiButton>
    </div>
  </UiModal>

  <UiModal
    v-model:visible="removeVisible"
    :title="`删除镜像 · ${reference}`"
    :width="560"
    :footer="false"
    :mask-closable="false"
  >
    <UiAlert v-if="error" type="error" title="删除失败">{{ error }}</UiAlert>
    <label class="field">
      <span>输入完整引用 <code class="mono">{{ reference }}</code> 确认</span>
      <UiInput v-model="typed" :disabled="busy" @keyup.enter="submitRemove" />
    </label>
    <label class="check">
      <UiCheckbox v-model="force" :disabled="busy">强制删除（force）</UiCheckbox>
    </label>
    <div class="actions">
      <UiButton :disabled="busy" @click="removeVisible = false">取消</UiButton>
      <UiButton status="danger" :loading="busy" :disabled="typed.trim() !== reference" @click="submitRemove">
        删除
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-8);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.field span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.check {
  display: flex;
  margin-top: var(--sp-12);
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

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
