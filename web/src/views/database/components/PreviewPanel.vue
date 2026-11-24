<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiSelect, UiTag } from '../../../components/ui'
import {
  databaseSchema,
  DatabaseError,
  previewTable,
  type DatabaseResult,
  type DatabaseTable,
} from '../../../api/database'
import ResultTable from './ResultTable.vue'

const props = defineProps<{ sourceId: string; enabled: boolean }>()

const tables = ref<DatabaseTable[]>([])
const table = ref('')
const result = ref<DatabaseResult | null>(null)
const loading = ref(false)
const error = ref('')
const tableOptions = computed(() => tables.value.map((t) => ({ label: t.name, value: t.name })))

async function loadTables() {
  try {
    const schema = await databaseSchema(props.sourceId)
    tables.value = schema.tables
    if (!table.value && tables.value.length) table.value = tables.value[0].name
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  }
}

async function run() {
  if (!props.enabled || !table.value) return
  loading.value = true
  error.value = ''
  try {
    result.value = await previewTable(props.sourceId, table.value)
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
    result.value = null
  } finally {
    loading.value = false
  }
}

onMounted(loadTables)
watch(() => props.sourceId, () => {
  result.value = null
  table.value = ''
  loadTables()
})
</script>

<template>
  <div class="preview">
    <UiAlert v-if="!enabled" type="warning">
      查询已关闭。先在上方开启 query_enabled，才允许 preview/query。
    </UiAlert>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>

    <div class="row">
      <UiSelect
        v-model="table"
        :options="tableOptions"
        :disabled="!enabled || !tables.length"
        class="table-select"
      />
      <UiButton type="primary" :disabled="!enabled || !table" :loading="loading" @click="run">
        预览 20 行
      </UiButton>
      <UiTag size="small">最多 20 行 / 16 KiB</UiTag>
    </div>

    <ResultTable v-if="result" :result="result" />
  </div>
</template>

<style scoped>
.preview {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.table-select {
  width: 240px;
}
</style>
