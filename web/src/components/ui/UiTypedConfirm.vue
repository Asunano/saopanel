<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import UiAlert from './UiAlert.vue'
import UiButton from './UiButton.vue'
import UiInput from './UiInput.vue'
import UiModal from './UiModal.vue'

const props = withDefaults(
  defineProps<{
    title: string
    expected: string
    description: string
    confirmLabel?: string
    danger?: boolean
    busy?: boolean
    error?: string
  }>(),
  { confirmLabel: '确认', danger: false, busy: false, error: '' },
)
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'confirm', typed: string): void; (e: 'cancel'): void }>()
const typed = ref('')

// Closing from the dialog itself (the X, Escape, the mask) is a cancel, and a
// busy dialog does not close: the caller may still be applying the change.
function onCancel(): void {
  if (props.busy) return
  visible.value = false
  emit('cancel')
}

const ready = computed(
  () => !!props.expected && typed.value.trim() === props.expected && !props.busy,
)

watch(visible, (open) => {
  if (open) typed.value = ''
})

function submit() {
  if (ready.value) emit('confirm', typed.value.trim())
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="560"
    :footer="false"
    :mask-closable="!busy"
    @cancel="onCancel"
  >
    <UiAlert :type="danger ? 'warning' : 'info'" :title="danger ? '高风险操作' : '请确认'">
      {{ description }}
    </UiAlert>
    <UiAlert v-if="error" type="error" title="操作失败">{{ error }}</UiAlert>
    <!-- Optional extra decisions (a switch, a result block) sit between the
         explanation and the typed gate, so one dialog still asks once. -->
    <slot />
    <label class="field">
      <span>输入 <code class="mono">{{ expected }}</code> 确认</span>
      <UiInput
        v-model="typed"
        :placeholder="expected"
        autocomplete="off"
        :disabled="busy"
        @keyup.enter="submit"
      />
    </label>
    <div class="actions">
      <UiButton :disabled="busy" @click="onCancel">取消</UiButton>
      <UiButton
        type="primary"
        :status="danger ? 'danger' : 'normal'"
        :loading="busy"
        :disabled="!ready"
        @click="submit"
      >
        {{ confirmLabel }}
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-24);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
}
</style>
