<template>
  <SelectMenu
    :id="id"
    :model-value="selectedTag"
    v-model:search.trim="keyword"
    searchable
    :options="filteredTagOptions"
    aria-label="GitHub Tag"
    search-label="搜索 Tag"
    :placeholder="loading ? (selectedTag || '正在读取 Tag…') : releaseUnitId === '' ? '请先选择发布端' : '选择 GitHub Tag'"
    :disabled="disabled || loading || releaseUnitId === ''"
    @change="selectTag"
  >
    <template #feedback>
      <span v-if="error" class="cell-secondary" role="status">Tag 读取失败</span>
      <span v-else-if="!bindings.length" class="cell-secondary" role="status">该发布端尚未绑定 GitHub 仓库</span>
      <span v-else-if="!tagOptions.length" class="cell-secondary" role="status">所选仓库没有共同 Tag</span>
      <span v-else-if="keyword && !filteredTagOptions.length" class="cell-secondary" role="status">没有匹配的 Tag</span>
    </template>
  </SelectMenu>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import SelectMenu from '../../components/SelectMenu.vue'
import { getGitHubBindings, getGitHubRevisions } from '../../api/github.js'

const props = defineProps({ id: String, modelValue: { type: Array, default: () => [] }, productId: Number, releaseUnitId: [Number, String], disabled: Boolean })
const emit = defineEmits(['select', 'error'])
const bindings = ref([])
const revisionsByBinding = ref(new Map())
const selectedTag = computed(() => {
  const tags = new Set(props.modelValue.map(source => source.tag))
  return tags.size === 1 ? props.modelValue[0].tag || '' : ''
})
const keyword = ref('')
const loading = ref(false)
const error = ref(false)

watch(() => [props.productId, props.releaseUnitId], async ([productId, releaseUnitId], _, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  bindings.value = []
  revisionsByBinding.value = new Map()
  keyword.value = ''
  error.value = false
  if (releaseUnitId === '') {
    loading.value = false
    return
  }

  loading.value = true
  try {
    const items = await getGitHubBindings(productId, { signal: controller.signal })
    if (controller.signal.aborted) return
    const matchingBindings = items.filter(item => item.release_unit_id === Number(releaseUnitId))
    bindings.value = matchingBindings
    const revisions = await Promise.all(matchingBindings.map(binding => loadAllRevisions(productId, binding.id, controller.signal)))
    if (controller.signal.aborted) return
    revisionsByBinding.value = new Map(matchingBindings.map((binding, index) => [binding.id, revisions[index]]))
  } catch (cause) {
    if (!controller.signal.aborted) {
      error.value = true
      emit('error', cause.message)
    }
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })

function selectTag(tag) {
  if (!tagOptions.value.some(option => option.value === tag)) return
  const sources = bindings.value.flatMap(binding => {
    const revision = revisionsByBinding.value.get(binding.id)?.find(item => item.tag === tag)
    return revision ? [{ binding_id: binding.id, component: binding.component, repository: binding.repository, tag, sha: revision.sha }] : []
  })
  emit('select', sources)
}

const tagOptions = computed(() => {
  const revisionLists = bindings.value.map(binding => revisionsByBinding.value.get(binding.id) || [])
  if (!revisionLists.length || revisionLists.some(revisions => !revisions.length)) return []
  const commonTags = new Set(revisionLists[0].map(revision => revision.tag).filter(Boolean))
  for (const revisions of revisionLists.slice(1)) {
    const tags = new Set(revisions.map(revision => revision.tag).filter(Boolean))
    for (const tag of commonTags) if (!tags.has(tag)) commonTags.delete(tag)
  }
  return [...commonTags].map(tag => ({ value: tag, label: tag }))
})
const filteredTagOptions = computed(() => {
  const query = keyword.value.toLowerCase()
  const options = tagOptions.value.filter(option => option.value === selectedTag.value || option.label.toLowerCase().includes(query))
  if (selectedTag.value && !tagOptions.value.some(option => option.value === selectedTag.value)) {
    options.unshift({ value: selectedTag.value, label: selectedTag.value, description: '已保存的 Tag', disabled: true })
  }
  return options
})

async function loadAllRevisions(productId, bindingId, signal) {
  const revisions = []
  let page = 1
  let hasMore = true
  while (hasMore) {
    const result = await getGitHubRevisions(productId, bindingId, page, { signal })
    signal.throwIfAborted()
    revisions.push(...result.items)
    hasMore = result.has_more
    page += 1
  }
  return revisions
}
</script>
