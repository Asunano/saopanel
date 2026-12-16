<script setup lang="ts">
// One row's image actions: mark, push, export, delete. They live in their own
// component so the images tab keeps one button per row and the tab script stays
// inside its budget. Push moved to ImagePushModal in P10 T3, which also owns the
// saved-registry selector and the progress poller.
import { computed, ref, watch } from 'vue'
import {
  describeDockerError,
  imageExportUrl,
  removeDockerImage,
  saveImage,
  tagImage,
  type DockerImage,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiCheckbox,
  UiInput,
  UiModal,
  UiSelect,
  toast,
} from '../../../components/ui'
import { imageReference } from '../format'
import ImagePushModal from './ImagePushModal.vue'

const props = defineProps<{ image: DockerImage }>()
const emit = defineEmits<{ (e: 'changed'): void }>()

const menuVisible = ref(false)
const tagVisible = ref(false)
const pushVisible = ref(false)
const removeVisible = ref(false)

const reference = computed(() => imageReference(props.image))
const busy = ref(false)
const error = ref('')

const tagTarget = ref('')
const typed = ref('')
const force = ref(false)
const exportResult = ref('')
// The reference a removal targets. An image with several tags must let the
// operator choose one; one tag (or an untagged image) keeps the old behaviour.
const removeTarget = ref('')
const tagOptions = computed(() =>
  (props.image.repo_tags ?? []).map((tag) => ({ label: tag, value: tag })),
)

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
  pushVisible.value = true
}

function openRemove() {
  menuVisible.value = false
  typed.value = ''
  force.value = false
  error.value = ''
  removeTarget.value = reference.value
  removeVisible.value = true
}

function chooseRemoveTarget(value: string) {
  removeTarget.value = value
  typed.value = ''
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

async function submitRemove() {
  const target = removeTarget.value
  if (!target || typed.value.trim() !== target || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await removeDockerImage(target, typed.value.trim(), force.value)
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
    <p class="hint">导出由节点执行，大镜像最长约 5 分钟；期间请保持弹窗打开。</p>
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
    :on-before-cancel="() => !busy"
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

  <ImagePushModal v-model:visible="pushVisible" :image="reference" @changed="emit('changed')" />

  <UiModal
    v-model:visible="removeVisible"
    :title="`删除镜像 · ${reference}`"
    :width="560"
    :footer="false"
    :mask-closable="false"
    :on-before-cancel="() => !busy"
  >
    <UiAlert v-if="error" type="error" title="删除失败">{{ error }}</UiAlert>
    <label v-if="tagOptions.length > 1" class="field">
      <span>选择要删除的标签</span>
      <UiSelect
        :model-value="removeTarget"
        :options="tagOptions"
        :disabled="busy"
        @change="(v) => chooseRemoveTarget(String(v))"
      />
      <span class="hint">只删除所选引用；其余标签继续指向同一个镜像。</span>
    </label>
    <label class="field">
      <span>输入完整引用 <code class="mono">{{ removeTarget }}</code> 确认</span>
      <UiInput v-model="typed" :disabled="busy" @keyup.enter="submitRemove" />
    </label>
    <label class="check">
      <UiCheckbox v-model="force" :disabled="busy">强制删除（force）</UiCheckbox>
    </label>
    <div class="actions">
      <UiButton :disabled="busy" @click="removeVisible = false">取消</UiButton>
      <UiButton
        status="danger"
        :loading="busy"
        :disabled="!removeTarget || typed.trim() !== removeTarget"
        @click="submitRemove"
      >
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

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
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
