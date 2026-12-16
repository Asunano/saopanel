<script setup lang="ts">
// Shared typed confirmation for destructive Docker calls. The backend checks
// the same token again; this dialog exists so a routine click cannot delete a
// container, an image, a Compose project, or pruned layers by accident.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  UiSwitch,
} from '../../../components/ui'

const props = withDefaults(
  defineProps<{
    title: string
    expected: string
    description?: string
    confirmLabel?: string
    danger?: boolean
    allowForce?: boolean
    forceLabel?: string
    forceHint?: string
    allowVolumes?: boolean
    volumesLabel?: string
    busy?: boolean
    error?: string
  }>(),
  {
    description: '',
    confirmLabel: '确认删除',
    danger: true,
    allowForce: false,
    forceLabel: '强制删除（force）',
    forceHint: '只在已经确认没有其他容器/镜像引用时使用。',
    allowVolumes: false,
    volumesLabel: '同时删除匿名卷（remove_volumes）',
    busy: false,
    error: '',
  },
)
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'confirm', force: boolean, typedValue: string, removeVolumes: boolean): void
}>()

const typed = ref('')
const force = ref(false)
const removeVolumes = ref(false)
const ready = computed(
  () => !!props.expected && typed.value.trim() === props.expected && !props.busy,
)

watch(
  [visible, () => props.expected],
  ([open]) => {
    if (!open) return
    typed.value = ''
    force.value = false
    removeVolumes.value = false
  },
)

function submit() {
  if (!ready.value) return
  emit('confirm', force.value, typed.value.trim(), removeVolumes.value)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="600"
    :footer="false"
    :mask-closable="!busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert
      :type="danger ? 'warning' : 'info'"
      :title="danger ? '此操作不可撤销' : '请确认操作'"
    >
      {{ description }}
    </UiAlert>

    <UiAlert v-if="error" type="error" title="操作失败">
      {{ error }}
    </UiAlert>

    <div class="target">
      <span class="hint">需要输入的目标</span>
      <code class="mono">{{ expected || '—' }}</code>
    </div>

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

    <label v-if="allowForce" class="force">
      <UiSwitch v-model="force" :disabled="busy" />
      <span>
        <strong>{{ forceLabel }}</strong>
        <span class="hint block">{{ forceHint }}</span>
      </span>
    </label>

    <label v-if="allowVolumes" class="force">
      <UiSwitch v-model="removeVolumes" :disabled="busy" />
      <span>
        <strong>{{ volumesLabel }}</strong>
        <span class="hint block">
          只删除 Docker 为这个容器创建的匿名卷；命名卷（named volume）始终保留。
        </span>
      </span>
    </label>

    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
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
.target,
.field,
.force {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.target {
  gap: var(--sp-4);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

.force {
  flex-direction: row;
  align-items: flex-start;
}

.field > span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.block {
  display: block;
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
  font-size: var(--fs-hint);
}

</style>
