<template>
  <BaseModal
    teleport
    :open="open"
    :title="preview?.already_uninstalled ? '应用已卸载' : '卸载应用'"
    :show-close="!busy"
    :close-on-overlay="!busy"
    :close-on-escape="!busy"
    @close="close"
  >
    <EmptyState v-if="loading && !preview" variant="loading" message="正在读取卸载影响..." />
    <template v-else-if="preview">
      <p class="uninstall-summary">
        将停止并删除 {{ preview.application_name }} 的工作负载、Service、Ingress 及平台托管的配置。上线模板、发布记录、域名入口和数据库绑定会保留；外置数据库、数据库账号和业务数据不会被删除。
      </p>
      <div v-if="preview.blockers?.length" class="uninstall-blockers" role="alert">
        <strong>暂不能卸载</strong>
        <ul>
          <li v-for="blocker in preview.blockers" :key="blocker">{{ blocker }}</li>
        </ul>
      </div>
      <section v-if="preview.resources?.length" class="uninstall-section">
        <h3>将删除的集群资源</h3>
        <ul class="uninstall-resource-list">
          <li v-for="resource in preview.resources" :key="`${resource.kind}:${resource.namespace}:${resource.name}`">
            <span class="badge badge-offline">{{ resource.kind }}</span>
            <code>{{ resource.namespace }}/{{ resource.name }}</code>
          </li>
        </ul>
      </section>
      <section v-if="preview.persistent_volume_claims?.length" class="uninstall-section">
        <h3>数据卷</h3>
        <p class="form-hint">默认保留以下数据卷，便于以后重新部署时恢复数据。只有平台托管的数据卷会出现在清理选项中。</p>
        <label class="check-row uninstall-check">
          <input v-model="cleanupData" type="checkbox" :disabled="Boolean(preview.blockers?.length)" />
          同时删除以下数据卷（不可恢复）
        </label>
        <ul v-if="cleanupData" class="uninstall-pvc-list">
          <li v-for="claim in preview.persistent_volume_claims" :key="`${claim.namespace}:${claim.name}`">
            <strong>{{ claim.name }}</strong>
            <span>{{ claim.namespace }} · {{ claim.storage || '容量未知' }} · {{ claim.phase || 'Pending' }}</span>
          </li>
        </ul>
        <label v-if="cleanupData" class="check-row uninstall-check uninstall-confirm">
          <input v-model="confirmCleanupData" type="checkbox" />
          我确认删除上述数据卷，删除后数据无法恢复
        </label>
      </section>
      <p v-else-if="preview.already_uninstalled && !preview.resources?.length" class="form-hint">应用已卸载，当前没有需要清理的集群资源。</p>
      <section v-else-if="!preview.blockers?.length" class="uninstall-section">
        <p class="form-hint">当前没有需要删除的集群资源，卸载后应用会标记为已卸载。</p>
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
import { getApplicationUninstallPreview, uninstallApplication } from '../../api/applications.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'

const props = defineProps({
  open: Boolean,
  applicationId: { type: [String, Number], required: true },
})
const emit = defineEmits(['close', 'uninstalled'])

const preview = ref(null)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const cleanupData = ref(false)
const confirmCleanupData = ref(false)
let loadRequest = 0

const hasCleanupConfirmation = computed(() => !cleanupData.value || confirmCleanupData.value)
const needsRequest = computed(() => Boolean(preview.value && (!preview.value.already_uninstalled || cleanupData.value || preview.value.resources?.length)))
const submitDisabled = computed(() => {
  if (!preview.value || loading.value || busy.value || preview.value.blockers?.length) return true
  return needsRequest.value && !hasCleanupConfirmation.value
})
const submitLabel = computed(() => {
  if (busy.value) return cleanupData.value ? '清理中...' : '卸载中...'
  if (cleanupData.value) return preview.value?.already_uninstalled ? '清理数据卷' : '卸载并清理数据'
  if (preview.value?.already_uninstalled && !preview.value.resources?.length) return '关闭'
  return '确认卸载'
})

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
    const result = await getApplicationUninstallPreview(props.applicationId)
    if (request === loadRequest) preview.value = result
  } catch (cause) {
    if (request === loadRequest) error.value = cause.message || '读取卸载影响失败'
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
  if (!needsRequest.value) { close(); return }
  busy.value = true
  error.value = ''
  try {
    const result = await uninstallApplication(props.applicationId, {
      cleanup_data: cleanupData.value,
      confirm_cleanup_data: confirmCleanupData.value,
    })
    emit('uninstalled', result)
    emit('close')
  } catch (cause) {
    error.value = cause.message || '卸载应用失败'
  } finally {
    busy.value = false
  }
}

watch(() => [props.open, props.applicationId], ([open]) => {
  if (open) void loadPreview()
  else reset()
}, { immediate: true })
watch(cleanupData, value => { if (!value) confirmCleanupData.value = false })
watch(() => preview.value?.already_uninstalled, () => {
  if (!preview.value?.resources?.length) cleanupData.value = false
})
</script>

<style scoped>
.uninstall-summary { margin: 0 0 var(--space-16); color: var(--text-secondary); font-size: 13px; line-height: 1.7; }
.uninstall-blockers { margin-bottom: var(--space-16); padding: var(--space-12); border: 1px solid color-mix(in srgb, var(--danger) 35%, var(--border-muted)); border-radius: var(--radius-control); background: var(--danger-surface); color: var(--danger); font-size: 12px; line-height: 1.6; }
.uninstall-blockers ul { margin: var(--space-8) 0 0; padding-left: 18px; }
.uninstall-section { margin-top: var(--space-16); padding-top: var(--space-12); border-top: 1px solid var(--border-muted); }
.uninstall-section h3 { margin: 0 0 var(--space-8); font-size: 13px; }
.uninstall-resource-list, .uninstall-pvc-list { display: grid; gap: var(--space-8); margin: var(--space-8) 0 0; padding: 0; list-style: none; }
.uninstall-resource-list li { display: flex; align-items: center; gap: var(--space-8); min-width: 0; font-size: 12px; }
.uninstall-resource-list code { min-width: 0; overflow-wrap: anywhere; color: var(--text-secondary); font-family: var(--font-mono); }
.uninstall-pvc-list li { display: grid; gap: var(--space-4); padding: var(--space-8) var(--space-12); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-subtle); font-size: 12px; }
.uninstall-pvc-list span { color: var(--text-secondary); font-size: 11px; }
.uninstall-check { align-items: flex-start; margin: var(--space-8) 0 0; line-height: 1.5; }
.uninstall-confirm { color: var(--danger); }
</style>
