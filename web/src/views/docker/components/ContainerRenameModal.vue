<script setup lang="ts">
// Rename is its own modal because the container table's "more" sheet already
// owns the click, and because a rename needs inline validation: the new name
// must match the same allowlist the old one did.
import { computed, ref, watch } from 'vue'
import {
  describeDockerError,
  renameContainer,
  type DockerContainer,
} from '../../../api/docker'
import { UiAlert, UiButton, UiInput, UiModal, toast } from '../../../components/ui'

const props = defineProps<{ visible: boolean; container: DockerContainer | null }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'renamed'): void
}>()

const name = ref('')
const busy = ref(false)
const error = ref('')

const canSubmit = computed(
  () => !!props.container && name.value.trim() !== '' && name.value.trim() !== props.container.name && !busy.value,
)

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    name.value = props.container?.name ?? ''
    error.value = ''
  },
)

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

async function submit() {
  const target = props.container
  if (!target || !canSubmit.value) return
  busy.value = true
  error.value = ''
  try {
    const out = await renameContainer(target.id, name.value.trim())
    toast.success(`已将 ${out.from} 重命名为 ${out.to}`)
    emit('update:visible', false)
    emit('renamed')
  } catch (e) {
    // The dialog stays open and shows this inline; a toast would repeat it.
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="container ? `重命名 · ${container.name}` : '重命名容器'"
    :width="520"
    :busy="busy"
    @cancel="close"
  >
    <UiAlert v-if="error" type="error" title="重命名失败" role="alert">
      {{ error }}
    </UiAlert>

    <p class="hint">
      新名字同样要命中 docker.allowed_containers 白名单；应用商店托管的容器不能改名，
      请通过应用商店升级。
    </p>

    <UiInput v-model="name" placeholder="新的容器名" allow-clear @press-enter="submit" />

    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!canSubmit" @click="submit">
          重命名
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.hint {
  margin: 0 0 var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>
