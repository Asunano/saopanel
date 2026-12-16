<script setup lang="ts">
// A setting domain owns one save boundary. Dirty state and the footer travel
// together so a page cannot silently save one field while leaving another.
import UiButton from './UiButton.vue'
import UiCard from './UiCard.vue'
import UiTag from './UiTag.vue'

const props = withDefaults(
  defineProps<{
    title: string
    description?: string
    dirty?: boolean
    saving?: boolean
    disabled?: boolean
    error?: string
    saveLabel?: string
    discardLabel?: string
    showFooter?: boolean
    // headerTone marks a header as a risk boundary and tints it, so a section
    // never has to pierce its own head from the page stylesheet.
    headerTone?: 'danger'
  }>(),
  {
    description: '',
    dirty: false,
    saving: false,
    disabled: false,
    error: '',
    saveLabel: '保存更改',
    discardLabel: '放弃',
    showFooter: true,
  },
)

const emit = defineEmits<{
  (e: 'save'): void
  (e: 'discard'): void
}>()
</script>

<template>
  <UiCard class="ui-settings-section" flush>
    <header class="ui-settings-head" :class="{ 'is-danger': headerTone === 'danger' }">
      <div>
        <h2 class="ui-settings-title">{{ title }}</h2>
        <p v-if="description" class="ui-settings-desc">{{ description }}</p>
      </div>
      <UiTag v-if="dirty" size="small" color="orange">未保存</UiTag>
      <slot name="header" />
    </header>
    <div class="ui-settings-body">
      <slot />
    </div>
    <p v-if="error" class="ui-settings-error" role="alert">{{ error }}</p>
    <footer v-if="showFooter" class="ui-settings-savebar">
      <span class="ui-settings-state">
        <slot name="state">{{ dirty ? '有未保存的更改' : '已与当前配置同步' }}</slot>
      </span>
      <div class="ui-settings-actions">
        <slot name="actions">
          <UiButton
            :disabled="disabled || saving || !dirty"
            @click="emit('discard')"
          >
            {{ discardLabel }}
          </UiButton>
          <UiButton
            type="primary"
            :loading="saving"
            :disabled="disabled || !dirty"
            @click="emit('save')"
          >
            {{ saveLabel }}
          </UiButton>
        </slot>
      </div>
    </footer>
  </UiCard>
</template>

<style scoped>
/* The surface is Arco's card (UiCard, flush): bg-2, the library's own border
   and radius, no shadow of ours. Only the box that has to clip the tinted
   header is left here, plus the section's own header/body/savebar geometry. */
.ui-settings-section {
  min-width: 0;
  overflow: hidden;
}

.ui-settings-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border-bottom: 1px solid var(--color-border-2);
}

.ui-settings-head.is-danger {
  background: rgba(var(--danger-6), 0.04);
}

.ui-settings-title {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-weight: 600;
  line-height: 1.4;
}

.ui-settings-desc {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.ui-settings-body {
  min-width: 0;
  padding: 0 var(--sp-16);
}

.ui-settings-error {
  margin: 0;
  padding: var(--sp-8) var(--sp-16);
  border-top: 1px solid rgba(var(--danger-6), 0.24);
  background: rgba(var(--danger-6), 0.08);
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

.ui-settings-savebar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-16);
  padding: var(--sp-12) var(--sp-16);
  border-top: 1px solid var(--color-border-2);
  background: var(--color-fill-1);
}

.ui-settings-state {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.ui-settings-actions {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

@media (max-width: 720px) {
  /* The savebar stretches so its buttons share one height. The header must
     not: it would stretch the status tag into a tall pill. */
  .ui-settings-savebar {
    align-items: stretch;
  }

  .ui-settings-actions {
    justify-content: flex-end;
  }
}
</style>
