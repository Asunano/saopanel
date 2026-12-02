<script setup lang="ts">
// Title, one-line subtitle, and a right-aligned action area. List pages use
// `compact`: the title stays the page token, while the description is one line
// (optionally expandable) so the table starts where the operator expects it.
import { ref, useId } from 'vue'

withDefaults(
  defineProps<{
    title: string
    description?: string
    compact?: boolean
    descriptionCollapsible?: boolean
  }>(),
  { description: '', compact: false, descriptionCollapsible: false },
)

const open = ref(false)
const descriptionId = `page-header-desc-${useId().replace(/[^a-zA-Z0-9_-]/g, '')}`
</script>

<template>
  <header class="page-header" :class="{ 'is-compact': compact }">
    <div class="page-header-text">
      <h1 class="page-header-title">{{ title }}</h1>
      <div v-if="description" class="page-header-desc-row">
        <p
          :id="descriptionId"
          class="page-header-desc"
          :class="{ 'is-open': open }"
          :title="compact && !open ? description : undefined"
        >
          {{ description }}
        </p>
        <button
          v-if="compact && descriptionCollapsible"
          type="button"
          class="page-header-toggle"
          :aria-expanded="open"
          :aria-controls="descriptionId"
          @click="open = !open"
        >
          {{ open ? '收起说明' : '展开说明' }}
        </button>
      </div>
    </div>
    <div v-if="$slots.extra" class="page-header-extra">
      <slot name="extra" />
    </div>
  </header>
</template>

<style scoped>
.page-header {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--sp-8) var(--sp-16);
  min-height: var(--sp-32);
}

.page-header-text {
  flex: 1 1 var(--size-240);
  min-width: 0;
}

.page-header-title {
  margin: 0;
  font-size: var(--fs-page);
  font-weight: 600;
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.page-header-desc-row {
  display: flex;
  min-width: 0;
  align-items: baseline;
  gap: var(--sp-4);
  margin-top: var(--sp-4);
}

.page-header-desc {
  min-width: 0;
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.4;
  overflow-wrap: anywhere;
}

.page-header.is-compact {
  min-height: var(--row-height);
  align-items: center;
}

.page-header.is-compact .page-header-text {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0 var(--sp-8);
}

.page-header.is-compact .page-header-title {
  font-size: var(--fs-page);
}

.page-header.is-compact .page-header-desc-row {
  flex: 1 1 var(--size-240);
  align-items: baseline;
  margin-top: 0;
}

.page-header.is-compact .page-header-desc {
  flex: 0 1 auto;
  min-width: 0;
  margin: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.page-header.is-compact .page-header-desc.is-open {
  white-space: normal;
}

.page-header-toggle {
  flex: 0 0 auto;
  padding: 0;
  border: 0;
  background: transparent;
  color: rgb(var(--primary-6));
  font: inherit;
  font-size: var(--fs-hint);
  white-space: nowrap;
  cursor: pointer;
}

.page-header-extra {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-left: auto;
  min-width: 0;
}

@media (max-width: 720px) {
  /* A phone header is two rows, never a shrunken title column. The model name
     and the action share the second row; the description keeps full width. */
  .page-header {
    align-items: flex-start;
  }

  .page-header-text,
  .page-header-extra {
    flex-basis: 100%;
  }

  .page-header-extra {
    margin-left: 0;
  }

  .page-header-title {
    white-space: normal;
  }

  .page-header.is-compact .page-header-text {
    display: block;
  }

  .page-header.is-compact .page-header-desc-row {
    display: flex;
  }
}
</style>
