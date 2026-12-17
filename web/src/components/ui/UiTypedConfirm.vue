<script setup lang="ts">
// Typed confirmation for irreversible actions. The dialog reuses UiModal's
// close guard and footer convention: `busy` blocks the mask, Escape, the close
// button and cancel, the error stays inline in the body, and the decision
// buttons live in `#footer` so they never scroll away on a short screen.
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

// The phrase is shown and compared without surrounding whitespace: a stray
// space in a task name or URL must neither require an invisible character nor
// turn an empty target into a confirmation the operator can satisfy.
const expected = computed(() => props.expected.trim())

// Closing from the dialog itself (the X, Escape, the mask) is a cancel, and a
// busy dialog does not close: the caller may still be applying the change.
// UiModal's busy guard already blocks Arco's cancel event; this check also
// covers a direct call from the cancel button.
function onCancel(): void {
  if (props.busy) return
  visible.value = false
  emit('cancel')
}

const ready = computed(
  () => expected.value !== '' && typed.value.trim() === expected.value && !props.busy,
)

// Reopening starts empty; changing the target while the dialog is open drops a
// phrase that was typed for the previous target.
watch([visible, expected], ([open]) => {
  if (open) typed.value = ''
})

function submit() {
  if (!ready.value) return
  emit('confirm', typed.value.trim())
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="560"
    :busy="busy"
    @cancel="onCancel"
  >
    <UiAlert :type="danger ? 'warning' : 'info'" :title="danger ? '高风险操作' : '请确认'">
      {{ description }}
    </UiAlert>
    <UiAlert v-if="error" type="error" title="操作失败" role="alert">{{ error }}</UiAlert>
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
    <template #footer>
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
    </template>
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
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
}
</style>
