<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import {
  UiAlert,
  UiCard,
  UiDescriptions,
  UiEmpty,
  UiTable,
  UiTag,
} from '../../../components/ui'
import {
  databaseSchema,
  DatabaseError,
  type DatabaseSchema,
  type DatabaseTable,
} from '../../../api/database'

const props = defineProps<{ sourceId: string }>()

const schema = ref<DatabaseSchema | null>(null)
const selected = ref<DatabaseTable | null>(null)
const loading = ref(true)
const error = ref('')

const tableColumns = [
  { title: '表 / 视图', dataIndex: 'name' },
  { title: '类型', dataIndex: 'kind' },
  { title: '列', dataIndex: 'columns', slotName: 'colcount' },
  { title: '行数估计', dataIndex: 'rows_estimate', slotName: 'rowcount' },
]
const columnColumns = [
  { title: '列', dataIndex: 'name' },
  { title: '类型', dataIndex: 'type' },
  { title: '非空', dataIndex: 'not_null', slotName: 'notnull' },
  { title: '主键', dataIndex: 'pk', slotName: 'pk' },
]
const indexColumns = [
  { title: '索引', dataIndex: 'name' },
  { title: '唯一', dataIndex: 'unique', slotName: 'unique' },
  { title: '列', dataIndex: 'columns', slotName: 'idxcols' },
]

async function load() {
  loading.value = true
  error.value = ''
  try {
    schema.value = await databaseSchema(props.sourceId)
    selected.value = schema.value.tables[0] ?? null
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
}

function pick(record: DatabaseTable) {
  selected.value = record
}

onMounted(load)
watch(() => props.sourceId, load)
</script>

<template>
  <div class="schema">
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiAlert v-if="schema?.truncated" type="warning">
      schema 超过 500 个表，只显示前 500 个。
    </UiAlert>

    <UiCard :bordered="false" title="表">
      <UiTable
        :columns="tableColumns"
        :data="schema?.tables ?? []"
        :loading="loading"
        :pagination="false"
        row-key="name"
        size="small"
        @row-click="pick"
      >
        <template #colcount="{ record }">{{ record.columns.length }}</template>
        <template #rowcount="{ record }">
          {{ record.rows_estimate >= 0 ? record.rows_estimate : '未知' }}
        </template>
      </UiTable>
      <UiEmpty
        v-if="!loading && !schema?.tables.length"
        description="这个数据库没有可读的表或视图"
      />
    </UiCard>

    <UiCard v-if="selected" :bordered="false" :title="selected.name">
      <UiDescriptions
        :column="2"
        :data="[
          { label: '类型', value: selected.kind },
          { label: '行数估计', value: selected.rows_estimate >= 0 ? selected.rows_estimate : '未知' },
        ]"
      />

      <h4>列</h4>
      <UiTable
        :columns="columnColumns"
        :data="selected.columns"
        :pagination="false"
        row-key="name"
        size="small"
      >
        <template #notnull="{ record }">
          <UiTag v-if="record.not_null" size="small" color="green">是</UiTag>
          <span v-else>—</span>
        </template>
        <template #pk="{ record }">
          <UiTag v-if="record.pk" size="small" color="blue">PK</UiTag>
          <span v-else>—</span>
        </template>
      </UiTable>

      <template v-if="selected.indexes?.length">
        <h4>索引</h4>
        <UiTable
          :columns="indexColumns"
          :data="selected.indexes"
          :pagination="false"
          row-key="name"
          size="small"
        >
          <template #unique="{ record }">
            <UiTag v-if="record.unique" size="small" color="green">唯一</UiTag>
            <span v-else>—</span>
          </template>
          <template #idxcols="{ record }">{{ record.columns.join(', ') }}</template>
        </UiTable>
      </template>
    </UiCard>
  </div>
</template>

<style scoped>
.schema {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}

h4 {
  margin: var(--sp-16) 0 var(--sp-8);
  font-size: var(--fs-body);
}
</style>
