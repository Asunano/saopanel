<script setup lang="ts">
// The users table also offers a self-service action. It calls the same endpoint
// as the account card, never the admin reset: an admin reset of yourself would
// revoke the browser session doing the reset.
import { ref } from 'vue'
import { UiModal } from '../../../components/ui'
import ChangePasswordForm from './ChangePasswordForm.vue'

defineProps<{
  visible: boolean
  username?: string
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'done'): void
}>()

const busying = ref(false)

function close() {
  if (!busying.value) emit('update:visible', false)
}

function finished() {
  close()
  emit('done')
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="修改我的密码"
    :width="480"
    :footer="false"
    :mask-closable="false"
    :busy="busying"
    @cancel="close"
  >
    <ChangePasswordForm
      v-if="visible"
      :username="username"
      @cancel="close"
      @done="finished"
      @busy="busying = $event"
    />
  </UiModal>
</template>
