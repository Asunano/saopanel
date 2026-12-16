<script setup lang="ts">
// One bulk-cleanup button + typed confirmation, shared by containers, images,
// networks, volumes and build cache. Every route takes the fixed literal PRUNE
// and answers the same DockerPruneResult, so the wording can be shared too.
import { ref } from 'vue'
import {
  describeDockerError,
  isDockerPermissionDenied,
  type DockerPruneResult,
} from '../../../api/docker'
import { UiButton, toast } from '../../../components/ui'
import { pruneMessage } from '../format'
import DockerConfirmModal from './DockerConfirmModal.vue'

const props = withDefaults(
  defineProps<{
    label: string
    title: string
    description: string
    confirmLabel: string
    noun: string
    prune: (all: boolean) => Promise<DockerPruneResult>
    allowAll?: boolean
    allLabel?: string
    allHint?: string
    permissionNote?: string
  }>(),
  {
    allowAll: false,
    allLabel: '同时删除未使用的命名卷（all=1）',
    allHint: '命名卷可能保存业务数据；只在确认没有业务需要时打开。',
    permissionNote: '',
  },
)
const emit = defineEmits<{ (e: 'pruned'): void }>()

const visible = ref(false)
const busy = ref(false)
const error = ref('')

// The confirmation lives here whichever control opened it: the default button
// below, or the menu item a caller passes through the `trigger` slot.
function open() {
  error.value = ''
  visible.value = true
}

async function submit(all: boolean) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await props.prune(all)
    toast.success(pruneMessage(props.noun, result))
    visible.value = false
    emit('pruned')
  } catch (e) {
    // The confirmation dialog stays open and shows this inline; a toast would
    // repeat the same sentence.
    error.value = describeDockerError(e)
    // Container prune cannot apply the name allowlist, so the agent answers
    // permission_denied unless allow_all_containers is on. Say that next to
    // the raw reason instead of leaving a generic write-denied message.
    if (isDockerPermissionDenied(e) && props.permissionNote) {
      error.value = `${error.value}；${props.permissionNote}`
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <slot name="trigger" :open="open">
    <UiButton @click="open">{{ label }}</UiButton>
  </slot>

  <DockerConfirmModal
    v-model:visible="visible"
    :title="title"
    expected="PRUNE"
    :description="description"
    :confirm-label="confirmLabel"
    :allow-force="allowAll"
    :force-label="allLabel"
    :force-hint="allHint"
    :busy="busy"
    :error="error"
    @confirm="submit"
  />
</template>
