<template>
  <BaseModal teleport open size="large" dialog-class="migration-modal" title="迁移应用" :show-close="!busy" :close-on-overlay="!busy" :close-on-escape="!busy" @close="closeDialog">
    <EmptyState v-if="loading" variant="loading" message="正在读取迁移配置..." />
    <template v-else-if="options">
      <ol class="migration-steps" aria-label="迁移步骤">
        <li v-for="item in steps" :key="item.id" class="migration-step" :class="{ active: step === item.id, done: step > item.id }">
          <span class="step-index"><Check v-if="step > item.id" :size="12" /><template v-else>{{ item.id }}</template></span>
          <span>{{ item.label }}</span>
        </li>
      </ol>

      <p v-if="actionError" class="migration-error" role="alert">{{ actionError }}</p>

      <section v-if="step === 1" class="migration-section">
        <h3 class="section-title">选择目标项目与环境</h3>
        <p class="section-hint">迁移会在目标环境的独立命名空间中重建运行资源；应用 ID、发布历史、上线模板、数据库绑定和自动发布回调保持不变。</p>
        <div class="flow-grid">
          <div class="flow-card">
            <span class="flow-label">当前运行</span>
            <strong>{{ source.project_name || '当前项目' }} / {{ source.environment_name || '当前环境' }}</strong>
            <span class="flow-sub">命名空间 {{ source.namespace || '-' }} · 集群 #{{ source.cluster_id || '-' }}</span>
            <span v-if="options.release" class="flow-sub">当前版本 {{ options.release.version || `#${options.release.sequence}` }}</span>
            <span v-else class="inline-warning">应用暂无可迁移的成功发布</span>
          </div>
          <ArrowRight class="flow-arrow" :size="18" aria-hidden="true" />
          <div class="flow-card flow-card-target">
            <span class="flow-label">迁往</span>
            <label class="field">
              <span class="field-label">目标项目</span>
              <SelectMenu :model-value="targetProjectID" :options="projectOptions" aria-label="目标项目" :disabled="busy" @update:model-value="selectProject" />
            </label>
            <label class="field">
              <span class="field-label">目标环境</span>
              <SelectMenu :model-value="targetEnvironmentID" :options="environmentOptions" aria-label="目标环境" :disabled="busy || !targetProjectID" @update:model-value="selectEnvironment" />
            </label>
            <span v-if="targetEnvironment" class="flow-sub">命名空间 {{ targetEnvironment.namespace }} · 集群 #{{ targetEnvironment.cluster_id }}</span>
            <span v-else class="flow-sub">{{ targetProjectID ? '请选择与当前环境同集群的目标环境' : '当前用户暂无可迁移的目标项目' }}</span>
          </div>
        </div>
        <div class="section-actions">
          <button class="btn btn-primary" type="button" :disabled="busy || !targetEnvironmentID" @click="runPreflight">{{ busy ? '检查中...' : '检查并预览' }}</button>
        </div>
      </section>

      <section v-if="step === 2 && preflight" class="migration-section">
        <div class="flow-summary">
          <span class="flow-label">迁移路径</span>
          <span>{{ sourceText }}</span>
          <ArrowRight :size="14" aria-hidden="true" />
          <strong>{{ preflightTargetText }}</strong>
        </div>
        <div v-if="preflight.blockers.length" class="blocker-card">
          <strong>预检未通过，暂时不能迁移</strong>
          <ul>
            <li v-for="(item, index) in preflight.blockers" :key="`${item.code}-${index}`">{{ item.message }}</li>
          </ul>
        </div>
        <template v-else>
          <div class="preflight-grid">
            <div class="preflight-card">
              <h4>迁移方式</h4>
              <div class="mode-grid">
                <button v-for="mode in modeOptions" :key="mode.id" type="button" class="mode-card" :class="{ selected: selectedMode === mode.id }" :disabled="!mode.eligible || busy" @click="selectMode(mode.id)">
                  <span class="mode-check" aria-hidden="true"><Check v-if="selectedMode === mode.id" :size="12" /></span>
                  <span class="mode-body">
                    <strong>{{ mode.label }}</strong>
                    <span>{{ mode.description }}</span>
                    <em v-if="!mode.eligible">{{ mode.reason }}</em>
                  </span>
                </button>
              </div>
            </div>
            <div class="preflight-card">
              <h4>预检摘要</h4>
              <dl class="summary-list">
                <div><dt>部署版本</dt><dd>{{ preflight.version || `#${preflight.release_id}` }}</dd></div>
                <div><dt>目标集群</dt><dd>#{{ preflight.target.cluster_id }}</dd></div>
                <div><dt>目标命名空间</dt><dd>{{ preflight.target.namespace }}</dd></div>
                <div><dt>域名归属</dt><dd>{{ preflight.domains?.length ? preflight.domains.join('、') : '不变更托管域名归属' }}</dd></div>
              </dl>
            </div>
            <div class="preflight-card">
              <h4>需要准备 / 复制的资源</h4>
              <div v-if="hasCopyResources" class="resource-groups">
                <div v-if="preflight.config_maps?.length" class="resource-row">
                  <span class="resource-label">ConfigMap</span>
                  <span class="chip-list"><span v-for="name in preflight.config_maps" :key="name" class="chip">{{ name }}</span></span>
                </div>
                <div v-if="preflight.secrets?.length" class="resource-row">
                  <span class="resource-label">Secret</span>
                  <span class="chip-list"><span v-for="name in preflight.secrets" :key="name" class="chip">{{ name }}</span></span>
                </div>
                <div v-if="preflight.claims?.length" class="resource-row">
                  <span class="resource-label">本地卷</span>
                  <span class="chip-list"><span v-for="name in preflight.claims" :key="name" class="chip">{{ name }}</span></span>
                </div>
                <div v-if="preflight.routes?.length" class="resource-row">
                  <span class="resource-label">入口路由</span>
                  <span class="chip-list"><span v-for="name in preflight.routes" :key="name" class="chip">{{ name }}</span></span>
                </div>
              </div>
              <p v-else class="section-hint">无需复制额外的 ConfigMap、Secret 或本地卷；目标工作负载、Service 与证书会按需准备。</p>
              <p v-if="preflight.manual_validation" class="inline-warning">应用未配置就绪探针，切流前需要在目标实例中人工验证。</p>
            </div>
            <div class="preflight-card">
              <h4>保持不变</h4>
              <div class="chip-list">
                <span v-for="item in preflight.preserved" :key="item" class="chip chip-preserved">{{ item }}</span>
              </div>
              <p v-for="(note, index) in preflight.manual_notes || []" :key="index" class="section-hint">{{ note }}</p>
            </div>
          </div>
        </template>
        <div class="section-actions">
          <button class="btn" type="button" :disabled="busy" @click="preflight = null">上一步</button>
          <button v-if="!preflight.blockers.length" class="btn btn-primary" type="button" :disabled="busy || !selectedMode || !modeEligible(selectedMode)" @click="createMigration">{{ busy ? '创建中...' : '确认并开始迁移' }}</button>
        </div>
      </section>

      <section v-if="step === 3 && current" class="migration-section">
        <div class="phase-panel">
          <div class="phase-head">
            <div>
              <span class="phase-kicker">{{ modeLabel(current.mode) }} · 版本 {{ current.version || `#${current.release_id}` }}</span>
              <h3 class="phase-title">{{ phaseHeadline }}</h3>
            </div>
            <span class="badge" :class="current.running ? 'badge-deploying' : phaseBadgeClass">{{ phaseStatusLabel }}</span>
          </div>
          <p class="phase-desc">{{ phaseDescription }}</p>
          <div class="phase-route">
            <span>{{ current.source_namespace }}</span>
            <ArrowRight :size="14" aria-hidden="true" />
            <span>{{ current.target_namespace }}</span>
          </div>
          <p v-if="current.detail && !current.running" class="phase-error">最近错误：{{ current.detail }}</p>
        </div>

        <ol class="timeline" aria-label="迁移阶段">
          <li v-for="stage in timelineStages" :key="stage.id" class="timeline-item" :class="stage.state">
            <span class="timeline-dot"><Check v-if="stage.state === 'done'" :size="12" /></span>
            <div class="timeline-body">
              <strong>{{ stage.title }}</strong>
              <span>{{ stage.description }}</span>
            </div>
          </li>
        </ol>

        <div v-if="current.running" class="running-box" role="status">
          <LoaderCircle :size="16" class="is-spinning" aria-hidden="true" />
          <div>
            <strong>正在自动执行：{{ phaseLabel(current.phase) }}</strong>
            <span>任务在后台继续执行，关闭弹窗后可稍后回来查看进度和日志。</span>
          </div>
        </div>
        <template v-else-if="current.status === 'active'">
          <div v-if="current.phase === 'routed'" class="adopt-box">
            <strong>请先验证目标环境实际访问</strong>
            <p>确认目标入口已经承载流量、版本和业务读写正常后，再接管应用。接管后应用归属、后续发布和自动发布回调都会切换到目标项目与环境。</p>
            <label class="check-row">
              <input v-model="adoptConfirmed" type="checkbox" :disabled="busy" />已验证目标入口和实际访问，确认接管
            </label>
            <div class="section-actions">
              <button class="btn btn-primary" type="button" :disabled="busy || !adoptConfirmed" @click="runAction('adopt')">{{ busy ? '接管中...' : '确认接管' }}</button>
            </div>
          </div>
          <div v-else-if="primaryAction" class="action-card">
            <div>
              <strong>{{ primaryAction.label }}</strong>
              <p>{{ primaryAction.hint }}</p>
            </div>
            <button class="btn btn-primary" type="button" :disabled="busy" @click="runAction(primaryAction.action)">{{ busy ? '执行中...' : primaryAction.label }}</button>
          </div>
          <div v-else-if="startingWaiting" class="waiting-box" role="status">
            <LoaderCircle :size="16" class="is-spinning" aria-hidden="true" />
            <div>
              <strong>正在等待目标实例就绪</strong>
              <span>系统会自动检查目标 Pod、Service 端点和镜像状态，就绪后再继续切换入口。</span>
            </div>
          </div>
          <div v-if="secondaryActions.length" class="secondary-actions">
            <div v-for="item in secondaryActions" :key="item.action" class="secondary-action">
              <div>
                <strong>{{ item.label }}</strong>
                <span>{{ item.hint }}</span>
              </div>
              <button class="btn btn-sm" :class="{ 'btn-danger': item.danger }" type="button" :disabled="busy" @click="runAction(item.action)">{{ item.label }}</button>
            </div>
          </div>
        </template>
      </section>

      <section v-if="step === 4 && current" class="migration-section">
        <div class="result-card" :class="current.status === 'completed' ? 'success' : 'neutral'">
          <span class="result-icon"><Check v-if="current.status === 'completed'" :size="18" /><X v-else :size="18" /></span>
          <div>
            <h3>{{ current.status === 'completed' ? '迁移已完成' : '迁移已取消' }}</h3>
            <p v-if="current.status === 'completed'">应用已迁移到 {{ targetDisplayText(current) }}，后续发布和自动发布回调将使用目标环境。</p>
            <p v-else>源实例保持运行，目标命名空间中本次迁移创建的资源已清理。</p>
            <div class="result-meta">
              <span>方式：{{ modeLabel(current.mode) }}</span>
              <span v-if="current.version">版本：{{ current.version }}</span>
              <span>开始：{{ formatDateTime(current.started_at) }}</span>
              <span v-if="current.completed_at">完成：{{ formatDateTime(current.completed_at) }}</span>
            </div>
          </div>
        </div>
      </section>

      <section v-if="step >= 3 && current" class="log-panel">
        <div class="panel-head">
          <h4>执行日志</h4>
          <span>{{ current.logs?.length || 0 }} 条</span>
        </div>
        <div v-if="current.logs?.length" ref="logList" class="log-list">
          <div v-for="entry in current.logs" :key="entry.id" class="log-item" :class="entry.level">
            <time>{{ formatClockTime(entry.created_at) }}</time>
            <span>{{ entry.message }}</span>
          </div>
        </div>
        <p v-else class="section-hint">暂无日志</p>
      </section>

      <section v-if="cleanupTarget && cleanupTarget.status === 'completed'" class="cleanup-panel">
        <div class="panel-head">
          <h4>旧资源清理 · 迁移 #{{ cleanupTarget.id }}</h4>
          <span v-if="cleanupTarget.cleanup_status === 'completed'" class="badge badge-online">旧资源已清理</span>
        </div>
        <p class="section-hint">只清理本次迁移记录的源命名空间遗留资源；不会删除命名空间，仍被其他工作负载或入口使用的共享资源会自动跳过。</p>
        <div class="section-actions">
          <button class="btn btn-sm" type="button" :disabled="busy" @click="loadCleanupPreview(cleanupTarget)">{{ cleanupPreview ? '刷新旧资源清单' : '预览旧资源清单' }}</button>
        </div>
        <template v-if="cleanupPreview">
          <p class="section-hint">可清理 {{ cleanupPreview.deletable }} 项，跳过 {{ cleanupPreview.skipped }} 项。</p>
          <ul class="resource-list">
            <li v-for="(item, index) in cleanupPreview.items" :key="`${item.kind}-${item.name}-${index}`">
              <span class="badge" :class="cleanupBadgeClass(item.action)">{{ cleanupActionLabel(item.action) }}</span>
              <span class="resource-name">{{ item.kind }} / {{ item.name }}</span>
              <span v-if="item.reason" class="section-hint">{{ item.reason }}</span>
            </li>
          </ul>
          <template v-if="cleanupPreview.deletable > 0 && cleanupTarget.cleanup_status !== 'completed'">
            <p class="inline-warning">清理不可逆；清理后如需迁回原环境，需要重新执行一次迁移。</p>
            <label class="check-row">
              <input v-model="cleanupConfirmed" type="checkbox" :disabled="busy" />确认清理上列标记为“可清理”的旧资源
            </label>
            <div class="section-actions">
              <button class="btn btn-danger" type="button" :disabled="busy || !cleanupConfirmed" @click="confirmCleanup">{{ busy ? '清理中...' : '清理旧资源' }}</button>
            </div>
          </template>
        </template>
      </section>

      <section v-if="historyItems.length" class="history-panel">
        <button type="button" class="history-toggle" :aria-expanded="historyOpen" @click="historyOpen = !historyOpen">
          <span>迁移历史（{{ historyItems.length }}）</span>
          <span>{{ historyOpen ? '收起' : '展开' }}</span>
        </button>
        <div v-if="historyOpen" class="history-list">
          <button v-for="item in historyItems" :key="item.id" type="button" class="history-row" :class="{ selected: cleanupTarget?.id === item.id || current?.id === item.id }" @click="selectHistory(item)">
            <span class="badge" :class="statusBadgeClass(item.status)">{{ statusLabel(item.status) }}</span>
            <span class="history-main">#{{ item.id }} · {{ item.version || `Release #${item.release_id}` }}</span>
            <span class="history-route">{{ item.source_namespace }} → {{ item.target_namespace }}</span>
            <span v-if="item.cleanup_status === 'completed'" class="section-hint">旧资源已清理</span>
          </button>
        </div>
      </section>
    </template>
    <template #actions>
      <button v-if="step >= 3 && current?.status === 'active'" class="btn" type="button" :disabled="busy" @click="refreshCurrent">刷新状态</button>
      <button class="btn" type="button" :disabled="busy" @click="closeDialog">{{ step === 4 && current?.status === 'completed' ? '完成并返回应用' : '关闭' }}</button>
    </template>
  </BaseModal>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowRight, Check, LoaderCircle, X } from 'lucide-vue-next'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import { formatClockTime, formatDateTime } from '../../utils/formatters.js'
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
const cleanupTarget = ref(null)
const cleanupPreview = ref(null)
const cleanupConfirmed = ref(false)
const adoptedResult = ref(null)
const historyOpen = ref(false)
const logList = ref(null)
let pollTimer
let closed = false

const steps = [
  { id: 1, label: '选择目标' },
  { id: 2, label: '预检确认' },
  { id: 3, label: '执行迁移' },
  { id: 4, label: '迁移结果' },
]
const step = computed(() => {
  if (!current.value) return preflight.value ? 2 : 1
  return current.value.status === 'completed' || current.value.status === 'canceled' ? 4 : 3
})
const source = computed(() => options.value?.source || {})
const sourceText = computed(() => [source.value.project_name, source.value.environment_name, source.value.namespace].filter(Boolean).join(' / '))
const projectOptions = computed(() => (options.value?.projects || []).map(project => ({ value: project.id, label: project.name, description: `${project.environments.length} 个可用环境` })))
const selectedProject = computed(() => (options.value?.projects || []).find(project => project.id === Number(targetProjectID.value)) || null)
const environmentOptions = computed(() => (selectedProject.value?.environments || []).map(environment => ({
  value: environment.id, label: environment.name, description: `命名空间 ${environment.namespace} · 集群 #${environment.cluster_id}`,
})))
const targetEnvironment = computed(() => selectedProject.value?.environments?.find(environment => environment.id === Number(targetEnvironmentID.value)) || null)
const preflightTargetText = computed(() => {
  const target = preflight.value?.target
  if (!target) return ''
  return [target.project_name, target.environment_name, target.namespace].filter(Boolean).join(' / ')
})
const hasCopyResources = computed(() => ['config_maps', 'secrets', 'claims', 'routes'].some(key => (preflight.value?.[key] || []).length > 0))
const modeOptions = computed(() => [
  {
    id: 'maintenance', label: '维护窗口（推荐）', description: '先预配目标资源，再短暂停止源实例、启动并校验目标实例，最后切换入口。',
    eligible: modeEligible('maintenance'), reason: modeReason('maintenance'),
  },
  {
    id: 'parallel', label: '并行验证', description: '源实例继续服务，同时在目标启动副本；验证通过后切流。需确认数据库、会话和后台任务可并行。',
    eligible: modeEligible('parallel'), reason: modeReason('parallel'),
  },
])

const currentLogs = computed(() => current.value?.logs || [])
const isRunning = computed(() => Boolean(current.value?.running))
const targetingCurrent = computed(() => current.value?.status === 'active')
const startingWaiting = computed(() => targetingCurrent.value && !isRunning.value && current.value.phase === 'starting' && !current.value.target_ready && !current.value.detail)
const primaryAction = computed(() => {
  const task = current.value
  if (!task || task.status !== 'active' || task.running) return null
  switch (task.phase) {
    case 'preparing':
      return { action: 'prepare', label: '重新预配目标环境', hint: '上次预配未完成。可以重试，或取消迁移并清理目标资源。' }
    case 'prepared':
      return {
        action: 'start',
        label: task.mode === 'parallel' ? '启动目标副本' : '停止源实例并启动目标',
        hint: task.mode === 'parallel' ? '源实例继续服务；将在目标命名空间启动并校验副本。' : '将短暂停止源实例，随后在目标命名空间启动并校验目标实例。',
      }
    case 'stopping':
      return { action: 'start', label: '继续启动目标', hint: '继续执行停止源实例、启动目标实例与校验。' }
    case 'starting':
      if (task.target_ready) return { action: 'switch', label: '切换入口到目标环境', hint: '目标实例已就绪；切换前会再次校验端点、镜像与证书。' }
      if (task.detail) return { action: 'start', label: '重试启动目标实例', hint: '上次启动未完成，可以重试启动，或恢复源实例。' }
      return null
    case 'switching':
      return { action: 'switch', label: '继续切换入口', hint: '入口切换尚未完成，可以重试。' }
    case 'restoring':
      return { action: 'restore', label: '继续恢复源实例', hint: '恢复源实例尚未完成，可以重试。' }
    case 'canceling':
      return { action: 'cancel', label: '继续取消并清理目标', hint: '清理目标命名空间中的迁移资源尚未完成，可以重试。' }
    default:
      return null
  }
})
const secondaryActions = computed(() => {
  const task = current.value
  if (!task || task.status !== 'active' || task.running || task.phase === 'routed') return []
  const actions = task.actions || []
  const result = []
  if (actions.includes('cancel') && primaryAction.value?.action !== 'cancel') {
    result.push({ action: 'cancel', label: '取消迁移', hint: '仅清理本次在目标命名空间创建的资源，源实例不受影响。', danger: true })
  }
  if (actions.includes('restore') && primaryAction.value?.action !== 'restore') {
    const hint = task.phase === 'starting'
      ? '停止目标实例并恢复源实例。若目标实例已经写入数据，请先确认数据影响。'
      : '停止当前切换流程并恢复源实例。'
    result.push({ action: 'restore', label: '恢复源实例', hint, danger: false })
  }
  return result
})
const phaseOrder = ['preparing', 'prepared', 'stopping', 'starting', 'switching', 'routed']
const timelineStages = computed(() => {
  const task = current.value
  if (!task) return []
  const phase = task.phase
  const completed = task.status === 'completed'
  const startDescription = task.mode === 'parallel'
    ? '源实例继续服务，同时在目标命名空间启动并校验副本'
    : '短暂停止源实例，在目标命名空间启动并校验目标实例'
  const state = id => {
    if (completed) return 'done'
    if (phase === 'preparing') return id === 'prepare' ? 'active' : 'pending'
    if (phase === 'prepared') return id === 'prepare' ? 'done' : 'pending'
    if (phase === 'stopping' || phase === 'starting') {
      if (id === 'prepare') return 'done'
      return id === 'start' ? 'active' : 'pending'
    }
    if (phase === 'switching') return id === 'switch' ? 'active' : id === 'prepare' || id === 'start' ? 'done' : 'pending'
    if (phase === 'routed') return id === 'adopt' ? 'active' : id === 'prepare' || id === 'start' || id === 'switch' ? 'done' : 'pending'
    if (phase === 'restoring' || phase === 'canceling') return id === 'prepare' ? 'done' : id === 'start' ? 'active' : 'pending'
    return 'pending'
  }
  return [
    { id: 'prepare', title: '预配目标环境', description: '复制 ConfigMap、Secret 与证书，并创建 0 副本目标工作负载和 Service', state: state('prepare') },
    { id: 'start', title: task.mode === 'parallel' ? '并行启动目标实例' : '停止源并启动目标实例', description: startDescription, state: state('start') },
    { id: 'switch', title: '切换入口', description: '目标就绪后，把受管 Ingress 和路由切到目标环境', state: state('switch') },
    { id: 'adopt', title: '确认接管', description: '显式确认后原子更新应用归属，并将源实例缩为 0', state: state('adopt') },
  ]
})
const phaseHeadline = computed(() => {
  const task = current.value
  if (!task) return ''
  if (task.running) return `正在${phaseActionLabel(task.phase)}...`
  if (task.phase === 'starting' && task.target_ready) return '目标实例已就绪'
  if (task.phase === 'starting' && !task.target_ready && !task.detail) return '等待目标实例就绪'
  if (task.detail) return `${phaseActionLabel(task.phase)}未完成`
  return phaseLabel(task.phase)
})
const phaseDescription = computed(() => {
  const task = current.value
  if (!task) return ''
  const descriptions = {
    preparing: '复制配置、密钥和证书，并创建 0 副本的目标工作负载与 Service，源实例继续服务。',
    prepared: '目标静态资源已预配。确认后开始停止源实例并启动目标实例。',
    stopping: '正在停止源实例；源入口尚未切换。',
    starting: task.mode === 'parallel'
      ? '源实例继续服务，同时启动目标副本并校验 Pod、Service 端点、镜像和证书。'
      : '正在目标命名空间启动并校验目标实例；源实例保持停止。',
    switching: '正在将受管入口从源命名空间切换到目标命名空间。',
    routed: '入口已切换到目标环境。请先验证实际访问，再确认接管应用。',
    restoring: '正在停止目标实例并恢复源实例。',
    canceling: '正在清理目标命名空间中本次迁移创建的资源。',
  }
  if (task.phase === 'starting' && task.target_ready) return '目标 Pod、Service 端点和镜像已校验通过，可以切换入口。'
  if (task.phase === 'starting' && !task.target_ready && !task.detail && !task.running) return '目标工作负载已开始启动，系统会自动检查就绪状态。'
  return descriptions[task.phase] || ''
})
const phaseStatusLabel = computed(() => {
  const task = current.value
  if (!task) return ''
  if (task.running) return '执行中'
  if (task.detail) return '需处理'
  if (task.phase === 'routed') return '等待确认'
  if (task.phase === 'starting' && !task.target_ready) return '等待就绪'
  if (task.phase === 'prepared') return '等待开始'
  return '进行中'
})
const phaseBadgeClass = computed(() => {
  const task = current.value
  if (!task) return 'badge-offline'
  if (task.detail) return 'badge-danger'
  if (task.phase === 'routed') return 'badge-deploying'
  return 'badge-deploying'
})
const historyItems = computed(() => (options.value?.migrations || []).filter(item => item.id !== current.value?.id))

onMounted(async () => {
  await loadOptions()
})
onBeforeUnmount(() => {
  closed = true
  clearTimeout(pollTimer)
})
watch([() => current.value?.logs?.length, step], async () => {
  await nextTick()
  if (logList.value) logList.value.scrollTop = logList.value.scrollHeight
})

async function loadOptions() {
  try {
    options.value = await getApplicationMigrationOptions(props.applicationId)
    if (options.value.active_migration) {
      current.value = options.value.active_migration
      if (current.value.status === 'active' && current.value.actions?.includes('adopt')) {
        // waiting for confirmation
      }
      if (current.value.status === 'active') schedulePoll()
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
function selectMode(mode) {
  if (modeEligible(mode)) selectedMode.value = mode
}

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
    cleanupTarget.value = null
    cleanupPreview.value = null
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
  if (action === 'restore' && !silent && !window.confirm('确认恢复源实例并停止目标实例？若目标已写入数据，请先确认数据影响。')) return
  busy.value = true
  actionError.value = ''
  try {
    const id = current.value.id
    if (action === 'adopt') {
      const result = await adoptApplicationMigration(props.applicationId, id, { confirmed: true, revision: current.value.revision })
      clearTimeout(pollTimer)
      current.value = result.migration
      adoptedResult.value = { project_id: result.project_id, environment_id: result.environment_id, migration_id: id }
      cleanupTarget.value = result.migration
      cleanupPreview.value = null
      cleanupConfirmed.value = false
      return
    }
    let result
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
  if (!current.value?.id) return
  try {
    const updated = await getApplicationMigration(props.applicationId, current.value.id)
    if (closed) return
    current.value = updated
    if (updated.status === 'active') schedulePoll()
    else if (updated.status === 'canceled') await refreshHistory()
  } catch { /* keep the last known state */ }
}

async function refreshHistory() {
  try {
    const result = await getApplicationMigrationOptions(props.applicationId)
    if (closed) return
    options.value = result
    if (cleanupTarget.value) cleanupTarget.value = historyItems.value.find(item => item.id === cleanupTarget.value.id) || (current.value?.id === cleanupTarget.value.id ? current.value : null)
  } catch { /* keep the last known state */ }
}

function schedulePoll() {
  clearTimeout(pollTimer)
  if (closed || !current.value || current.value.status !== 'active') return
  pollTimer = setTimeout(async () => {
    await refreshCurrent()
    if (!closed && current.value?.status === 'active') schedulePoll()
  }, 3000)
}

function closeDialog() {
  if (adoptedResult.value) emit('adopted', adoptedResult.value)
  else emit('close')
}

function phaseLabel(phase) {
  return ({ preparing: '预配目标环境', prepared: '目标环境已预配', stopping: '停止源实例', starting: '启动目标实例', switching: '切换入口', routed: '入口已切换，等待接管', restoring: '恢复源实例', canceling: '取消并清理目标' })[phase] || phase
}
function phaseActionLabel(phase) {
  return ({ preparing: '预配目标环境', prepared: '准备开始迁移', stopping: '停止源实例', starting: '启动目标实例', switching: '切换入口', routed: '等待确认接管', restoring: '恢复源实例', canceling: '清理目标资源' })[phase] || phase
}
function modeLabel(mode) { return mode === 'parallel' ? '并行验证' : '维护窗口' }
function statusLabel(status) { return ({ active: '进行中', completed: '已接管', canceled: '已取消', failed: '失败' })[status] || status }
function statusBadgeClass(status) { return status === 'completed' ? 'badge-online' : status === 'active' ? 'badge-deploying' : 'badge-offline' }
function cleanupActionLabel(action) { return ({ delete: '可清理', deleted: '已清理', skip: '跳过', failed: '失败' })[action] || action }
function cleanupBadgeClass(action) { return action === 'delete' || action === 'deleted' ? 'badge-online' : action === 'failed' ? 'badge-danger' : 'badge-offline' }
function targetDisplayText(task) {
  const target = task.preflight?.target
  if (target?.project_name || target?.environment_name) return [target.project_name, target.environment_name, target.namespace].filter(Boolean).join(' / ')
  return task.target_namespace
}

async function selectHistory(item) {
  cleanupTarget.value = null
  cleanupPreview.value = null
  cleanupConfirmed.value = false
  if (item.status === 'active') {
    current.value = item
    if (!item.running) schedulePoll()
    return
  }
  if (item.status === 'completed') cleanupTarget.value = item
  else if (item.status === 'canceled') current.value = item
}
async function loadCleanupPreview(item) {
  if (busy.value || !item) return
  busy.value = true
  actionError.value = ''
  try {
    cleanupTarget.value = item
    cleanupPreview.value = await previewApplicationMigrationCleanup(props.applicationId, item.id)
    cleanupConfirmed.value = false
  } catch (error) {
    actionError.value = error.message || '读取旧资源清单失败'
  } finally {
    busy.value = false
  }
}
async function confirmCleanup() {
  if (!cleanupTarget.value || busy.value || !cleanupConfirmed.value) return
  busy.value = true
  actionError.value = ''
  try {
    const result = await cleanupApplicationMigration(props.applicationId, cleanupTarget.value.id, { confirmed: true, revision: cleanupTarget.value.revision })
    const items = result.items || []
    cleanupPreview.value = { items, deletable: items.filter(item => item.action === 'deleted').length, skipped: items.filter(item => item.action !== 'deleted').length }
    cleanupConfirmed.value = false
    if (result.migration) {
      cleanupTarget.value = result.migration
      if (current.value?.id === result.migration.id) current.value = result.migration
    }
    await refreshHistory()
  } catch (error) {
    actionError.value = error.message || '清理旧资源失败'
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.migration-modal { width: min(760px, 100%); }
.migration-steps { display: flex; gap: var(--space-8); margin: 0 0 var(--space-16); padding: 0 0 var(--space-12); border-bottom: 1px solid var(--border-muted); list-style: none; }
.migration-step { display: flex; flex: 1; align-items: center; gap: var(--space-8); min-width: 0; color: var(--text-muted); font-size: 12px; }
.migration-step.done { color: var(--success); }
.migration-step.active { color: var(--action-primary); font-weight: 700; }
.step-index { display: inline-grid; width: 20px; height: 20px; flex: 0 0 20px; place-items: center; border: 1px solid currentColor; border-radius: 50%; font-size: 11px; }
.migration-section { display: grid; gap: var(--space-12); }
.section-title { margin: 0; color: var(--text-primary); font-size: 15px; }
.section-hint { margin: 0; color: var(--text-secondary); font-size: 12px; line-height: 1.6; }
.migration-error { margin: 0 0 var(--space-12); padding: var(--space-8) var(--space-12); border: 1px solid var(--danger); border-radius: var(--radius-control); color: var(--danger); font-size: 12px; }
.flow-grid { display: grid; grid-template-columns: minmax(0, 1fr) auto minmax(0, 1.2fr); align-items: stretch; gap: var(--space-12); }
.flow-card { display: grid; align-content: start; gap: var(--space-4); padding: var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); color: var(--text-primary); font-size: 12px; }
.flow-card strong { overflow-wrap: anywhere; font-size: 13px; }
.flow-label { color: var(--text-muted); font-size: 11px; }
.flow-sub { color: var(--text-secondary); font-size: 11px; overflow-wrap: anywhere; }
.flow-warning { color: var(--danger); font-size: 11px; }
.flow-arrow { align-self: center; color: var(--text-muted); }
.flow-card-target { gap: var(--space-8); }
.field { display: grid; gap: 4px; }
.field-label { color: var(--text-secondary); font-size: 11px; font-weight: 700; }
.flow-summary { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); padding: var(--space-8) var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); color: var(--text-secondary); font-size: 12px; }
.flow-summary strong { color: var(--text-primary); overflow-wrap: anywhere; }
.section-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; align-items: center; gap: var(--space-8); margin-top: var(--space-4); }
.blocker-card { padding: var(--space-12); border: 1px solid var(--danger); border-radius: var(--radius-control); background: var(--danger-surface); color: var(--text-primary); font-size: 12px; }
.blocker-card strong { color: var(--danger); }
.blocker-card ul { margin: var(--space-8) 0 0; padding-inline-start: 18px; }
.preflight-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); grid-auto-rows: 1fr; align-items: stretch; gap: var(--space-12); }
.preflight-card { display: grid; align-content: start; gap: var(--space-8); min-width: 0; padding: var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); }
.preflight-card h4, .panel-head h4 { margin: 0; color: var(--text-primary); font-size: 13px; }
.mode-grid { display: grid; gap: var(--space-8); }
.mode-card { display: flex; gap: var(--space-8); width: 100%; padding: var(--space-8); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-raised); color: var(--text-primary); text-align: left; cursor: pointer; }
.mode-card.selected { border-color: var(--action-primary); background: var(--surface-hover); }
.mode-card:disabled { cursor: not-allowed; opacity: .55; }
.mode-check { display: inline-grid; width: 16px; height: 16px; flex: 0 0 16px; margin-top: 2px; place-items: center; border: 1px solid var(--action-primary); border-radius: 50%; color: var(--action-contrast); background: var(--action-primary); }
.mode-card:not(.selected) .mode-check { background: transparent; border-color: var(--border-muted); }
.mode-body { display: grid; gap: 3px; min-width: 0; font-size: 12px; }
.mode-body span { color: var(--text-secondary); line-height: 1.5; }
.mode-body em { color: var(--text-muted); font-size: 11px; font-style: normal; line-height: 1.5; }
.summary-list { display: grid; gap: var(--space-4); margin: 0; font-size: 12px; }
.summary-list div { display: grid; grid-template-columns: 84px minmax(0, 1fr); gap: var(--space-8); }
.summary-list dt { color: var(--text-muted); }
.summary-list dd { margin: 0; color: var(--text-primary); overflow-wrap: anywhere; }
.resource-groups { display: grid; gap: var(--space-8); }
.resource-row { display: grid; grid-template-columns: 72px minmax(0, 1fr); align-items: start; gap: var(--space-8); }
.resource-label { color: var(--text-muted); font-size: 11px; line-height: 22px; }
.chip-list { display: flex; flex-wrap: wrap; gap: var(--space-4); }
.chip { display: inline-flex; align-items: center; min-height: 22px; padding: 2px 8px; border: 1px solid var(--border-muted); border-radius: var(--radius-pill, 999px); background: var(--surface-raised); color: var(--text-secondary); font-size: 11px; overflow-wrap: anywhere; }
.chip-preserved { color: var(--text-primary); }
.inline-warning { margin: 0; padding: var(--space-8); border: 1px solid var(--warning); border-radius: var(--radius-control); background: var(--warning-surface); color: var(--warning); font-size: 12px; line-height: 1.5; }
.phase-panel { display: grid; gap: var(--space-8); padding: var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); }
.phase-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-12); }
.phase-kicker { color: var(--text-muted); font-size: 11px; }
.phase-title { margin: 2px 0 0; color: var(--text-primary); font-size: 16px; }
.phase-desc { margin: 0; color: var(--text-secondary); font-size: 12px; line-height: 1.6; }
.phase-route { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); color: var(--text-primary); font-family: var(--font-mono); font-size: 12px; }
.phase-error { margin: 0; padding: var(--space-8); border: 1px solid var(--danger); border-radius: var(--radius-control); background: var(--danger-surface); color: var(--danger); font-size: 12px; overflow-wrap: anywhere; }
.timeline { display: grid; gap: var(--space-8); margin: 0; padding: 0; list-style: none; }
.timeline-item { display: flex; gap: var(--space-12); align-items: flex-start; color: var(--text-muted); font-size: 12px; }
.timeline-dot { display: inline-grid; width: 22px; height: 22px; flex: 0 0 22px; place-items: center; border: 1px solid var(--border-muted); border-radius: 50%; background: var(--surface-raised); color: var(--text-muted); }
.timeline-body { display: grid; gap: 2px; min-width: 0; padding-top: 1px; }
.timeline-body strong { color: var(--text-secondary); font-size: 12px; }
.timeline-body span { color: var(--text-muted); font-size: 11px; line-height: 1.5; }
.timeline-item.done .timeline-dot { border-color: var(--success); background: var(--success); color: var(--action-contrast); }
.timeline-item.done .timeline-body strong { color: var(--text-primary); }
.timeline-item.active .timeline-dot { border-color: var(--action-primary); background: var(--action-primary); color: var(--action-contrast); }
.timeline-item.active .timeline-body strong { color: var(--action-primary); }
.timeline-item.active .timeline-body span { color: var(--text-secondary); }
.action-card, .adopt-box, .waiting-box, .running-box { display: flex; align-items: center; justify-content: space-between; gap: var(--space-12); padding: var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); font-size: 12px; }
.action-card strong, .adopt-box strong, .waiting-box strong, .running-box strong { display: block; color: var(--text-primary); font-size: 13px; }
.action-card p, .adopt-box p, .waiting-box span, .running-box span { margin: 2px 0 0; color: var(--text-secondary); line-height: 1.5; }
.adopt-box { display: grid; justify-content: stretch; gap: var(--space-8); }
.adopt-box .section-actions { margin-top: 0; }
.waiting-box, .running-box { justify-content: flex-start; border-color: var(--action-primary); background: var(--surface-hover); }
.waiting-box div:last-child, .running-box div:last-child { display: grid; gap: 2px; }
.secondary-actions { display: grid; gap: var(--space-8); padding-top: var(--space-4); }
.secondary-action { display: flex; align-items: center; justify-content: space-between; gap: var(--space-12); font-size: 12px; }
.secondary-action strong { display: block; color: var(--text-primary); font-weight: 600; }
.secondary-action span { color: var(--text-muted); font-size: 11px; line-height: 1.5; }
.result-card { display: flex; align-items: flex-start; gap: var(--space-12); padding: var(--space-16); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); }
.result-card.success { border-color: var(--success); background: var(--success-surface); }
.result-icon { display: inline-grid; width: 32px; height: 32px; flex: 0 0 32px; place-items: center; border-radius: 50%; background: var(--success); color: var(--action-contrast); }
.result-card.neutral .result-icon { background: var(--neutral-surface); color: var(--text-secondary); }
.result-card h3 { margin: 0 0 var(--space-4); color: var(--text-primary); font-size: 16px; }
.result-card p { margin: 0 0 var(--space-8); color: var(--text-secondary); font-size: 12px; line-height: 1.6; }
.result-meta { display: flex; flex-wrap: wrap; gap: var(--space-4) var(--space-12); color: var(--text-muted); font-size: 11px; }
.log-panel, .cleanup-panel, .history-panel { display: grid; gap: var(--space-8); margin-top: var(--space-16); padding-top: var(--space-12); border-top: 1px solid var(--border-muted); }
.panel-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-8); color: var(--text-muted); font-size: 11px; }
.log-list { display: grid; gap: 4px; max-height: 168px; overflow-y: auto; padding: var(--space-8); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-raised); font-family: var(--font-mono); font-size: 11px; line-height: 1.5; }
.log-item { display: grid; grid-template-columns: 72px minmax(0, 1fr); gap: var(--space-8); color: var(--text-secondary); }
.log-item time { color: var(--text-muted); }
.log-item.error { color: var(--danger); }
.log-item.success { color: var(--success); }
.log-item span { overflow-wrap: anywhere; }
.resource-list { display: grid; gap: var(--space-4); margin: 0; padding: 0; list-style: none; font-size: 12px; }
.resource-list li { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); }
.resource-name { color: var(--text-primary); overflow-wrap: anywhere; }
.cleanup-panel .section-hint { font-size: 11px; }
.history-toggle { display: flex; align-items: center; justify-content: space-between; width: 100%; padding: var(--space-8) 0; border: 0; background: transparent; color: var(--text-secondary); font-size: 12px; font-weight: 700; cursor: pointer; }
.history-list { display: grid; gap: var(--space-4); }
.history-row { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); width: 100%; padding: var(--space-8); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: transparent; color: var(--text-secondary); font-size: 12px; text-align: left; cursor: pointer; }
.history-row:hover, .history-row.selected { background: var(--surface-subtle); }
.history-main { color: var(--text-primary); }
.history-route { color: var(--text-muted); font-family: var(--font-mono); font-size: 11px; overflow-wrap: anywhere; }
@media (max-width: 640px) {
  .migration-steps { flex-wrap: wrap; }
  .flow-grid, .preflight-grid { grid-template-columns: 1fr; }
  .preflight-grid { grid-auto-rows: auto; }
  .flow-arrow { display: none; }
  .action-card, .secondary-action { align-items: stretch; flex-direction: column; }
}
</style>
