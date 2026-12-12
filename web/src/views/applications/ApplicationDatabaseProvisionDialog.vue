<template>
  <BaseModal :open="open" title="接入数据库" size="medium" teleport @close="close">
    <div class="database-provision-form">
      <p class="form-hint">{{ application?.name }} · {{ template?.name }}</p>
      <EmptyState v-if="loading" variant="loading" message="正在读取数据库实例与执行节点..." />
      <template v-else-if="selectedInstance">
        <div class="form-group">
          <label class="form-label" :for="`${formId}-instance`">数据库实例</label>
          <SelectMenu :id="`${formId}-instance`" v-model.number="databaseInstanceID" aria-label="目标数据库实例" :options="instanceOptions" :disabled="submitting" />
          <p v-if="existingCredentialsHint" class="form-hint">{{ existingCredentialsHint }}</p>
          <p v-if="selectedInstance.metadata?.read_only" class="form-hint">最近检查显示该实例为只读，请确认它当前可写。</p>
        </div>

        <fieldset class="provision-group" :disabled="submitting">
          <legend class="form-label">数据库</legend>
          <div v-if="!existingCredentialsOnly" class="provision-options">
            <label><input v-model="useExistingDatabase" type="radio" :name="`${formId}-database`" :value="true" />使用已有库</label>
            <label><input v-model="useExistingDatabase" type="radio" :name="`${formId}-database`" :value="false" />创建新库</label>
          </div>
          <label v-if="useExistingDatabase" class="form-group">
            <span class="form-label">现有数据库名</span>
            <input v-model.trim="databaseName" class="form-input" maxlength="64" />
          </label>
          <div v-else class="provision-preview"><span>新库名称</span><code>{{ generatedDatabaseName }}</code></div>
        </fieldset>

        <fieldset class="provision-group" :disabled="submitting">
          <legend class="form-label">应用账号</legend>
          <div v-if="useExistingDatabase && !existingCredentialsOnly" class="provision-options">
            <label><input v-model="useExistingAccount" type="radio" :name="`${formId}-account`" :value="true" />使用已有账号</label>
            <label><input v-model="useExistingAccount" type="radio" :name="`${formId}-account`" :value="false" />创建应用账号</label>
          </div>
          <template v-if="useExistingAccount">
            <div class="provision-credentials">
              <label class="form-group"><span class="form-label">数据库账号</span><input v-model.trim="databaseUsername" class="form-input" maxlength="32" autocomplete="off" /></label>
              <label class="form-group"><span class="form-label">账号密码</span><input v-model="databasePassword" class="form-input" type="password" autocomplete="new-password" /></label>
            </div>
            <p class="form-hint">校验实例可写性和账号读写权限<template v-if="migrationUsesDatabaseAccount">，以及发布前迁移所需的常用结构变更权限</template>。</p>
          </template>
          <template v-else>
            <div class="provision-preview"><span>应用账号</span><code>{{ managedUsername }}</code></div>
            <p class="form-hint">账号权限限于所选数据库。</p>
          </template>
        </fieldset>

        <p class="form-hint provision-footer-note">绑定成功后，发布模板才会生效。</p>
      </template>
      <p v-else-if="!loading" class="form-hint">没有可用于应用的数据库实例。请先登记或部署 MySQL；由 Manager 创建账号时还需配置实例管理凭据。</p>
    </div>
    <template #actions>
      <button class="btn" type="button" :disabled="submitting" @click="close">取消</button>
      <button class="btn btn-primary" type="button" :disabled="loading || submitting || !selectedInstance || !executionNode || (useExistingDatabase && !databaseName.trim()) || (useExistingAccount && (!databaseUsername.trim() || !databasePassword))" @click="submit">{{ submitting ? '提交中...' : useExistingAccount ? '确认绑定' : '创建并绑定' }}</button>
    </template>
  </BaseModal>
  <ErrorNoticeModal :open="Boolean(error)" :message="error" teleport @close="error = ''" />
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue'
import { createDatabaseOperation, getDatabaseExecutionNodes, getDatabaseReplications, getDatabases, getLegacyEnvironmentDatabaseDefault } from '../../api/databases.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SelectMenu from '../../components/SelectMenu.vue'

const props = defineProps({ open: Boolean, application: { type: Object, default: null }, template: { type: Object, default: null } })
const emit = defineEmits(['close', 'created'])
const formId = useId()
const environmentBinding = ref(null)
const instances = ref([])
const replications = ref([])
const databaseInstanceID = ref(0)
const executionNode = ref('')
const databaseName = ref('')
const useExistingDatabase = ref(false)
const useExistingAccount = ref(false)
const databaseUsername = ref('')
const databasePassword = ref('')
const loading = ref(false)
const submitting = ref(false)
const error = ref('')
let requestID = 0

const environmentClusterID = computed(() => Number(props.application?.environment?.cluster_id) || 0)
const migrationUsesDatabaseAccount = computed(() => {
  const migration = props.template?.spec?.migration
  return migration?.enabled && migration.database_prefix === 'DATABASE'
})
const flowName = computed(() => {
  let value = String(props.application?.name || '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '')
  if (value && !/^[a-z]/.test(value)) value = `app_${value}`
  return value
})
const generatedDatabaseName = computed(() => flowName.value)
const generatedUsername = computed(() => flowName.value ? `svc_${flowName.value}` : '')
const availableInstances = computed(() => instances.value.filter(item => {
  if (!['ready', 'registered'].includes(item.status)) return false
  if (item.mode === 'managed') return Number(item.cluster_id) === environmentClusterID.value
  if (item.connection_mode === 'gateway') return Number(item.private_gateway?.cluster_id) === environmentClusterID.value && ['ready', 'degraded'].includes(item.private_gateway?.status)
  return true
}))
const selectedInstance = computed(() => availableInstances.value.find(item => Number(item.id) === databaseInstanceID.value) || null)
const existingCredentialsHint = computed(() => {
  if (!selectedInstance.value) return ''
  const selected = `instance:${databaseInstanceID.value}`
  if (replications.value.some(({ source, target }) => source === selected || target === selected)) {
    return '该实例有复制关系，仅支持绑定已有库和已有账号。'
  }
  if (selectedInstance.value.mode === 'external' && !selectedInstance.value.admin_username) {
    return '该实例尚未配置管理账号，可绑定已有库和已有账号。'
  }
  return ''
})
const existingCredentialsOnly = computed(() => Boolean(existingCredentialsHint.value))
const managedUsername = computed(() => {
  const binding = props.template?.database_binding
  return Number(binding?.instance_id) === databaseInstanceID.value && binding.username ? binding.username : generatedUsername.value
})
const instanceOptions = computed(() => availableInstances.value.map(item => ({
  value: item.id,
  label: `${item.name}${Number(item.id) === Number(environmentBinding.value?.instance?.id) ? ' · 原环境默认' : ''}`,
  triggerLabel: item.name,
  description: `${item.host}:${item.port}`,
})))
function reset() {
  environmentBinding.value = null
  instances.value = []
  replications.value = []
  databaseInstanceID.value = 0
  executionNode.value = ''
  databaseName.value = generatedDatabaseName.value
  useExistingDatabase.value = false
  useExistingAccount.value = false
  databaseUsername.value = generatedUsername.value
  databasePassword.value = ''
  error.value = ''
}

function close() {
  if (submitting.value) return
  reset()
  emit('close')
}

watch(() => props.open, async open => {
  const current = ++requestID
  if (!open) return
  reset()
  if (!environmentClusterID.value) {
    error.value = '应用环境尚未关联 Kubernetes 集群'
    return
  }
  loading.value = true
  try {
    const [binding, instanceList, nodes, relations] = await Promise.all([
      getLegacyEnvironmentDatabaseDefault(props.application.environment_id),
      getDatabases(),
      getDatabaseExecutionNodes(environmentClusterID.value),
      getDatabaseReplications(),
    ])
    if (current !== requestID) return
    environmentBinding.value = binding
    instances.value = instanceList || []
    replications.value = relations || []
    const currentBinding = props.template?.database_binding
    const boundID = Number(currentBinding?.instance_id || binding?.instance?.id) || 0
    databaseInstanceID.value = availableInstances.value.some(item => Number(item.id) === boundID) ? boundID : Number(availableInstances.value[0]?.id) || 0
    if (currentBinding) {
      useExistingDatabase.value = true
      databaseName.value = currentBinding.database_name || ''
      databaseUsername.value = currentBinding.username || generatedUsername.value
    }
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
  databaseUsername.value = generatedUsername.value
})

watch(useExistingDatabase, enabled => {
  if (!enabled) useExistingAccount.value = false
})

watch(databaseInstanceID, () => {
  databasePassword.value = ''
})

watch(existingCredentialsOnly, required => {
  if (required) {
    useExistingDatabase.value = true
    useExistingAccount.value = true
  }
})

async function submit() {
  if (submitting.value || !selectedInstance.value || !executionNode.value || !props.application || !props.template) return
  if (useExistingDatabase.value && !databaseName.value.trim()) {
    error.value = '请填写要授权的现有数据库名'
    return
  }
  if (useExistingAccount.value && (!databaseUsername.value.trim() || !databasePassword.value)) {
    error.value = '请填写已有数据库账号和密码'
    return
  }
  submitting.value = true
  error.value = ''
  try {
    const task = await createDatabaseOperation({
      kind: 'provision',
      environment_id: Number(props.application.environment_id),
      database_instance_id: selectedInstance.value.id,
      node_name: executionNode.value,
      application_id: props.application.id,
      template_id: props.template.id,
      prefix: 'DATABASE',
      database_user: (useExistingAccount.value ? databaseUsername.value : managedUsername.value).trim(),
      use_existing_database: useExistingDatabase.value,
      use_existing_account: useExistingAccount.value,
      ...(useExistingAccount.value ? { database_password: databasePassword.value } : {}),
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
.database-provision-form { display: grid; gap: var(--space-16); font-size: 13px; }
.database-provision-form .form-group { min-width: 0; margin: 0; }
.database-provision-form .form-label { font-size: 13px; font-weight: 600; }
.database-provision-form .form-input,
.database-provision-form :deep(.select-menu-trigger) { font-size: inherit; }
.database-provision-form .form-hint { margin: 0; font-size: 12px; }
.provision-group { display: grid; min-width: 0; gap: var(--space-12); margin: 0; padding: 0; border: 0; }
.provision-group legend { margin: 0 0 var(--space-8); padding: 0; }
.provision-options { display: flex; flex-wrap: wrap; gap: var(--space-8) var(--space-20); }
.provision-options label { display: flex; align-items: center; gap: var(--space-8); }
.provision-options input { margin: 0; accent-color: var(--action-primary); }
.provision-credentials { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-12); }
.provision-preview { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); color: var(--text-secondary); font-size: 12px; }
.provision-preview code { color: var(--text-primary); overflow-wrap: anywhere; }
.provision-footer-note { padding-top: var(--space-12); border-top: 1px solid var(--border-muted); }
@media (max-width: 480px) { .provision-credentials { grid-template-columns: minmax(0, 1fr); } }
</style>
