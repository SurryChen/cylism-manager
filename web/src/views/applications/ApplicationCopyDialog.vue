<template>
  <BaseModal teleport open title="从其他环境复制应用" :show-close="!submitting" :close-on-overlay="false" :close-on-escape="!submitting && !error" @close="emit('close')">
    <form id="copy-application-form" @submit.prevent="submit">
      <div class="form-group">
        <span class="form-label">目标环境</span>
        <div>{{ target.name }} <span class="cell-secondary">· {{ target.namespace }}</span></div>
      </div>
      <div class="form-group">
        <label class="form-label" for="copy-source-environment">来源环境</label>
        <SelectMenu id="copy-source-environment" v-model="sourceID" :options="environmentOptions" :disabled="submitting" placeholder="选择来源环境" aria-label="来源环境" />
      </div>
      <div class="form-group">
        <label class="form-label" for="copy-source-application">应用</label>
        <SelectMenu id="copy-source-application" v-model="applicationID" searchable search-label="搜索应用" :options="applicationOptions" :disabled="submitting || loading || !applicationOptions.length" placeholder="选择应用" aria-label="应用" />
        <p v-if="loading" class="form-hint" role="status">正在读取来源应用…</p>
        <p v-else-if="sourceID && !applicationOptions.length && !readFailed" class="form-hint">来源环境暂无可复制的应用。</p>
      </div>
      <label class="check-row">
        <input v-model="includeSecrets" type="checkbox" :disabled="submitting || !applicationID" />同时复制模板中已保存的敏感值
      </label>
      <p class="form-hint">复制后请核对连接地址、节点和存储，再从目标环境发布。数据库绑定、域名和回调需单独配置。</p>
    </form>
    <template #actions>
      <button type="button" class="btn" :disabled="submitting" @click="emit('close')">取消</button>
      <button type="submit" form="copy-application-form" class="btn btn-primary" :disabled="submitting || loading || !applicationID">{{ submitting ? '复制中…' : '复制应用' }}</button>
    </template>
  </BaseModal>
  <ErrorNoticeModal teleport :open="Boolean(error)" :message="error" @close="error = ''" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { copyApplication, getApplications } from '../../api/applications.js'
import BaseModal from '../../components/BaseModal.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import { useAsyncResource } from '../../composables/useAsyncResource.js'

const props = defineProps({ projectId: { type: Number, required: true }, target: { type: Object, required: true }, environments: { type: Array, required: true } })
const emit = defineEmits(['close', 'copied'])
const environmentOptions = computed(() => props.environments.map(environment => ({ value: environment.id, label: environment.name, description: environment.namespace })))
const sourceID = ref(environmentOptions.value.length === 1 ? environmentOptions.value[0].value : 0)
const applicationID = ref(0)
const includeSecrets = ref(false)
const submitting = ref(false)
const error = ref('')
const { data: applications, loading, error: readFailed, refresh } = useAsyncResource(({ signal }, environmentID) => (
  getApplications({ projectID: props.projectId, environmentID }, { signal })
), [])
const applicationOptions = computed(() => (applications.value || [])
  .filter(app => app.environment_id === sourceID.value && (!app.management_project_id || app.management_project_id === props.projectId))
  .map(app => ({ value: app.id, label: app.name })))

watch(sourceID, async (id) => {
  applications.value = []
  applicationID.value = 0
  if (!id) return
  await refresh(id)
  if (id === sourceID.value && readFailed.value) error.value = readFailed.value.message || '读取来源应用失败'
}, { immediate: true })
watch(applicationID, () => { includeSecrets.value = false })

async function submit() {
  if (submitting.value || loading.value || !applicationOptions.value.some(option => option.value === applicationID.value)) return
  submitting.value = true
  try {
    const app = await copyApplication(applicationID.value, {
      source_environment_id: sourceID.value,
      target_environment_id: props.target.id,
      confirmed: true,
      include_secrets: includeSecrets.value,
    })
    emit('copied', app)
  } catch (cause) {
    error.value = cause.message || '复制应用失败'
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.check-row { display: flex; align-items: center; gap: var(--space-8); margin: var(--space-12) 0; font-size: 13px; }
</style>
