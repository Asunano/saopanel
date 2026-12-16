<script setup lang="ts">
// The toolbar/row entry for "new container". P11 moved the form into
// CreateContainerModal so the same dialog can create a single container or a
// Compose project; this component is only the trigger and the open state, and
// the call sites keep their props and the `created` event unchanged.
import { ref } from 'vue'
import { UiButton } from '../../../components/ui'
import CreateContainerModal from './CreateContainerModal.vue'

withDefaults(
  defineProps<{
    initialImage?: string
    triggerLabel?: string
    triggerSize?: 'mini' | 'small' | 'medium'
  }>(),
  { initialImage: '', triggerLabel: '创建容器', triggerSize: 'medium' },
)
const emit = defineEmits<{ (e: 'created'): void }>()

const visible = ref(false)
</script>

<template>
  <UiButton type="primary" :size="triggerSize" @click="visible = true">{{ triggerLabel }}</UiButton>

  <CreateContainerModal
    v-model:visible="visible"
    :initial-image="initialImage"
    @created="emit('created')"
  />
</template>
