<script setup lang="ts">
// The shell breadcrumb already names the page. Repeating the title and a
// paragraph of guidance here made every page start with the same block, so this
// component keeps only the action row; the h1 stays for screen readers and
// becomes visible on phones, where the topbar hides the breadcrumb.
withDefaults(
  defineProps<{
    title: string
    description?: string
    compact?: boolean
    descriptionCollapsible?: boolean
  }>(),
  { description: '', compact: false, descriptionCollapsible: false },
)
</script>

<template>
  <h1 class="page-header-title">{{ title }}</h1>
  <header v-if="$slots.extra" class="page-header">
    <div class="page-header-extra">
      <slot name="extra" />
    </div>
  </header>
</template>

<style scoped>
.page-header-title {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: 0;
  overflow: hidden;
  clip: rect(0 0 0 0);
  clip-path: inset(50%);
  border: 0;
  white-space: nowrap;
}

.page-header {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.page-header-extra {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-left: auto;
}

@media (max-width: 720px) {
  .page-header-title {
    position: static;
    width: auto;
    height: auto;
    overflow: visible;
    clip: auto;
    clip-path: none;
    margin: 0;
    font-size: var(--fs-page);
    font-weight: 600;
    line-height: 1.35;
    white-space: normal;
  }

  .page-header,
  .page-header-extra {
    justify-content: flex-start;
  }

  .page-header-extra {
    margin-left: 0;
  }
}
</style>
