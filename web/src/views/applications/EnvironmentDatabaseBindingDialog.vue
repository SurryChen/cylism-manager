<template>
  <BaseModal :open="open" title="环境数据库实例" size="medium" teleport @close="close">
    <div class="binding-form">
      <p class="form-hint">绑定后会检查此环境内已配置上线模板的应用，缺少数据库或账号时自动初始化并注入连接配置。每个应用使用独立数据库和账号；已有数据库数据会保留。</p>
      <p class="environment-context">{{ environment?.name }} · {{ environment?.namespace }} · {{ clusterName }}</p>
      <EmptyState v-if="loading" variant="loading" message="正在读取数据库实例..." />
      <label v-else class="form-group">
        <span class="form-label">MySQL 实例</span>
        <SelectMenu v-model.number="instanceID" aria-label="环境 MySQL 实例" :options="instanceOptions" :disabled="saving" />
      </label>
      <p v-if="!loading && !availableInstances.length" class="form-hint">暂无可用实例。请先在“云服务 → 数据库”登记或部署 MySQL，并为已有 MySQL 配置管理凭据。</p>
      <div v-if="saveResult" class="initialization-result" role="status">
        <strong>{{ saveResult.initialization_tasks?.length ? '环境已绑定，正在检查并初始化应用数据库' : '环境数据库绑定已保存' }}</strong>
        <p v-if="saveResult.initialization_tasks?.length">已提交 {{ saveResult.initialization_tasks.length }} 个初始化任务。任务会检测每个应用的数据库和账号，只补齐缺失部分。</p>
        <p v-else>没有需要新建的应用数据库任务。</p>
        <ul v-if="saveResult.initialization_warnings?.length">
          <li v-for="warning in saveResult.initialization_warnings" :key="warning">{{ warning }}</li>
        </ul>
      </div>
    </div>
    <template #actions>
      <button class="btn" type="button" :disabled="saving" @click="close">{{ saveResult ? '完成' : '取消' }}</button>
      <button v-if="saveResult?.initialization_tasks?.length" class="btn" type="button" :disabled="saving" @click="viewInitializationTask">查看初始化任务</button>
      <button v-if="!saveResult && currentInstanceID" class="btn btn-danger" type="button" :disabled="saving" @click="save(0)">解除绑定</button>
      <button v-if="!saveResult" class="btn btn-primary" type="button" :disabled="loading || saving || (!instanceID && !currentInstanceID)" @click="save(instanceID)">{{ saving ? '检查中...' : instanceID === currentInstanceID ? '重新检查并初始化' : '绑定并检查' }}</button>
    </template>
  </BaseModal>
  <ErrorNoticeModal :open="Boolean(error)" :message="error" teleport @close="error = ''" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { getDatabases, getEnvironmentDatabaseBinding, setEnvironmentDatabaseBinding } from '../../api/databases.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import { getClusters } from '../../api/clusters.js'

const props = defineProps({ open: Boolean, environment: { type: Object, default: null } })
const emit = defineEmits(['close', 'saved', 'task'])
const instances = ref([])
const clusters = ref([])
const instanceID = ref(0)
const currentInstanceID = ref(0)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const saveResult = ref(null)
let generation = 0

const clusterName = computed(() => clusters.value.find(item => Number(item.id) === Number(props.environment?.cluster_id))?.name || `集群 ${props.environment?.cluster_id || ''}`)
const availableInstances = computed(() => instances.value.filter(item => {
  if (!['ready', 'registered'].includes(item.status)) return false
  if (item.mode === 'managed') return Number(item.cluster_id) === Number(props.environment?.cluster_id)
  if (item.connection_mode === 'gateway') return Number(item.private_gateway?.cluster_id) === Number(props.environment?.cluster_id) && ['ready', 'degraded'].includes(item.private_gateway?.status)
  return true
}))
const instanceOptions = computed(() => [
  { value: 0, label: '未绑定' },
  ...availableInstances.value.map(item => ({
    value: item.id,
    label: `${item.name} · ${item.mode === 'managed' ? '独立 MySQL' : item.admin_username ? '已有 MySQL / RDS' : '需先配置管理账号'}`,
    disabled: item.mode !== 'managed' && !item.admin_username,
  })),
])

function close() {
  if (saving.value) return
  saveResult.value = null
  emit('close')
}

function viewInitializationTask() {
  const task = saveResult.value?.initialization_tasks?.[0]
  if (!task) return
  emit('task', task.id)
  close()
}

async function load() {
  if (!props.open || !props.environment?.id) return
  const current = ++generation
  loading.value = true
  error.value = ''
  saveResult.value = null
  try {
    const [instancesResult, clustersResult, binding] = await Promise.all([
      getDatabases(), getClusters(), getEnvironmentDatabaseBinding(props.environment.id),
    ])
    if (current !== generation) return
    instances.value = instancesResult || []
    clusters.value = clustersResult || []
    currentInstanceID.value = Number(binding?.instance?.id) || 0
    instanceID.value = currentInstanceID.value
  } catch (cause) {
    if (current === generation) error.value = cause.message || '读取环境数据库配置失败'
  } finally {
    if (current === generation) loading.value = false
  }
}

async function save(value) {
  if (saving.value || !props.environment?.id) return
  saving.value = true
  error.value = ''
  try {
    const result = await setEnvironmentDatabaseBinding(props.environment.id, value)
    currentInstanceID.value = Number(value) || 0
    instanceID.value = currentInstanceID.value
    saveResult.value = result
    emit('saved', result)
  } catch (cause) {
    error.value = cause.message || '保存环境数据库失败'
  } finally {
    saving.value = false
  }
}

watch(() => [props.open, props.environment?.id], ([open]) => { if (open) void load() }, { immediate: true })
</script>

<style scoped>
.binding-form { display: grid; gap: var(--space-16); }
.binding-form .form-group { margin: 0; }
.environment-context { margin: -8px 0 0; color: var(--text-secondary); font: 12px/1.5 var(--font-mono); overflow-wrap: anywhere; }
.initialization-result { display: grid; gap: 6px; padding: 12px; border: 1px solid var(--border-muted); border-radius: var(--radius-card); background: var(--surface-subtle); font-size: 12px; }
.initialization-result p, .initialization-result ul { margin: 0; color: var(--text-secondary); }
.initialization-result ul { padding-left: 18px; }
</style>
