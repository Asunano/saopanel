<script setup lang="ts">
// Deleting a project runs `compose down --remove-orphans` and then removes the
// stored file. Volumes survive unless the operator ticks the box, because the
// data in them is usually the point of the project.
import { computed, ref, watch } from 'vue'
import { describeDockerError, removeCompose } from '../../../api/docker'
import { UiAlert, UiButton, UiCheckbox, UiInput, UiModal, toast } from '../../../components/ui'

const props = defineProps<{ visible: boolean; project: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'removed'): void
}>()

const typed = ref('')
const removeVolumes = ref(false)
const busy = ref(false)
const error = ref('')

const ready = computed(
  () => !!props.project && typed.value.trim() === props.project && !busy.value,
)

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    typed.value = ''
    removeVolumes.value = false
    error.value = ''
  },
)

async function submit() {
  if (!ready.value) return
  busy.value = true
  error.value = ''
  try {
    await removeCompose(props.project, typed.value.trim(), removeVolumes.value)
    toast.success(`已删除 Compose 项目 ${props.project}`)
    emit('update:visible', false)
    emit('removed')
  } catch (e) {
    // The dialog stays open with the inline alert; a second toast would repeat it.
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`删除 Compose 项目 · ${project}`"
    :width="560"
    :mask-closable="!busy"
    :footer="false"
    @cancel="!busy && emit('update:visible', false)"
  >
    <UiAlert type="warning" title="会删除容器与网络">
      执行 <code>docker compose down --remove-orphans</code>，删除项目内的容器、网络和面板里的
      compose 文件。镜像不会删除；卷默认保留。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="删除失败">{{ error }}</UiAlert>

    <label class="field">
      <span>输入项目名 <code class="mono">{{ project }}</code> 确认</span>
      <UiInput v-model="typed" :disabled="busy" autocomplete="off" @keyup.enter="submit" />
    </label>

    <label class="check">
      <UiCheckbox v-model="removeVolumes" :disabled="busy">
        同时删除项目卷（<code>--volumes</code>，数据不可恢复）
      </UiCheckbox>
    </label>

    <div class="actions">
      <UiButton :disabled="busy" @click="emit('update:visible', false)">取消</UiButton>
      <UiButton status="danger" :loading="busy" :disabled="!ready" @click="submit">
        删除项目
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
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
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}
</style>
