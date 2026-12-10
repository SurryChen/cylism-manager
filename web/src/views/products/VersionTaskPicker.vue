<template>
  <div class="form-group product-full-width">
    <label class="form-label" :for="id">纳入版本的事项</label>
    <SelectMenu
      :id="id"
      :model-value="selected"
      v-model:search.trim="keyword"
      multiple
      searchable
      :disabled="disabled"
      :options="options"
      :placeholder="selectionSummary"
      aria-label="纳入版本的事项"
      search-label="搜索可选事项"
      @open="openOptions"
      @load-more="loadMore"
      @update:model-value="updateSelection"
    >
      <template #feedback>
        <button v-if="tasks.error.value" type="button" class="btn btn-sm" @click="load(tasks.data.value.offset)">事项读取失败，重试</button>
        <div v-else-if="tasks.loading.value" class="task-picker-feedback" role="status">正在读取事项…</div>
        <div v-else-if="!options.length" class="task-picker-feedback" role="status">{{ keyword ? '没有匹配的事项' : '暂无可选事项' }}</div>
      </template>
    </SelectMenu>
  </div>
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue'
import SelectMenu from '../../components/SelectMenu.vue'
import { getLifecyclePage } from '../../api/product-lifecycle.js'
import { useAsyncResource } from '../../composables/useAsyncResource.js'
import { taskKinds, taskStatuses } from './lifecycle-utils.js'
import { labelFor } from './product-utils.js'

const props = defineProps({ productId: { type: Number, required: true }, versionId: Number, disabled: Boolean })
const emit = defineEmits(['error'])
const selected = defineModel({ type: Array, required: true })
const pickedTasks = ref(new Map())
const id = useId()
const keyword = ref('')
const batchSize = 50
const empty = { items: [], offset: 0, total: 0 }
const tasks = useAsyncResource(async ({ signal }, offset) => {
  const query = { assignable: true, keyword: keyword.value, limit: batchSize, offset }
  if (props.versionId) query.version_id = props.versionId
  const result = await getLifecyclePage(props.productId, 'tasks', query, { signal })
  signal.throwIfAborted()
  const items = result.items || []
  const previous = offset ? tasks.data.value.items : []
  return {
    items: [...new Map([...previous, ...items].map(task => [task.id, task])).values()],
    offset: offset + items.length,
    total: items.length ? result.total : offset,
  }
}, empty)

const savedTasks = useAsyncResource(async ({ signal }, productId, versionId, ids) => {
  const pending = new Set(ids)
  const linked = []
  let offset = 0
  while (pending.size) {
    const { items, total } = await getLifecyclePage(productId, 'tasks', { version_id: versionId, limit: batchSize, offset }, { signal })
    signal.throwIfAborted()
    for (const task of items) {
      if (pending.delete(task.id)) linked.push(task)
    }
    offset += items.length
    if (!items.length || offset >= total) break
  }
  return new Map(linked.map(task => [task.id, task]))
}, new Map())

const selectedTasks = computed(() => selected.value
  .map(id => pickedTasks.value.get(id) || savedTasks.data.value.get(id))
  .filter(Boolean))
const selectionSummary = computed(() => {
  if (!selected.value.length) return '选择事项'
  const titles = selectedTasks.value.map(task => task.title)
  const remaining = selected.value.length - titles.length
  if (!titles.length) return '已选 ' + selected.value.length + ' 项'
  if (remaining) titles.push('另有 ' + remaining + ' 项')
  return titles.join('、')
})

function updateSelection(ids) {
  pickedTasks.value = new Map([
    ...pickedTasks.value,
    ...tasks.data.value.items.map(task => [task.id, task]),
  ].filter(([id]) => ids.includes(id)))
  selected.value = ids
}

const options = computed(() => {
  const byID = new Map()
  if (!keyword.value) {
    for (const task of selectedTasks.value) byID.set(task.id, task)
  }
  for (const task of tasks.data.value.items) byID.set(task.id, task)
  return [...byID.values()].map(task => ({
    value: task.id,
    label: task.title,
    description: task.details || `${labelFor(taskKinds, task.kind)} · ${labelFor(taskStatuses, task.status)}`,
  }))
})

function load(offset) {
  return tasks.refresh(offset)
}

function loadFirstBatch() {
  tasks.data.value = empty
  return load(0)
}

function openOptions() {
  if (keyword.value) keyword.value = ''
  else void loadFirstBatch()
}

function loadMore() {
  if (!tasks.loading.value && !tasks.error.value && tasks.data.value.offset < tasks.data.value.total) {
    return load(tasks.data.value.offset)
  }
}

watch(() => [props.productId, props.versionId, keyword.value], loadFirstBatch)
watch([() => props.productId, () => props.versionId], async ([productId, versionId]) => {
  savedTasks.cancel()
  savedTasks.data.value = new Map()
  pickedTasks.value = new Map()
  if (!versionId || !selected.value.length) return
  await savedTasks.refresh(productId, versionId, selected.value)
  if (savedTasks.error.value) emit('error', '已选事项读取失败，请重新打开版本')
}, { immediate: true })
</script>

<style scoped>
.task-picker-feedback { padding: var(--space-8); color: var(--text-muted); font-size: 12px; }
</style>
