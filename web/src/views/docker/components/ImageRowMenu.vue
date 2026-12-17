<script setup lang="ts">
// One row's image actions: mark, push, export, delete. They live in their own
// component so the images tab keeps one trigger per row; the trigger is the
// shared RowActions dropdown (menu roles and keys live there), while the
// dialogs own their own inline error and busy state.
import { computed, ref } from 'vue'
import {
  describeDockerError,
  imageExportUrl,
  removeDockerImage,
  saveImage,
  tagImage,
  type DockerImage,
} from '../../../api/docker'
import {
  RowActions,
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiSelect,
  UiTag,
  toast,
  type RowActionItem,
} from '../../../components/ui'
import { imageReference } from '../format'
import DockerConfirmModal from './DockerConfirmModal.vue'
import ImagePushModal from './ImagePushModal.vue'

const props = defineProps<{ image: DockerImage }>()
const emit = defineEmits<{ (e: 'changed'): void }>()

const tagVisible = ref(false)
const pushVisible = ref(false)
const exportVisible = ref(false)
const removeVisible = ref(false)

const reference = computed(() => imageReference(props.image))
const busy = ref(false)
const error = ref('')

const tagTarget = ref('')
const exportResult = ref('')
// The reference a removal targets. An image with several tags must let the
// operator choose one; one tag (or an untagged image) keeps the old behaviour.
const removeTarget = ref('')
const tagOptions = computed(() =>
  (props.image.repo_tags ?? []).map((tag) => ({ label: tag, value: tag })),
)
const removeDescription = computed(() =>
  `删除镜像 ${removeTarget.value || reference.value} 会移除这个引用指向的镜像层；` +
  '如果还有其他标签指向同一个镜像，它们仍保留。请输入完整引用确认。',
)

const menuActions = computed<RowActionItem[]>(() => {
  const locked = busy.value
  const title = locked ? '正在执行其他操作，请等待完成' : undefined
  return [
    { key: 'tag', label: '标记（tag）', disabled: locked, title },
    { key: 'push', label: '推送到仓库', disabled: locked, title },
    { key: 'export', label: '导出 tar 并下载', disabled: locked, title },
    { key: 'remove', label: '删除镜像', danger: true, dividerBefore: true, disabled: locked, title },
  ]
})

function onMenuAction(key: string) {
  if (busy.value) return
  if (key === 'tag') openTag()
  else if (key === 'push') pushVisible.value = true
  else if (key === 'export') openExport()
  else if (key === 'remove') openRemove()
}

function openTag() {
  tagTarget.value = reference.value
  error.value = ''
  tagVisible.value = true
}

function openExport() {
  exportResult.value = ''
  error.value = ''
  exportVisible.value = true
}

function openRemove() {
  removeTarget.value = reference.value
  error.value = ''
  removeVisible.value = true
}

function chooseRemoveTarget(value: string) {
  removeTarget.value = value
}

async function submitTag() {
  const target = tagTarget.value.trim()
  if (!target || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await tagImage(reference.value, tagTarget.value.trim())
    toast.success(`已标记为 ${target}`)
    tagVisible.value = false
    emit('changed')
  } catch (e) {
    // The dialog stays open and shows this inline; a toast would repeat it.
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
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
  } finally {
    busy.value = false
  }
}

async function submitRemove(force: boolean, typedValue: string) {
  const target = removeTarget.value
  if (!target || busy.value || typedValue.trim() !== target) return
  busy.value = true
  error.value = ''
  try {
    await removeDockerImage(target, typedValue.trim(), force)
    toast.success(`已删除镜像 ${target}`)
    removeVisible.value = false
    emit('changed')
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <RowActions
    :actions="menuActions"
    :max-visible="0"
    trigger-text="操作"
    menu-label="镜像操作"
    @action="onMenuAction"
  />

  <UiModal
    v-model:visible="tagVisible"
    title="标记镜像"
    :width="560"
    :busy="busy"
    @cancel="!busy && (tagVisible = false)"
  >
    <UiAlert v-if="error" type="error" title="标记失败" role="alert">{{ error }}</UiAlert>
    <div class="field">
      <span>新引用（repo:tag）</span>
      <UiInput
        v-model="tagTarget"
        aria-label="新引用（repo:tag）"
        :disabled="busy"
        @keyup.enter="submitTag"
      />
    </div>
    <p class="hint">标记只是给同一个镜像再加一个名字，不复制层。</p>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="tagVisible = false">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!tagTarget.trim()" @click="submitTag">
          标记
        </UiButton>
      </div>
    </template>
  </UiModal>

  <ImagePushModal v-model:visible="pushVisible" :image="reference" @changed="emit('changed')" />

  <UiModal
    v-model:visible="exportVisible"
    :title="`导出镜像 · ${reference}`"
    :width="520"
    :busy="busy"
    @cancel="!busy && (exportVisible = false)"
  >
    <UiAlert type="info" title="导出为 tar 归档">
      导出由节点执行，大镜像最长约 5 分钟；期间请保持弹窗打开。下载链接在节点生成后立即开始。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="导出失败" role="alert">{{ error }}</UiAlert>
    <UiAlert v-if="exportResult" type="success" title="已生成">
      {{ exportResult }}
    </UiAlert>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="exportVisible = false">关闭</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="busy" @click="submitExport">
          {{ busy ? '导出中…' : '导出 tar 并下载' }}
        </UiButton>
      </div>
    </template>
  </UiModal>

  <DockerConfirmModal
    v-model:visible="removeVisible"
    :title="`删除镜像 · ${reference}`"
    :expected="removeTarget"
    :description="removeDescription"
    confirm-label="删除镜像"
    allow-force
    force-label="强制删除（force）"
    :busy="busy"
    :error="error"
    @confirm="submitRemove"
  >
    <div v-if="tagOptions.length > 1" class="field">
      <span>选择要删除的标签</span>
      <UiSelect
        :model-value="removeTarget"
        :options="tagOptions"
        :disabled="busy"
        aria-label="选择要删除的标签"
        @change="(v) => chooseRemoveTarget(String(v))"
      />
      <span class="hint">只删除所选引用；其余标签继续指向同一个镜像。</span>
    </div>
  </DockerConfirmModal>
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

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
