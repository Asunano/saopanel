<script setup lang="ts">
// Deleting a project runs `compose down --remove-orphans` and then removes the
// stored file. Volumes survive unless the operator ticks the box, because the
// data in them is usually the point of the project.
import { ref, watch } from 'vue'
import { describeDockerError, removeCompose } from '../../../api/docker'
import { toast } from '../../../components/ui'
import DockerConfirmModal from './DockerConfirmModal.vue'

const props = defineProps<{ visible: boolean; project: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'removed'): void
}>()

const busy = ref(false)
const error = ref('')

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    error.value = ''
  },
)

async function submit(_force: boolean, typedValue: string, removeVolumes = false) {
  if (!props.project || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await removeCompose(props.project, typedValue, removeVolumes)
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
  <DockerConfirmModal
    :visible="visible"
    :title="`删除 Compose 项目 · ${project}`"
    :expected="project"
    description="执行 docker compose down --remove-orphans，删除项目内的容器、网络和面板里的 compose 文件。镜像不会删除；卷默认保留。"
    confirm-label="删除项目"
    allow-volumes
    volumes-label="同时删除项目卷（--volumes，数据不可恢复）"
    :busy="busy"
    :error="error"
    @update:visible="emit('update:visible', $event)"
    @confirm="submit"
  />
</template>
