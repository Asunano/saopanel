<script setup lang="ts">
// A site is named by a domain, and a domain has no spaces. Arco's table cell
// breaks words anywhere (word-break: break-all), which turns a name into
// "www.exampl / e.com" in a narrow column; the dots are the only break
// opportunities this keeps, so a phone row wraps after a label instead of
// inside one.
import { computed } from 'vue'

const props = defineProps<{ name: string }>()

const parts = computed(() => {
  const chunks = props.name.split('.')
  return chunks.map((chunk, index) => (index < chunks.length - 1 ? `${chunk}.` : chunk))
})
</script>

<template>
  <strong class="site-name" :title="name">
    <template v-for="(part, index) in parts" :key="index">{{ part }}<wbr /></template>
  </strong>
</template>

<style scoped>
.site-name {
  min-width: 0;
  word-break: normal;
  overflow-wrap: break-word;
}
</style>
