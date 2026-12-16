<template>
  <BaseModal :open="open" title="接入数据库" size="medium" teleport @close="close">
    <div class="database-provision-form">
      <p class="form-hint">{{ application?.name }} · {{ template?.name }}<template v-if="binding"> · 编辑 {{ binding.prefix }}</template></p>
      <template v-if="pendingTaskID">
        <p class="form-hint">数据库创建与绑定任务 #{{ pendingTaskID }} 已提交。可返回查看任务进度，任务完成前不能重复提交。</p>
      </template>
      <EmptyState v-else-if="loading" variant="loading" message="正在读取数据库实例与执行节点..." />
      <template v-else-if="selectedInstance">
        <div class="provision-credentials">
          <label class="form-group"><span class="form-label">连接名称</span><input v-model.trim="name" class="form-input" maxlength="128" placeholder="例如 游戏数据查询" /></label>
          <label class="form-group"><span class="form-label">变量前缀</span><input v-model.trim="prefix" class="form-input" maxlength="26" :readonly="Boolean(binding)" placeholder="例如 GAME_DB_READ" /></label>
        </div>
        <p v-if="prefix" class="form-hint">应用读取 {{ normalizedPrefix }}_HOST、{{ normalizedPrefix }}_PORT、{{ normalizedPrefix }}_NAME、{{ normalizedPrefix }}_USER 和 {{ normalizedPrefix }}_PASSWORD。</p>
        <div class="form-group">
          <label class="form-label" :for="`${formId}-instance`">数据库实例</label>
          <SelectMenu :id="`${formId}-instance`" v-model.number="databaseInstanceID" aria-label="目标数据库实例" :options="instanceOptions" :disabled="submitting" />
          <p v-if="existingCredentialsHint" class="form-hint">{{ existingCredentialsHint }}</p>
          <p v-if="selectedInstance.metadata?.read_only" class="form-hint">最近检查显示该实例为只读，可验证已有只读账号。</p>
        </div>

        <fieldset class="provision-group" :disabled="submitting">
          <legend class="form-label">数据库</legend>
          <div class="provision-options">
            <label><input v-model="useExistingDatabase" type="radio" :name="`${formId}-database`" :value="true" />使用已有库</label>
            <label><input v-model="useExistingDatabase" type="radio" :name="`${formId}-database`" :value="false" />创建新库</label>
          </div>
          <label class="form-group">
            <span class="form-label">数据库名</span>
            <input v-model.trim="databaseName" class="form-input" maxlength="64" :placeholder="useExistingDatabase ? '填写已有数据库名' : generatedDatabaseName" />
          </label>
        </fieldset>

        <fieldset class="provision-group" :disabled="submitting">
          <legend class="form-label">运行权限</legend>
          <SelectMenu v-model="accessMode" aria-label="运行账号权限"><option v-if="legacyBinding" value="legacy">沿用旧授权</option><option value="read_only">只读</option><option value="read_write">运行读写</option></SelectMenu>
          <label v-if="useExistingDatabase && accessMode !== 'legacy'" class="form-group"><span class="form-label">授权数据表</span><input v-model.trim="tablesText" class="form-input" placeholder="留空授权整个数据库，或填写逗号分隔表名" /></label>
          <label v-if="accessMode === 'read_write'" class="check-row"><input v-model="allowDelete" type="checkbox" />允许删除记录</label>
          <p v-if="accessMode === 'read_write'" class="form-hint">运行读写包含查询、新增和更新，可单独开启删除权限。</p>
        </fieldset>

        <fieldset class="provision-group" :disabled="submitting">
          <legend class="form-label">应用账号</legend>
          <div v-if="useExistingDatabase" class="provision-options">
            <label><input v-model="useExistingAccount" type="radio" :name="`${formId}-account`" :value="true" />使用已有账号</label>
            <label><input v-model="useExistingAccount" type="radio" :name="`${formId}-account`" :value="false" />创建应用账号</label>
          </div>
          <template v-if="useExistingAccount">
            <div class="provision-credentials">
              <label class="form-group"><span class="form-label">数据库账号</span><input v-model.trim="databaseUsername" class="form-input" maxlength="32" autocomplete="off" /></label>
              <label class="form-group"><span class="form-label">账号密码</span><input v-model="databasePassword" class="form-input" type="password" autocomplete="new-password" :placeholder="reuseRuntimePassword ? '留空保留已保存密码' : '填写账号密码'" /></label>
            </div>
            <label v-if="canGrantMissing" class="check-row"><input v-model="grantMissingPrivileges" type="checkbox" /> 缺少所选权限时由 Manager 补齐</label>
          </template>
          <label v-else class="form-group"><span class="form-label">新账号名称</span><input v-model.trim="databaseUsername" class="form-input" maxlength="32" autocomplete="off" placeholder="留空由 Manager 生成" /></label>
        </fieldset>

        <fieldset v-if="canConfigureStructure" class="provision-group" :disabled="submitting">
          <legend class="form-label">数据库结构</legend>
          <label class="check-row"><input v-model="hasMigrationAccount" type="checkbox" /> 将此连接用于结构变更</label>
          <template v-if="hasMigrationAccount">
            <div v-if="useExistingDatabase" class="provision-options">
              <label><input v-model="useExistingMigrationAccount" type="radio" :name="`${formId}-migration`" :value="true" />使用已有账号</label>
              <label><input v-model="useExistingMigrationAccount" type="radio" :name="`${formId}-migration`" :value="false" />创建迁移账号</label>
            </div>
            <div class="provision-credentials">
              <label class="form-group"><span class="form-label">迁移账号名称</span><input v-model.trim="migrationUsername" class="form-input" maxlength="32" autocomplete="off" /></label>
              <label v-if="useExistingMigrationAccount" class="form-group"><span class="form-label">迁移账号密码</span><input v-model="migrationPassword" class="form-input" type="password" autocomplete="new-password" :placeholder="reuseMigrationPassword ? '留空保留已保存密码' : '填写迁移账号密码'" /></label>
            </div>
          </template>
        </fieldset>

        <label class="check-row"><input v-model="enableTLS" type="checkbox" /> 注入 TLS 连接配置</label>
        <p class="form-hint provision-footer-note">绑定成功后，发布模板才会生效。</p>
      </template>
      <p v-else-if="!loading" class="form-hint">没有可用于应用的数据库实例。请先登记或部署 MySQL；由 Manager 创建账号时还需配置实例管理凭据。</p>
    </div>
    <template #actions>
      <button class="btn" type="button" :disabled="submitting" @click="close">取消</button>
      <button v-if="pendingTaskID" class="btn btn-primary" type="button" @click="$emit('view-task', pendingTaskID)">查看数据库任务</button>
      <button v-else class="btn btn-primary" type="button" :disabled="loading || submitting || !selectedInstance || !executionNode" @click="submit">{{ submitting ? '提交中...' : useExistingAccount ? '确认绑定' : '创建并绑定' }}</button>
    </template>
  </BaseModal>
  <ErrorNoticeModal :open="Boolean(error)" :message="error" teleport @close="error = ''" />
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue'
import { createDatabaseOperation, getDatabaseExecutionNodes, getDatabases, getLegacyEnvironmentDatabaseDefault } from '../../api/databases.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SelectMenu from '../../components/SelectMenu.vue'

const props = defineProps({ open: Boolean, application: { type: Object, default: null }, template: { type: Object, default: null }, binding: { type: Object, default: null }, structureBindingPrefix: { type: String, default: '' }, pendingTaskID: { type: Number, default: null } })
const emit = defineEmits(['close', 'created', 'view-task'])
const formId = useId()
const environmentBinding = ref(null)
const instances = ref([])
const databaseInstanceID = ref(0)
const executionNode = ref('')
const databaseName = ref('')
const name = ref('')
const prefix = ref('')
const accessMode = ref('read_write')
const tablesText = ref('')
const allowDelete = ref(false)
const useExistingDatabase = ref(false)
const useExistingAccount = ref(false)
const databaseUsername = ref('')
const databasePassword = ref('')
const grantMissingPrivileges = ref(true)
const enableTLS = ref(false)
const hasMigrationAccount = ref(false)
const useExistingMigrationAccount = ref(false)
const migrationUsername = ref('')
const migrationPassword = ref('')
const loading = ref(false)
const submitting = ref(false)
const error = ref('')
let requestID = 0

const normalizedPrefix = computed(() => prefix.value.toUpperCase())
const canConfigureStructure = computed(() => Boolean(props.binding?.migration_username) ||
  (accessMode.value !== 'legacy' && (!props.structureBindingPrefix || props.binding?.prefix === props.structureBindingPrefix)))
const environmentClusterID = computed(() => Number(props.application?.environment?.cluster_id) || 0)
const legacyBinding = computed(() => props.binding && (!props.binding.access_mode || props.binding.access_mode === 'legacy'))
const sameDatabase = computed(() => Number(props.binding?.instance_id) === databaseInstanceID.value && props.binding?.database_name === databaseName.value)
const reuseRuntimePassword = computed(() => sameDatabase.value && props.binding.username === databaseUsername.value)
const reuseMigrationPassword = computed(() => sameDatabase.value && props.binding.migration_username === migrationUsername.value)
const generatedDatabaseName = computed(() => {
  const value = String(props.application?.name || '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '')
  return /^[a-z]/.test(value) ? value : `app_${value}`
})
const availableInstances = computed(() => instances.value.filter(item => {
  if (!['ready', 'registered'].includes(item.status)) return false
  if (item.mode === 'managed') return Number(item.cluster_id) === environmentClusterID.value
  if (item.connection_mode === 'gateway') return Number(item.private_gateway?.cluster_id) === environmentClusterID.value && ['ready', 'degraded'].includes(item.private_gateway?.status)
  return true
}))
const selectedInstance = computed(() => availableInstances.value.find(item => Number(item.id) === databaseInstanceID.value) || null)
const canGrantMissing = computed(() => accessMode.value !== 'legacy' &&
  (selectedInstance.value?.mode === 'managed' || Boolean(selectedInstance.value?.admin_username)))
const existingCredentialsHint = computed(() => {
  if (selectedInstance.value?.mode === 'external' && !selectedInstance.value.admin_username) {
    return '该实例尚未配置管理账号，可绑定已有库和已有账号。'
  }
  return ''
})
const instanceOptions = computed(() => availableInstances.value.map(item => ({
  value: item.id,
  label: `${item.name}${Number(item.id) === Number(environmentBinding.value?.instance?.id) ? ' · 原环境默认' : ''}`,
  triggerLabel: item.name,
  description: `${item.host}:${item.port}`,
})))
function reset() {
  const binding = props.binding
  environmentBinding.value = null
  instances.value = []
  databaseInstanceID.value = 0
  executionNode.value = ''
  name.value = binding?.name || binding?.prefix || ''
  prefix.value = binding?.prefix || ''
  accessMode.value = legacyBinding.value ? 'legacy' : binding?.access_mode || 'read_write'
  tablesText.value = (binding?.tables || []).join(', ')
  allowDelete.value = Boolean(binding?.allow_delete)
  databaseName.value = binding?.database_name || ''
  databaseUsername.value = binding?.username || ''
  databasePassword.value = ''
  grantMissingPrivileges.value = true
  useExistingDatabase.value = Boolean(binding)
  useExistingAccount.value = Boolean(binding)
  enableTLS.value = Boolean(binding?.tls)
  hasMigrationAccount.value = Boolean(binding?.migration_username)
  useExistingMigrationAccount.value = hasMigrationAccount.value
  migrationUsername.value = binding?.migration_username || ''
  migrationPassword.value = ''
  error.value = ''
}

function close() {
  if (submitting.value) return
  reset()
  emit('close')
}

watch(() => [props.open, props.template, props.binding], async ([open]) => {
  const current = ++requestID
  if (!open) return
  reset()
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
    const boundID = Number(props.binding?.instance_id || binding?.instance?.id) || 0
    databaseInstanceID.value = availableInstances.value.some(item => Number(item.id) === boundID) ? boundID : Number(availableInstances.value[0]?.id) || 0
    executionNode.value = [...(nodes || [])].filter(node => node.database_allowed).sort((left, right) => left.name.localeCompare(right.name))[0]?.name || ''
    if (!executionNode.value) error.value = '当前环境集群没有可运行数据库任务的节点'
  } catch (cause) {
    if (current === requestID) error.value = cause.message || '读取数据库实例失败'
  } finally {
    if (current === requestID) loading.value = false
  }
}, { immediate: true })

watch(useExistingDatabase, enabled => {
  if (!enabled) {
    useExistingAccount.value = false
    useExistingMigrationAccount.value = false
  }
})

watch(databaseInstanceID, () => {
  databasePassword.value = ''
  migrationPassword.value = ''
})

async function submit() {
  if (submitting.value || !selectedInstance.value || !executionNode.value || !props.application || !props.template) return
  if (!name.value || !/^[A-Z][A-Z0-9_]{0,25}$/.test(normalizedPrefix.value)) {
    error.value = '请填写连接名称和有效的变量前缀'
    return
  }
  if (useExistingDatabase.value && !databaseName.value) {
    error.value = '请填写已有数据库名'
    return
  }
  if (useExistingAccount.value && (!databaseUsername.value || (!databasePassword.value && !reuseRuntimePassword.value))) {
    error.value = '请填写已有数据库账号和密码'
    return
  }
  const configureStructure = canConfigureStructure.value && hasMigrationAccount.value
  if (configureStructure && (!migrationUsername.value || (useExistingMigrationAccount.value && !migrationPassword.value && !reuseMigrationPassword.value))) {
    error.value = '请填写独立迁移账号及所需的密码'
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
      template_revision: props.template.revision,
      ...(props.binding?.id ? { binding_id: props.binding.id } : {}),
      name: name.value,
      prefix: normalizedPrefix.value,
      access_mode: accessMode.value === 'legacy' ? '' : accessMode.value,
      tables: useExistingDatabase.value && accessMode.value !== 'legacy' ? tablesText.value.split(/[,，\s]+/).filter(Boolean) : [],
      allow_delete: accessMode.value === 'read_write' && allowDelete.value,
      tls: enableTLS.value,
      database_user: databaseUsername.value,
      use_existing_database: useExistingDatabase.value,
      use_existing_account: useExistingAccount.value,
      ...(useExistingAccount.value ? { database_password: databasePassword.value, grant_missing_privileges: canGrantMissing.value && grantMissingPrivileges.value } : {}),
      ...(databaseName.value ? { database_name: databaseName.value } : {}),
      ...(configureStructure ? {
        migration_username: migrationUsername.value,
        use_existing_migration_account: useExistingMigrationAccount.value,
        ...(useExistingMigrationAccount.value ? { migration_password: migrationPassword.value } : {}),
      } : {}),
    })
    databasePassword.value = ''
    migrationPassword.value = ''
    emit('created', task.id)
  } catch (cause) {
    error.value = cause.message || '保存数据库连接失败'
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
.provision-footer-note { padding-top: var(--space-12); border-top: 1px solid var(--border-muted); }
@media (max-width: 480px) { .provision-credentials { grid-template-columns: minmax(0, 1fr); } }
</style>
