<template>
  <BaseModal
    teleport
    :open="open"
    title="归档项目"
    :show-close="!busy"
    :close-on-overlay="!busy"
    :close-on-escape="!busy"
    @close="close"
  >
    <EmptyState v-if="loading && !preview" variant="loading" message="正在检查项目应用与数据卷..." />
    <template v-else-if="preview">
      <p class="archive-summary">
        归档后项目将移入“已归档”，并阻止发布、迁移和自动发布。项目资料、版本与发布记录会保留；后续可通过编辑基本信息恢复阶段。
      </p>
      <div v-if="preview.blockers?.length" class="archive-blockers" role="alert">
        <strong>归档前还需处理</strong>
        <ul>
          <li v-for="blocker in preview.blockers" :key="blocker">{{ blocker }}</li>
        </ul>
      </div>
      <section class="archive-section">
        <h3>应用状态</h3>
        <p v-if="!preview.applications?.length" class="form-hint">项目下暂无应用。</p>
        <ul v-else class="archive-application-list">
          <li v-for="app in preview.applications" :key="app.id">
            <div>
              <strong>{{ app.name }}</strong>
              <span>{{ app.environment_name || '未绑定环境' }} · {{ app.namespace || '未设置命名空间' }}</span>
            </div>
            <span class="badge" :class="applicationBadge(app.status)">{{ applicationStatus(app.status) }}</span>
          </li>
        </ul>
      </section>
      <section v-if="preview.persistent_volume_claims?.length" class="archive-section">
        <h3>数据卷</h3>
        <p class="form-hint">默认保留数据卷归档。仅平台托管且不会被其他应用继续使用的数据卷可在此清理；外置数据库、数据库账号及手动创建的存储不会被删除。</p>
        <div v-if="preview.warnings?.length" class="archive-warning" role="status">
          <p v-for="warning in preview.warnings" :key="warning">{{ warning }}</p>
        </div>
        <label class="check-row archive-check">
          <input v-model="cleanupData" type="checkbox" :disabled="Boolean(preview.blockers?.length) || !preview.cleanup_available" />
          同时清理以下平台托管数据卷
        </label>
        <ul v-if="cleanupData" class="archive-pvc-list">
          <li v-for="claim in preview.persistent_volume_claims" :key="`${claim.namespace}:${claim.name}`">
            <strong>{{ claim.name }}</strong>
            <span>{{ claim.namespace }} · {{ claim.storage || '容量未知' }} · {{ claim.phase || 'Pending' }}</span>
          </li>
        </ul>
        <label v-if="cleanupData" class="check-row archive-check archive-confirm">
          <input v-model="confirmCleanupData" type="checkbox" />
          我确认删除上述数据卷，删除后数据无法恢复
        </label>
      </section>
      <section v-else-if="preview.warnings?.length" class="archive-section">
        <p v-for="warning in preview.warnings" :key="warning" class="archive-warning">{{ warning }}</p>
      </section>
    </template>
    <template #actions>
      <button type="button" class="btn" :disabled="busy" @click="close">取消</button>
      <button type="button" class="btn btn-danger" :disabled="submitDisabled" @click="submit">{{ submitLabel }}</button>
    </template>
  </BaseModal>
  <ErrorNoticeModal :open="Boolean(error)" :message="error" teleport @close="error = ''" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { archiveProject, getProjectArchivePreview } from '../../api/applications.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'

const props = defineProps({
  open: Boolean,
  projectId: { type: [String, Number], required: true },
  projectName: { type: String, default: '' },
})
const emit = defineEmits(['close', 'archived'])

const preview = ref(null)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const cleanupData = ref(false)
const confirmCleanupData = ref(false)
let loadRequest = 0

const submitDisabled = computed(() => {
  if (!preview.value || loading.value || busy.value || preview.value.blockers?.length) return true
  return cleanupData.value && (!confirmCleanupData.value || !preview.value.cleanup_available)
})
const submitLabel = computed(() => {
  if (busy.value) return cleanupData.value ? '清理并归档中...' : '归档中...'
  if (preview.value?.already_archived) return '关闭'
  return cleanupData.value ? '清理数据并归档' : '确认归档'
})

function applicationStatus(status) {
  if (status === 'uninstalled') return '已卸载'
  if (status === 'active') return '待卸载'
  return '未发布'
}
function applicationBadge(status) {
  if (status === 'uninstalled') return 'badge-online'
  if (status === 'active') return 'badge-danger'
  return 'badge-offline'
}
function reset() {
  loadRequest += 1
  preview.value = null
  loading.value = false
  busy.value = false
  error.value = ''
  cleanupData.value = false
  confirmCleanupData.value = false
}
async function loadPreview() {
  const request = ++loadRequest
  loading.value = true
  error.value = ''
  preview.value = null
  cleanupData.value = false
  confirmCleanupData.value = false
  try {
    const result = await getProjectArchivePreview(props.projectId)
    if (request === loadRequest) preview.value = result
  } catch (cause) {
    if (request === loadRequest) error.value = cause.message || '读取项目归档信息失败'
  } finally {
    if (request === loadRequest) loading.value = false
  }
}
function close() {
  if (busy.value) return
  emit('close')
}
async function submit() {
  if (submitDisabled.value) return
  if (preview.value?.already_archived) { close(); return }
  busy.value = true
  error.value = ''
  try {
    const result = await archiveProject(props.projectId, {
      cleanup_data: cleanupData.value,
      confirm_cleanup_data: confirmCleanupData.value,
    })
    emit('archived', result)
    emit('close')
  } catch (cause) {
    error.value = cause.message || '归档项目失败'
  } finally {
    busy.value = false
  }
}
watch(() => [props.open, props.projectId], ([open]) => {
  if (open) void loadPreview()
  else reset()
}, { immediate: true })
watch(cleanupData, value => { if (!value) confirmCleanupData.value = false })
</script>

<style scoped>
.archive-summary { margin: 0 0 var(--space-16); color: var(--text-secondary); font-size: 13px; line-height: 1.7; }
.archive-blockers { margin-bottom: var(--space-16); padding: var(--space-12); border: 1px solid color-mix(in srgb, var(--danger) 35%, var(--border-muted)); border-radius: var(--radius-control); background: var(--danger-surface); color: var(--danger); font-size: 12px; line-height: 1.6; }
.archive-blockers ul { margin: var(--space-8) 0 0; padding-left: 18px; }
.archive-section { margin-top: var(--space-16); padding-top: var(--space-12); border-top: 1px solid var(--border-muted); }
.archive-section h3 { margin: 0 0 var(--space-8); font-size: 13px; }
.archive-application-list, .archive-pvc-list { display: grid; gap: var(--space-8); margin: var(--space-8) 0 0; padding: 0; list-style: none; }
.archive-application-list li { display: flex; align-items: center; justify-content: space-between; gap: var(--space-12); padding: var(--space-8) var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); font-size: 12px; }
.archive-application-list strong, .archive-pvc-list strong { overflow-wrap: anywhere; }
.archive-application-list span:not(.badge) { display: block; margin-top: 2px; color: var(--text-secondary); font-size: 11px; }
.archive-pvc-list li { display: grid; gap: var(--space-4); padding: var(--space-8) var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); font-size: 12px; }
.archive-pvc-list span { color: var(--text-secondary); font-size: 11px; }
.archive-check { align-items: flex-start; margin: var(--space-8) 0 0; line-height: 1.5; }
.archive-confirm { color: var(--danger); }
.archive-warning { margin: var(--space-8) 0 0; padding: var(--space-8) var(--space-12); border-radius: var(--radius-control); background: var(--warning-surface, var(--surface-subtle)); color: var(--warning, var(--text-secondary)); font-size: 12px; line-height: 1.6; }
</style>
