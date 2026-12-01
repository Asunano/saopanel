<script setup lang="ts">
import PageHeader from './PageHeader.vue'
import PageShell from './PageShell.vue'
import UiCard from './UiCard.vue'
import UiError from './UiError.vue'
import UiForm from './UiForm.vue'
import UiLoading from './UiLoading.vue'

// form = header + one card holding the form + a sticky action bar. The bar is
// part of the template because "where do I click save" must not be a decision
// each page makes.
withDefaults(
  defineProps<{
    title: string
    description?: string
    error?: string
    model?: Record<string, unknown>
    rules?: Record<string, unknown>
    disabled?: boolean
    loading?: boolean
  }>(),
  { model: () => ({}), disabled: false, loading: false },
)
</script>

<template>
  <PageShell form>
    <PageHeader :title="title" :description="description">
      <template v-if="$slots.extra" #extra>
        <slot name="extra" />
      </template>
    </PageHeader>

    <UiError v-if="error">{{ error }}</UiError>

    <UiCard :bordered="false">
      <div v-if="loading" class="form-loading">
        <UiLoading />
      </div>
      <UiForm v-else :model="model" :rules="rules" :disabled="disabled" layout="vertical">
        <slot />
      </UiForm>
    </UiCard>

    <footer class="form-actions">
      <slot name="actions" />
    </footer>
  </PageShell>
</template>

<style scoped>
.form-loading {
  display: flex;
  justify-content: center;
  padding: var(--sp-32);
}

.form-actions {
  position: sticky;
  bottom: 0;
  margin-top: auto;
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  padding: var(--sp-12) var(--sp-16);
  border: 1px solid var(--color-border);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
}
</style>
