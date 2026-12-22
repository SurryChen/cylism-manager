<template>
  <BaseModal teleport open title="迁移应用" :show-close="!busy" :close-on-overlay="!busy" :close-on-escape="!busy" @close="$emit('close')">
    <EmptyState v-if="loading" variant="loading" message="正在读取迁移配置..." />
    <template v-else-if="options">
      <div class="migration-location">
        <span class="badge badge-offline">当前运行位置</span>
        <span>{{ sourceLabel }}</span>
      </div>

      <section v-if="!current" class="migration-section">
        <h3 class="migration-section-title">选择目标项目与环境</h3>
        <p class="form-hint">迁移会在目标环境的独立命名空间中重建运行资源；应用 ID、发布历史、上线模板、数据库绑定和自动发布回调保持不变。</p>
        <div class="migration-target-grid">
          <div class="form-group">
            <span class="form-label">目标项目</span>
            <SelectMenu :model-value="targetProjectID" :options="projectOptions" aria-label="目标项目" :disabled="busy" @update:model-value="selectProject" />
          </div>
          <div class="form-group">
            <span class="form-label">目标环境</span>
            <SelectMenu :model-value="targetEnvironmentID" :options="environmentOptions" aria-label="目标环境" :disabled="busy || !targetProjectID" @update:model-value="selectEnvironment" />
          </div>
        </div>
        <p v-if="targetPath" class="form-hint">迁移方向：{{ sourceLabel }} → {{ targetPath }}</p>
        <p v-else-if="options.projects.length === 0" class="form-hint">当前用户暂无可迁移的目标项目与环境。</p>
        <div class="migration-actions">
          <button class="btn btn-primary" type="button" :disabled="busy || !targetEnvironmentID" @click="runPreflight">{{ busy ? '预检中...' : '检查并预览影响' }}</button>
        </div>
      </section>

      <section v-if="preflight && !current" class="migration-section">
        <h3 class="migration-section-title">迁移预检</h3>
        <div class="migration-summary">
          <span>当前版本：{{ preflight.version || `#${preflight.release_id}` }}</span>
          <span>目标集群：{{ preflight.target.cluster_id }} · 命名空间：{{ preflight.target.namespace }}</span>
        </div>
        <div v-if="preflight.blockers.length" class="migration-blockers">
          <strong>存在阻塞项，暂时不能迁移</strong>
          <ul>
            <li v-for="(item, index) in preflight.blockers" :key="`${item.code}-${index}`">{{ item.message }}</li>
          </ul>
        </div>
        <div v-else class="migration-ok">
          <span class="badge badge-online">预检通过</span>
          <span v-if="preflight.domains.length">随迁移移动域名：{{ preflight.domains.join('、') }}</span>
          <span v-else>不涉及托管域名归属变更</span>
        </div>
        <div class="migration-modes" v-if="!preflight.blockers.length">
          <h4>迁移方式</h4>
          <label class="check-row">
            <input v-model="selectedMode" type="radio" value="maintenance" :disabled="!modeEligible('maintenance') || busy" />
            <span>维护窗口（推荐）：先预配目标资源，再短暂停止源实例并启动目标，校验后切换入口</span>
          </label>
          <p v-if="!modeEligible('maintenance')" class="form-hint">{{ modeReason('maintenance') }}</p>
          <label class="check-row">
            <input v-model="selectedMode" type="radio" value="parallel" :disabled="!modeEligible('parallel') || busy" />
            <span>并行验证：源实例持续服务，同时启动目标副本验证后再切流（需确认数据库、会话和后台任务可并行）</span>
          </label>
          <p v-if="!modeEligible('parallel')" class="form-hint">{{ modeReason('parallel') }}</p>
        </div>
        <div class="migration-preview-grid">
          <div>
            <h4>需要复制/生成的资源</h4>
            <p class="form-hint">ConfigMap：{{ preflight.config_maps.join('、') || '无' }}</p>
            <p class="form-hint">Secret：{{ preflight.secrets.join('、') || '无' }}</p>
            <p v-if="preflight.claims.length" class="form-hint">本地卷：{{ preflight.claims.join('、') }}</p>
            <p v-if="preflight.routes.length" class="form-hint">入口路由：{{ preflight.routes.join('、') }}</p>
            <p v-if="preflight.manual_validation" class="form-hint">应用未配置就绪探针，切流前需要人工验证目标实例。</p>
          </div>
          <div>
            <h4>保持不变</h4>
            <p class="form-hint">{{ preflight.preserved.join('、') }}</p>
            <p v-for="(note, index) in preflight.manual_notes || []" :key="index" class="form-hint">{{ note }}</p>
          </div>
        </div>
        <div class="migration-actions">
          <button class="btn btn-primary" type="button" :disabled="busy || !selectedMode || !modeEligible(selectedMode)" @click="createMigration">{{ busy ? '创建中...' : '确认开始迁移' }}</button>
          <button class="btn" type="button" :disabled="busy" @click="preflight = null">重新选择目标</button>
        </div>
      </section>

      <section v-if="current" class="migration-section">
        <h3 class="migration-section-title">迁移进度</h3>
        <div class="migration-location">
          <span class="badge" :class="current.status === 'completed' ? 'badge-online' : 'badge-deploying'">{{ currentStatusLabel }}</span>
          <span>{{ currentPath }}</span>
          <span>方式：{{ current.mode === 'parallel' ? '并行验证' : '维护窗口' }}</span>
          <span v-if="current.version">版本：{{ current.version }}</span>
        </div>
        <div v-if="current.status === 'active'" class="phase-timeline">
          <span v-for="phase in phases" :key="phase.id" class="phase-step" :class="{ active: phase.id === current.phase, done: phaseDone(phase.id) }">{{ phase.label }}</span>
        </div>
        <p v-if="current.running" class="form-hint" role="status">后台任务执行中，关闭弹窗后仍会继续...</p>
        <p v-if="current.detail" class="form-hint migration-detail">{{ current.detail }}</p>
        <div v-if="current.status === 'active' && current.actions.length" class="migration-actions">
          <template v-for="action in current.actions" :key="action">
            <button v-if="action !== 'adopt'" class="btn" :class="{ 'btn-primary': action === 'start' || action === 'switch' || action === 'prepare' }" type="button" :disabled="busy || current.running" @click="runAction(action)">{{ actionLabel(action) }}</button>
          </template>
          <label v-if="current.actions.includes('adopt')" class="check-row">
            <input v-model="adoptConfirmed" type="checkbox" :disabled="busy || current.running" />已验证目标入口和实际访问，确认把应用接管到目标项目/环境
          </label>
          <button v-if="current.actions.includes('adopt')" class="btn btn-primary" type="button" :disabled="busy || current.running || !adoptConfirmed" @click="runAction('adopt')">{{ busy ? '接管中...' : '确认接管' }}</button>
        </div>
      </section>

      <p v-if="actionError" class="form-hint migration-error" role="alert">{{ actionError }}</p>

      <section v-if="history.length" class="migration-section">
        <h3 class="migration-section-title">迁移历史</h3>
        <div v-for="item in history" :key="item.id" class="migration-history-row">
          <button type="button" class="migration-history-main" @click="selectHistory(item)">
            <span class="badge" :class="item.status === 'completed' ? 'badge-online' : item.status === 'active' ? 'badge-deploying' : 'badge-offline'">{{ statusLabel(item.status) }}</span>
            <span>#{{ item.id }} · {{ item.version || `Release #${item.release_id}` }} · {{ item.source_namespace }} → {{ item.target_namespace }}</span>
            <span v-if="item.cleanup_status === 'completed'" class="form-hint">旧资源已清理</span>
          </button>
        </div>
        <div v-if="selectedHistory" class="migration-cleanup">
          <h4>旧资源清理 · 迁移 #{{ selectedHistory.id }}</h4>
          <p class="form-hint">清理仅针对本次迁移记录的源命名空间旧资源，不会删除命名空间或仍在使用的共享资源。</p>
          <div class="migration-actions">
            <button class="btn btn-sm" type="button" :disabled="busy" @click="loadCleanupPreview(selectedHistory)">{{ cleanupPreview ? '刷新旧资源清单' : '预览旧资源清单' }}</button>
          </div>
          <template v-if="cleanupPreview">
            <p class="form-hint">可清理 {{ cleanupPreview.deletable }} 项，跳过 {{ cleanupPreview.skipped }} 项。</p>
            <ul class="migration-resource-list">
              <li v-for="(item, index) in cleanupPreview.items" :key="`${item.kind}-${item.name}-${index}`">
                <span class="badge" :class="item.action === 'delete' ? 'badge-online' : 'badge-offline'">{{ item.action === 'delete' ? '可清理' : '跳过' }}</span>
                {{ item.kind }} / {{ item.name }}<span v-if="item.reason" class="form-hint">（{{ item.reason }}）</span>
              </li>
            </ul>
            <p v-if="cleanupPreview.deletable > 0 && selectedHistory.cleanup_status !== 'completed'" class="form-hint">清理后如需迁回原环境，需要重新执行一次迁移。</p>
            <label v-if="cleanupPreview.deletable > 0 && selectedHistory.cleanup_status !== 'completed'" class="check-row">
              <input v-model="cleanupConfirmed" type="checkbox" :disabled="busy" />确认清理上列标记为“可清理”的旧资源
            </label>
            <div v-if="cleanupPreview.deletable > 0 && selectedHistory.cleanup_status !== 'completed'" class="migration-actions">
              <button class="btn btn-danger" type="button" :disabled="busy || !cleanupConfirmed" @click="confirmCleanup">{{ busy ? '清理中...' : '清理旧资源' }}</button>
            </div>
          </template>
        </div>
      </section>
    </template>
    <template #actions><button class="btn" :disabled="busy" @click="$emit('close')">关闭</button></template>
  </BaseModal>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import {
  adoptApplicationMigration, cancelApplicationMigration, cleanupApplicationMigration, createApplicationMigration,
  getApplicationMigration, getApplicationMigrationOptions, preflightApplicationMigration,
  prepareApplicationMigration, previewApplicationMigrationCleanup, restoreApplicationMigration,
  startApplicationMigration, switchApplicationMigration,
} from '../../api/applications.js'

const props = defineProps({ applicationId: { type: String, required: true } })
const emit = defineEmits(['close', 'error', 'adopted'])
const loading = ref(true)
const busy = ref(false)
const options = ref(null)
const targetProjectID = ref(0)
const targetEnvironmentID = ref(0)
const preflight = ref(null)
const selectedMode = ref('')
const current = ref(null)
const actionError = ref('')
const adoptConfirmed = ref(false)
const selectedHistory = ref(null)
const cleanupPreview = ref(null)
const cleanupConfirmed = ref(false)
let pollTimer
let closed = false

const phases = [
  { id: 'preparing', label: '预配目标' },
  { id: 'prepared', label: '预配完成' },
  { id: 'starting', label: '启动目标' },
  { id: 'switching', label: '切换入口' },
  { id: 'routed', label: '等待接管' },
]
const phaseOrder = phases.map(item => item.id)
const projectOptions = computed(() => (options.value?.projects || []).map(project => ({ value: project.id, label: project.name, description: `${project.environments.length} 个可用环境` })))
const selectedProject = computed(() => (options.value?.projects || []).find(project => project.id === Number(targetProjectID.value)) || null)
const environmentOptions = computed(() => (selectedProject.value?.environments || []).map(environment => ({
  value: environment.id, label: environment.name, description: `命名空间 ${environment.namespace} · 集群 #${environment.cluster_id}`,
})))
const targetEnvironment = computed(() => selectedProject.value?.environments?.find(environment => environment.id === Number(targetEnvironmentID.value)) || null)
const sourceLabel = computed(() => {
  const source = options.value?.source || {}
  return `${source.project_name || '当前项目'} / ${source.environment_name || '当前环境'} / ${source.namespace || ''}`
})
const targetPath = computed(() => {
  if (!selectedProject.value || !targetEnvironment.value) return ''
  return `${selectedProject.value.name} / ${targetEnvironment.value.name} / ${targetEnvironment.value.namespace}`
})
const currentPath = computed(() => {
  if (!current.value) return ''
  return `${current.value.source_namespace} → ${current.value.target_namespace}`
})
const currentStatusLabel = computed(() => {
  if (!current.value) return ''
  if (current.value.status !== 'active') return statusLabel(current.value.status)
  return phaseLabel(current.value.phase)
})
const history = computed(() => {
  const items = [...(options.value?.migrations || [])]
  if (current.value && current.value.status !== 'active' && !items.some(item => item.id === current.value.id)) items.unshift(current.value)
  return items
})

onMounted(async () => {
  await loadOptions()
})
onBeforeUnmount(() => {
  closed = true
  clearTimeout(pollTimer)
})

async function loadOptions() {
  try {
    options.value = await getApplicationMigrationOptions(props.applicationId)
    if (options.value.active_migration) {
      current.value = options.value.active_migration
      schedulePoll()
    } else if (options.value.projects.length === 1) {
      targetProjectID.value = options.value.projects[0].id
    }
  } catch (error) {
    emit('error', error.message || '读取迁移配置失败')
    emit('close')
  } finally {
    loading.value = false
  }
}

function selectProject(value) {
  targetProjectID.value = Number(value) || 0
  targetEnvironmentID.value = 0
  preflight.value = null
}
function selectEnvironment(value) {
  targetEnvironmentID.value = Number(value) || 0
  preflight.value = null
}
function modeOption(mode) { return preflight.value?.modes?.[mode] || { eligible: false, reasons: [] } }
function modeEligible(mode) { return Boolean(modeOption(mode).eligible) }
function modeReason(mode) { return (modeOption(mode).reasons || []).join('；') || '当前应用不满足该方式' }

async function runPreflight() {
  if (!targetEnvironmentID.value || busy.value) return
  busy.value = true
  actionError.value = ''
  try {
    preflight.value = await preflightApplicationMigration(props.applicationId, { target_environment_id: targetEnvironmentID.value })
    selectedMode.value = modeEligible('maintenance') ? 'maintenance' : modeEligible('parallel') ? 'parallel' : ''
  } catch (error) {
    actionError.value = error.message || '迁移预检失败'
  } finally {
    busy.value = false
  }
}

async function createMigration() {
  if (!preflight.value || !selectedMode.value || busy.value) return
  busy.value = true
  actionError.value = ''
  try {
    const task = await createApplicationMigration(props.applicationId, {
      target_environment_id: targetEnvironmentID.value, mode: selectedMode.value, preflight_token: preflight.value.token,
    })
    current.value = task
    preflight.value = null
    adoptConfirmed.value = false
    busy.value = false
    await runAction('prepare', true)
  } catch (error) {
    actionError.value = error.message || '创建迁移任务失败'
    busy.value = false
  }
}

async function runAction(action, silent = false) {
  if (!current.value || busy.value) return
  if (action === 'cancel' && !silent && !window.confirm('确认取消迁移并清理目标命名空间中本任务创建的资源？')) return
  if (action === 'restore' && !silent && !window.confirm('确认恢复源实例并停止目标实例？')) return
  busy.value = true
  actionError.value = ''
  try {
    const id = current.value.id
    let result
    if (action === 'adopt') {
      result = await adoptApplicationMigration(props.applicationId, id, { confirmed: true, revision: current.value.revision })
      current.value = result.migration
      clearTimeout(pollTimer)
      emit('adopted', { project_id: result.project_id, environment_id: result.environment_id, migration_id: id })
      return
    }
    if (action === 'prepare') result = await prepareApplicationMigration(props.applicationId, id)
    else if (action === 'start') result = await startApplicationMigration(props.applicationId, id)
    else if (action === 'switch') result = await switchApplicationMigration(props.applicationId, id)
    else if (action === 'restore') result = await restoreApplicationMigration(props.applicationId, id)
    else if (action === 'cancel') result = await cancelApplicationMigration(props.applicationId, id)
    if (result) current.value = result
    schedulePoll()
  } catch (error) {
    actionError.value = error.message || '迁移操作失败'
    await refreshCurrent()
  } finally {
    busy.value = false
  }
}

async function refreshCurrent() {
  if (!current.value || !current.value.id) return
  try {
    const updated = await getApplicationMigration(props.applicationId, current.value.id)
    if (closed) return
    current.value = updated
    if (updated.status === 'active') schedulePoll()
    else if (updated.status === 'canceled') await refreshHistory()
  } catch { /* keep last known state */ }
}

async function refreshHistory() {
  try {
    const result = await getApplicationMigrationOptions(props.applicationId)
    if (closed) return
    options.value = { ...result, active_migration: result.active_migration }
    if (selectedHistory.value) selectedHistory.value = history.value.find(item => item.id === selectedHistory.value.id) || null
  } catch { /* keep last known state */ }
}

function schedulePoll() {
  clearTimeout(pollTimer)
  if (closed || !current.value || current.value.status !== 'active') return
  pollTimer = setTimeout(async () => {
    await refreshCurrent()
    if (closed || !current.value || current.value.status !== 'active') return
    if (!current.value.running || current.value.actions.length) schedulePoll()
    else schedulePoll()
  }, 3000)
}

function phaseLabel(phase) {
  return ({ preparing: '预配目标环境', prepared: '目标已预配', stopping: '停止源实例', starting: '启动目标实例', switching: '切换入口', routed: '入口已切换，等待接管', restoring: '恢复源实例', canceling: '取消并清理目标' })[phase] || phase
}
function phaseDone(phase) {
  const currentPhase = current.value?.phase
  if (currentPhase === 'stopping') return phaseOrder.indexOf(phase) < phaseOrder.indexOf('starting')
  return phaseOrder.indexOf(phase) < phaseOrder.indexOf(currentPhase)
}
function actionLabel(action) {
  return ({ prepare: '重新预配', start: '开始迁移', switch: '切换入口', restore: '恢复源实例', cancel: '取消迁移' })[action] || action
}
function statusLabel(status) {
  return ({ active: '进行中', completed: '已接管', canceled: '已取消', failed: '失败' })[status] || status
}

async function selectHistory(item) {
  selectedHistory.value = item
  cleanupPreview.value = null
  cleanupConfirmed.value = false
  if (item.status === 'active') {
    current.value = item
    schedulePoll()
  }
}
async function loadCleanupPreview(item) {
  if (busy.value) return
  busy.value = true
  actionError.value = ''
  try {
    cleanupPreview.value = await previewApplicationMigrationCleanup(props.applicationId, item.id)
    cleanupConfirmed.value = false
  } catch (error) {
    actionError.value = error.message || '读取旧资源清单失败'
  } finally {
    busy.value = false
  }
}
async function confirmCleanup() {
  if (!selectedHistory.value || busy.value || !cleanupConfirmed.value) return
  busy.value = true
  actionError.value = ''
  try {
    const result = await cleanupApplicationMigration(props.applicationId, selectedHistory.value.id, { confirmed: true, revision: selectedHistory.value.revision })
    cleanupPreview.value = { items: result.items || [], deletable: result.deletable || 0, skipped: (result.items || []).filter(item => item.action !== 'deleted' && item.action !== 'delete').length }
    cleanupConfirmed.value = false
    await refreshHistory()
    if (selectedHistory.value) {
      const updated = history.value.find(item => item.id === selectedHistory.value.id)
      if (updated) selectedHistory.value = updated
    }
    if (current.value?.id === selectedHistory.value?.id) current.value = selectedHistory.value
  } catch (error) {
    actionError.value = error.message || '清理旧资源失败'
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.migration-section { margin-bottom: var(--space-16); }
.migration-section-title { margin: 0 0 var(--space-8); font-size: 14px; }
.migration-location { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); margin-bottom: var(--space-12); color: var(--text-secondary); font-size: 12px; }
.migration-target-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-12); }
.migration-actions { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); margin-top: var(--space-12); }
.migration-summary { display: flex; flex-wrap: wrap; gap: var(--space-12); margin-bottom: var(--space-8); color: var(--text-secondary); font-size: 12px; }
.migration-blockers { padding: var(--space-12); border: 1px solid var(--danger); border-radius: var(--radius-control); margin-bottom: var(--space-12); font-size: 12px; }
.migration-blockers ul { margin: var(--space-8) 0 0; padding-inline-start: 18px; }
.migration-ok { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); margin-bottom: var(--space-12); font-size: 12px; }
.migration-modes { display: grid; gap: var(--space-4); margin-bottom: var(--space-12); }
.migration-modes h4, .migration-preview-grid h4, .migration-cleanup h4 { margin: 0 0 var(--space-4); font-size: 13px; }
.migration-preview-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-12); margin-bottom: var(--space-8); }
.migration-preview-grid p { margin: 2px 0; }
.phase-timeline { display: flex; flex-wrap: wrap; gap: var(--space-8); margin: var(--space-12) 0; }
.phase-step { padding: 2px 8px; border: 1px solid var(--border-muted); border-radius: var(--radius-pill, 999px); color: var(--text-secondary); font-size: 12px; }
.phase-step.done { color: var(--action-primary); border-color: var(--action-primary); }
.phase-step.active { color: var(--action-contrast); background: var(--action-primary); border-color: var(--action-primary); }
.migration-detail { overflow-wrap: anywhere; }
.migration-error { color: var(--danger); }
.migration-history-row { margin-bottom: var(--space-4); }
.migration-history-main { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); width: 100%; padding: var(--space-8); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: transparent; color: var(--text-primary); cursor: pointer; text-align: left; font-size: 12px; }
.migration-cleanup { margin-top: var(--space-12); padding: var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); }
.migration-resource-list { margin: var(--space-8) 0; padding: 0; list-style: none; display: grid; gap: var(--space-4); font-size: 12px; }
@media (max-width: 640px) { .migration-target-grid, .migration-preview-grid { grid-template-columns: 1fr; } }
</style>
