<template>
  <BaseModal :open="open" title="接入数据库" size="medium" teleport @close="close">
    <div class="database-provision-form">
      <p class="form-hint">为 {{ application?.name }} · {{ template?.name }} 创建数据库连接。任务完成后，账号密码会加密注入这个上线模板。</p>
      <EmptyState v-if="loading" variant="loading" message="正在读取环境数据库与执行节点..." />
      <p v-else-if="!environmentBinding?.instance" class="form-hint">当前环境尚未绑定数据库实例。请返回应用部署页顶部，点击“绑定数据库”先为环境选择 MySQL 实例。</p>
      <template v-if="environmentBinding?.instance">
        <div class="database-target-summary"><strong>{{ environmentBinding.instance.name }}</strong><span>{{ environmentBinding.instance.host }}:{{ environmentBinding.instance.port }}</span></div>
        <label class="check-line"><input v-model="useExistingDatabase" type="checkbox" :disabled="submitting" />数据库已存在，只创建并授权应用账号</label>
        <label v-if="useExistingDatabase" class="form-group"><span class="form-label">现有数据库名</span><input v-model.trim="databaseName" class="form-input" aria-label="现有数据库名" maxlength="64" /></label>
        <div class="database-name-preview"><span class="form-label">将创建的数据库与账号</span><code>{{ databaseName || generatedDatabaseName }}</code><code>{{ generatedUsername }}</code></div>
        <p class="form-hint">新库按应用名生成，账号只授权访问该库。创建后需发布此模板，应用才会使用新连接。</p>
      </template>
    </div>
    <template #actions>
      <button class="btn" type="button" :disabled="submitting" @click="close">取消</button>
      <button class="btn btn-primary" type="button" :disabled="loading || submitting || !environmentBinding?.instance || !executionNode" @click="submit">{{ submitting ? '创建中...' : '创建并注入模板' }}</button>
    </template>
  </BaseModal>
  <ErrorNoticeModal :open="Boolean(error)" :message="error" teleport @close="error = ''" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { createDatabaseOperation, getDatabaseExecutionNodes, getEnvironmentDatabaseBinding } from '../../api/databases.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'

const props = defineProps({ open: Boolean, application: { type: Object, default: null }, template: { type: Object, default: null } })
const emit = defineEmits(['close', 'created'])
const environmentBinding = ref(null)
const executionNode = ref('')
const databaseName = ref('')
const useExistingDatabase = ref(false)
const loading = ref(false)
const submitting = ref(false)
const error = ref('')
let requestID = 0

const environmentClusterID = computed(() => Number(props.application?.environment?.cluster_id) || 0)
const flowName = computed(() => {
  let value = String(props.application?.name || '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '')
  if (value && !/^[a-z]/.test(value)) value = `app_${value}`
  return value
})
const generatedDatabaseName = computed(() => flowName.value)
const generatedUsername = computed(() => flowName.value ? `svc_${flowName.value}` : '')
function reset() {
  environmentBinding.value = null
  executionNode.value = ''
  databaseName.value = generatedDatabaseName.value
  useExistingDatabase.value = false
  error.value = ''
}

function close() {
  if (submitting.value) return
  reset()
  emit('close')
}

watch(() => props.open, async open => {
  if (!open) return
  reset()
  const current = ++requestID
  if (!environmentClusterID.value) {
    error.value = '应用环境尚未关联 Kubernetes 集群'
    return
  }
  loading.value = true
  try {
    const [binding, nodes] = await Promise.all([
      getEnvironmentDatabaseBinding(props.application.environment_id),
      getDatabaseExecutionNodes(environmentClusterID.value),
    ])
    if (current !== requestID) return
    environmentBinding.value = binding
    executionNode.value = [...(nodes || [])].filter(node => node.database_allowed).sort((left, right) => left.name.localeCompare(right.name))[0]?.name || ''
    if (!executionNode.value) error.value = '当前环境集群没有可运行数据库任务的节点'
  } catch (cause) {
    if (current === requestID) error.value = cause.message || '读取数据库实例失败'
  } finally {
    if (current === requestID) loading.value = false
  }
}, { immediate: true })

watch(generatedDatabaseName, () => {
  useExistingDatabase.value = false
  databaseName.value = generatedDatabaseName.value
})

async function submit() {
  if (submitting.value || !environmentBinding.value?.instance || !executionNode.value || !props.application || !props.template) return
  if (useExistingDatabase.value && !databaseName.value.trim()) {
    error.value = '请填写要授权的现有数据库名'
    return
  }
  submitting.value = true
  error.value = ''
  try {
    const task = await createDatabaseOperation({
      kind: 'provision',
      environment_id: Number(props.application.environment_id),
      node_name: executionNode.value,
      application_id: props.application.id,
      template_id: props.template.id,
      prefix: 'DATABASE',
      use_existing_database: useExistingDatabase.value,
      ...(useExistingDatabase.value ? { database_name: databaseName.value.trim() } : {}),
    })
    emit('created', task.id)
    reset()
  } catch (cause) {
    error.value = cause.message || '创建应用数据库失败'
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.database-provision-form { display: grid; gap: var(--space-16); }
.database-provision-form .form-group { margin: 0; }
.database-target-summary { display: grid; gap: 4px; margin: -8px 0 0; color: var(--text-secondary); font: 12px/1.5 var(--font-mono); overflow-wrap: anywhere; }.database-target-summary strong { color: var(--text-primary); font-family: var(--font-sans); }
.database-name-preview { display: grid; gap: 6px; padding: 12px; border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); }
.database-name-preview .form-label { margin: 0; }
.database-name-preview code { color: var(--text-primary); font-size: 12px; }
.check-line { display: flex; align-items: center; gap: 8px; color: var(--text-primary); font-size: 12px; }
</style>
