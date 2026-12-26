<template>
  <BaseModal :open="open" :title="isPrimary ? (binding ? '更换主数据库' : '绑定主数据库') : (binding ? '编辑附加数据库' : '新增附加数据库')" size="large" teleport @close="close">
    <div class="database-provision-form">
      <p class="provision-context">{{ application?.name }} · {{ template?.name }}<template v-if="binding"> · 编辑 {{ binding.prefix }}</template></p>
      <template v-if="pendingTaskID">
        <p class="form-hint">数据库创建与绑定任务 #{{ pendingTaskID }} 已提交。可返回查看任务进度，任务完成前不能重复提交。</p>
      </template>
      <EmptyState v-else-if="loading" variant="loading" message="正在读取数据库实例与执行节点..." />
      <template v-else-if="selectedInstance">
        <fieldset class="provision-fields" :disabled="submitting">
          <div class="provision-layout" :class="{ 'provision-layout--single': isPrimary }">
            <section class="provision-panel">
              <h3 class="provision-panel-title">连接与数据库</h3>
              <div class="provision-credentials">
                <label class="form-group"><span class="form-label">连接名称</span><input v-model.trim="name" class="form-input" maxlength="128" :placeholder="isPrimary ? '例如 应用自有库' : '例如 游戏数据查询'" /></label>
                <label class="form-group"><span class="form-label">变量前缀</span><input v-model.trim="prefix" class="form-input" maxlength="26" :readonly="Boolean(binding)" :placeholder="isPrimary ? '例如 DATABASE' : '例如 GAME_DB_READ'" /></label>
              </div>
              <div class="form-group">
                <label class="form-label" :for="`${formId}-instance`">数据库实例</label>
                <SelectMenu :id="`${formId}-instance`" v-model.number="databaseInstanceID" aria-label="目标数据库实例" :options="instanceOptions" :disabled="submitting" />
                <p v-if="existingCredentialsHint" class="form-hint">{{ existingCredentialsHint }}</p>
                <p v-if="selectedInstance.metadata?.read_only" class="form-hint">{{ isPrimary ? '最近检查显示该实例为只读，请选择可写实例。' : '最近检查显示该实例为只读，可验证已有只读账号。' }}</p>
              </div>
              <div class="provision-subsection">
                <div class="permission-line">
                  <span class="permission-label">数据库</span>
                  <div class="provision-options">
                    <label><input v-model="useExistingDatabase" type="radio" :name="`${formId}-database`" :value="true" />使用已有库</label>
                    <label><input v-model="useExistingDatabase" type="radio" :name="`${formId}-database`" :value="false" />创建新库</label>
                  </div>
                </div>
                <input v-model.trim="databaseName" class="form-input" maxlength="64" aria-label="数据库名" :placeholder="useExistingDatabase ? '填写已有数据库名' : generatedDatabaseName" />
              </div>
            </section>

            <section v-if="!isPrimary" class="provision-panel">
              <h3 class="provision-panel-title">运行权限</h3>
              <div class="permission-line">
                <span class="permission-label">授权范围</span>
                <div v-if="useExistingDatabase" class="provision-options">
                  <label><input v-model="accessScope" type="radio" :name="`${formId}-scope`" value="database" />整库<small>含新建表</small></label>
                  <label><input v-model="accessScope" type="radio" :name="`${formId}-scope`" value="tables" />指定表</label>
                </div>
                <span v-else class="permission-static">整库<small>新建库包含后续新建表</small></span>
              </div>
              <label v-if="useExistingDatabase && accessScope === 'tables'" class="form-group">
                <span class="form-label">授权数据表</span>
                <input v-model.trim="tablesText" class="form-input" placeholder="填写逗号分隔表名，例如 players, orders" />
              </label>
              <div class="permission-ops">
                <div class="permission-ops-head">
                  <span class="permission-label">操作权限</span>
                  <div class="provision-presets" aria-label="常用权限组合">
                    <button v-for="preset in PRIVILEGE_PRESETS" :key="preset.label" type="button" class="btn btn-sm" @click="privileges = [...preset.privileges]">{{ preset.label }}</button>
                  </div>
                </div>
                <div class="provision-options provision-privileges">
                  <label v-for="option in DATABASE_PRIVILEGE_OPTIONS" :key="option.value">
                    <input v-model="privileges" type="checkbox" :value="option.value" />{{ option.label }}
                  </label>
                </div>
                <p class="form-hint">自由组合，至少选择一项；不含建表、改表、删表。</p>
              </div>
              <p v-if="privileges.includes('DELETE')" class="form-hint provision-warning">删除权限允许删除所选范围内的数据记录。</p>
              <div class="permission-summary">
                <span class="permission-label">授权结果</span>
                <span>{{ permissionPreview }}</span>
              </div>
            </section>
          </div>

          <section class="provision-panel provision-panel--account">
            <h3 class="provision-panel-title">应用账号</h3>
            <div v-if="useExistingDatabase" class="provision-options">
              <label><input v-model="useExistingAccount" type="radio" :name="`${formId}-account`" :value="true" />使用已有账号</label>
              <label><input v-model="useExistingAccount" type="radio" :name="`${formId}-account`" :value="false" />创建应用账号</label>
            </div>
            <template v-if="useExistingAccount">
              <div class="provision-credentials">
                <label class="form-group"><span class="form-label">数据库账号</span><input v-model.trim="databaseUsername" class="form-input" maxlength="32" autocomplete="off" /></label>
                <label class="form-group"><span class="form-label">账号密码</span><input v-model="databasePassword" class="form-input" type="password" autocomplete="new-password" :placeholder="reuseRuntimePassword ? '留空保留已保存密码' : '填写账号密码'" /></label>
              </div>
              <div class="provision-account-foot">
                <template v-if="canSyncPermissions">
                  <label class="check-row"><input v-model="syncPermissions" type="checkbox" /> 按所选权限自动同步（补齐缺少、回收多余）</label>
                  <p class="form-hint">{{ syncPermissions ? '仅调整目标数据库上的运行权限，不会修改其他数据库。' : '仅校验已有账号权限，不会自动调整。' }}</p>
                </template>
                <p v-else class="form-hint">当前实例未配置管理账号，仅校验已有账号权限。</p>
              </div>
            </template>
            <label v-else class="form-group"><span class="form-label">新账号名称</span><input v-model.trim="databaseUsername" class="form-input" maxlength="32" autocomplete="off" placeholder="留空由 Manager 生成" /></label>
          </section>

          <section v-if="isPrimary" class="provision-panel">
            <h3 class="provision-panel-title">数据库结构</h3>
            <label class="check-row"><input v-model="hasMigrationAccount" type="checkbox" /> 配置独立迁移账号</label>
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
          </section>

          <div class="provision-footer">
            <label class="check-row"><input v-model="enableTLS" type="checkbox" /> 注入 TLS 连接配置</label>
            <p class="form-hint">绑定成功后，发布或滚动重启应用即可加载连接配置。</p>
          </div>
        </fieldset>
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
import { DATABASE_PRIVILEGE_OPTIONS, databaseBindingAccessScope, databaseBindingPrivileges, databasePrivilegeLabels, normalizeDatabasePrivileges } from './databaseBindings.js'

const props = defineProps({ open: Boolean, application: { type: Object, default: null }, template: { type: Object, default: null }, binding: { type: Object, default: null }, bindingRole: { type: String, default: 'additional' }, pendingTaskID: { type: Number, default: null } })
const emit = defineEmits(['close', 'created', 'view-task'])
const formId = useId()
const environmentBinding = ref(null)
const instances = ref([])
const databaseInstanceID = ref(0)
const executionNode = ref('')
const databaseName = ref('')
const name = ref('')
const prefix = ref('')
const accessScope = ref('database')
const privileges = ref(['SELECT', 'INSERT', 'UPDATE'])
const tablesText = ref('')
const useExistingDatabase = ref(false)
const useExistingAccount = ref(false)
const databaseUsername = ref('')
const databasePassword = ref('')
const syncPermissions = ref(true)
const enableTLS = ref(false)
const hasMigrationAccount = ref(false)
const useExistingMigrationAccount = ref(false)
const migrationUsername = ref('')
const migrationPassword = ref('')
const loading = ref(false)
const submitting = ref(false)
const error = ref('')
let requestID = 0

const PRIVILEGE_PRESETS = [
  { label: '只读', privileges: ['SELECT'] },
  { label: '读写', privileges: ['SELECT', 'INSERT', 'UPDATE'] },
  { label: '完整读写', privileges: ['SELECT', 'INSERT', 'UPDATE', 'DELETE'] },
]

const normalizedPrefix = computed(() => prefix.value.toUpperCase())
const isPrimary = computed(() => props.bindingRole === 'primary')
const environmentClusterID = computed(() => Number(props.application?.environment?.cluster_id) || 0)
const selectedTableNames = computed(() => tablesText.value.split(/[,，\s]+/).filter(Boolean))
const permissionPreview = computed(() => {
  const operations = databasePrivilegeLabels(privileges.value).join('、')
  if (!operations) return '请至少选择一项操作权限'
  if (accessScope.value === 'tables') {
    return selectedTableNames.value.length ? `指定表 ${selectedTableNames.value.join('、')} · ${operations}` : '指定表 · 请填写表名'
  }
  return `整库 · ${operations}`
})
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
const canSyncPermissions = computed(() => !isPrimary.value &&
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
  accessScope.value = databaseBindingAccessScope(binding)
  const savedPrivileges = databaseBindingPrivileges(binding)
  privileges.value = savedPrivileges.length ? savedPrivileges : ['SELECT', 'INSERT', 'UPDATE']
  if (!binding) accessScope.value = 'database'
  tablesText.value = (binding?.tables || []).join(', ')
  databaseName.value = binding?.database_name || ''
  databaseUsername.value = binding?.username || ''
  databasePassword.value = ''
  syncPermissions.value = true
  useExistingDatabase.value = Boolean(binding)
  useExistingAccount.value = Boolean(binding)
  enableTLS.value = Boolean(binding?.tls)
  hasMigrationAccount.value = isPrimary.value && Boolean(binding?.migration_username)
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
    if (!isPrimary.value) accessScope.value = 'database'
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
  const selectedPrivileges = normalizeDatabasePrivileges(privileges.value)
  if (!isPrimary.value) {
    if (!selectedPrivileges.length) {
      error.value = '请至少选择一项操作权限'
      return
    }
    if (accessScope.value === 'tables' && !selectedTableNames.value.length) {
      error.value = '请填写要授权的数据表'
      return
    }
  }
  if (useExistingAccount.value && (!databaseUsername.value || (!databasePassword.value && !reuseRuntimePassword.value))) {
    error.value = '请填写已有数据库账号和密码'
    return
  }
  const configureStructure = isPrimary.value && hasMigrationAccount.value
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
      binding_role: props.bindingRole,
      ...(isPrimary.value ? {} : {
        access_scope: accessScope.value,
        privileges: selectedPrivileges,
        tables: accessScope.value === 'tables' && useExistingDatabase.value ? selectedTableNames.value : [],
      }),
      tls: enableTLS.value,
      database_user: databaseUsername.value,
      use_existing_database: useExistingDatabase.value,
      use_existing_account: useExistingAccount.value,
      ...(useExistingAccount.value ? {
        database_password: databasePassword.value,
        ...(canSyncPermissions.value && syncPermissions.value ? { sync_permissions: true } : {}),
      } : {}),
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
.database-provision-form { display: grid; gap: var(--space-12); font-size: 13px; }
.database-provision-form .form-group { min-width: 0; margin: 0; }
.database-provision-form .form-label { font-size: 12px; font-weight: 600; }
.database-provision-form .form-input,
.database-provision-form :deep(.select-menu-trigger) { font-size: inherit; }
.database-provision-form .form-hint { margin: 0; font-size: 12px; }
.database-provision-form .check-row { display: flex; align-items: center; gap: var(--space-8); margin: 0; color: var(--text-secondary); font-size: 12px; }
.database-provision-form .check-row input { margin: 0; accent-color: var(--action-primary); }
.provision-context { margin: 0; color: var(--text-secondary); font-size: 12px; }
.provision-fields { display: grid; min-width: 0; gap: var(--space-12); margin: 0; padding: 0; border: 0; }
.provision-layout { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); align-items: stretch; gap: var(--space-12); }
.provision-layout--single { grid-template-columns: minmax(0, 1fr); }
.provision-panel { display: grid; min-width: 0; align-content: start; gap: var(--space-12); padding: var(--space-16); border: 1px solid var(--border-muted); border-radius: var(--radius-panel, 12px); background: var(--surface-subtle); }
.provision-panel-title { margin: 0; color: var(--text-primary); font-size: 13px; font-weight: 700; line-height: 1.3; }
.provision-subsection { display: grid; min-width: 0; gap: var(--space-8); }
.provision-options { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8) var(--space-16); }
.provision-options label { display: flex; align-items: center; gap: var(--space-8); }
.provision-options input { margin: 0; accent-color: var(--action-primary); }
.provision-options small, .permission-static small { color: var(--text-muted); font-size: 11px; font-weight: 400; }
.permission-line { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8) var(--space-16); }
.permission-label { color: var(--text-secondary); font-size: 12px; font-weight: 600; white-space: nowrap; }
.permission-static { display: inline-flex; align-items: center; gap: var(--space-8); color: var(--text-primary); font-size: 13px; }
.permission-ops { display: grid; gap: var(--space-8); }
.permission-ops-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--space-8); }
.provision-privileges { gap: var(--space-8) var(--space-16); }
.provision-presets { display: flex; flex-wrap: wrap; gap: var(--space-4); }
.provision-presets .btn-sm { min-height: 26px; padding: 3px 8px; }
.provision-warning { color: var(--warning); }
.permission-summary { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8) var(--space-12); padding: var(--space-8) var(--space-12); border-radius: var(--radius-control); background: var(--surface-subtle); color: var(--text-primary); font-size: 12px; }
.provision-panel .permission-summary { background: var(--surface-raised); }
.provision-credentials { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-12); }
.provision-account-foot { display: grid; gap: var(--space-8); }
.provision-footer { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--space-8) var(--space-16); padding: var(--space-4) 0 0; }
.provision-footer .check-row { margin: 0; }
@media (max-width: 640px) {
  .provision-layout { grid-template-columns: minmax(0, 1fr); }
  .provision-credentials { grid-template-columns: minmax(0, 1fr); }
  .provision-panel { padding: var(--space-12); }
}
</style>
