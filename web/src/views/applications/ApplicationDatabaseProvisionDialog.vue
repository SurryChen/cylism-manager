<template>
  <BaseModal :open="open" title="接入数据库" size="medium" teleport @close="close">
    <div class="database-provision-form">
      <p class="form-hint">为 {{ application?.name }} · {{ template?.name }} 绑定数据库实例、数据库和应用账号。绑定完成后发布此模板，应用才会使用新连接。</p>
      <EmptyState v-if="loading" variant="loading" message="正在读取数据库实例与执行节点..." />
      <template v-else-if="selectedInstance">
        <label class="form-group"><span class="form-label">数据库实例</span><SelectMenu v-model.number="databaseInstanceID" aria-label="目标数据库实例" :options="instanceOptions" :disabled="submitting" /></label>
        <div class="database-target-summary"><strong>{{ selectedInstance.name }}</strong><span>{{ selectedInstance.host }}:{{ selectedInstance.port }}</span></div>
        <label class="check-line"><input v-model="useExistingDatabase" type="checkbox" :disabled="submitting" />使用已存在的数据库（保留库内数据）</label>
        <label v-if="useExistingDatabase" class="form-group"><span class="form-label">现有数据库名</span><input v-model.trim="databaseName" class="form-input" aria-label="现有数据库名" maxlength="64" /></label>
        <label v-if="useExistingDatabase" class="check-line"><input v-model="useExistingAccount" type="checkbox" :disabled="submitting" />使用已有数据库账号</label>
        <template v-if="useExistingDatabase && useExistingAccount">
          <label class="form-group"><span class="form-label">数据库账号</span><input v-model.trim="databaseUsername" class="form-input" aria-label="已有数据库账号" maxlength="32" autocomplete="off" /></label>
          <label class="form-group"><span class="form-label">账号密码</span><input v-model="databasePassword" class="form-input" aria-label="已有数据库账号密码" type="password" autocomplete="new-password" /></label>
        </template>
        <div v-else class="database-name-preview"><span class="form-label">{{ useExistingDatabase ? '将创建的应用账号' : '将创建的数据库与账号' }}</span><code v-if="!useExistingDatabase">{{ generatedDatabaseName }}</code><code>{{ generatedUsername }}</code></div>
        <p v-if="useExistingAccount" class="form-hint">
          Manager 会检查实例是否可写，以及账号在目标库上的读写权限。<template v-if="migrationUsesDatabaseAccount">发布前迁移共用此账号，绑定时也会检查常用的表结构变更权限。</template>验证通过后将凭据加密写入模板，库内数据和账号授权保持原样。发布此模板后，应用才会使用新连接。
        </p>
        <p v-else class="form-hint">{{ useExistingDatabase ? 'Manager 会验证指定数据库存在，再创建应用账号并仅授权访问该库。库内数据不会迁移、覆盖或删除。' : 'Manager 会按应用名创建数据库和独立账号。' }}任务完成后需发布此模板，应用才会使用新连接。</p>
      </template>
      <p v-else-if="!loading" class="form-hint">没有可用于应用的数据库实例。请先登记或部署 MySQL；由 Manager 创建账号时还需配置实例管理凭据。</p>
    </div>
    <template #actions>
      <button class="btn" type="button" :disabled="submitting" @click="close">取消</button>
      <button class="btn btn-primary" type="button" :disabled="loading || submitting || !selectedInstance || !executionNode || (useExistingDatabase && !databaseName.trim()) || (useExistingAccount && (!databaseUsername.trim() || !databasePassword))" @click="submit">{{ submitting ? '提交中...' : useExistingAccount ? '绑定已有数据库和账号' : useExistingDatabase ? '绑定已有数据库' : '创建数据库并绑定' }}</button>
    </template>
  </BaseModal>
  <ErrorNoticeModal :open="Boolean(error)" :message="error" teleport @close="error = ''" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { createDatabaseOperation, getDatabaseExecutionNodes, getDatabases, getLegacyEnvironmentDatabaseDefault } from '../../api/databases.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SelectMenu from '../../components/SelectMenu.vue'

const props = defineProps({ open: Boolean, application: { type: Object, default: null }, template: { type: Object, default: null } })
const emit = defineEmits(['close', 'created'])
const environmentBinding = ref(null)
const instances = ref([])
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
const instanceOptions = computed(() => availableInstances.value.map(item => ({
  value: item.id,
  label: `${item.name}${Number(item.id) === Number(environmentBinding.value?.instance?.id) ? ' · 原环境默认' : ''}`,
  description: `${item.host}:${item.port}`,
})))
function reset() {
  environmentBinding.value = null
  instances.value = []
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
  if (!open) return
  reset()
  const current = ++requestID
  if (!environmentClusterID.value) {
    error.value = '应用环境尚未关联 Kubernetes 集群'
    return
  }
  loading.value = true
  try {
    const [binding, instanceList, nodes] = await Promise.all([
      getLegacyEnvironmentDatabaseDefault(props.application.environment_id),
      getDatabases(),
      getDatabaseExecutionNodes(environmentClusterID.value),
    ])
    if (current !== requestID) return
    environmentBinding.value = binding
    instances.value = instanceList || []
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
      database_user: databaseUsername.value.trim(),
      use_existing_database: useExistingDatabase.value,
      use_existing_account: useExistingAccount.value,
      ...(useExistingAccount.value ? { database_user: databaseUsername.value.trim(), database_password: databasePassword.value } : {}),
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
