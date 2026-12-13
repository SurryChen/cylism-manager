<template>
  <BaseModal
    teleport open title="迁移域名"
    :show-close="!running"
    :close-on-overlay="false"
    :close-on-escape="!running"
    @close="emit('close')"
  >
    <p class="domain-name">{{ domain.hostname }}</p>
    <div class="form-group">
      <label class="form-label">目标应用</label>
      <SelectMenu v-model.number="targetID" aria-label="目标应用" :disabled="loading || running">
        <option :value="0" disabled>选择同集群的目标应用</option>
        <option v-for="app in targets" :key="app.id" :value="app.id">
          {{ app.environment.name }} · {{ app.name }}
        </option>
      </SelectMenu>
    </div>
    <EmptyState v-if="loading" variant="loading" message="正在读取目标应用..." />
    <p v-else-if="!targets.length && !error" class="form-hint">当前项目没有同集群的其他环境应用。</p>
    <p v-if="!running" class="form-hint">Manager 会先检查目标服务并准备证书，再切换入口。DNS 解析继续使用现有记录，切换时可能短暂中断。</p>
    <p v-if="status" role="status" class="form-hint">{{ status }}</p>
    <template #actions>
      <button class="btn" :disabled="running" @click="emit('close')">取消</button>
      <button class="btn btn-primary" :disabled="!targetID || running" @click="transfer">
        {{ running ? '迁移中…' : '确认迁移' }}
      </button>
    </template>
  </BaseModal>
  <ErrorNoticeModal teleport :open="Boolean(error)" :message="error" @close="error = ''" />
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { getApplications } from '../../api/applications.js'
import { transferManagedDomain } from '../../api/domains.js'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SelectMenu from '../../components/SelectMenu.vue'

const props = defineProps({
  domain: { type: Object, required: true },
  environments: { type: Array, required: true },
  projectId: { type: Number, required: true },
})
const emit = defineEmits(['close', 'completed'])
const targets = ref([])
const targetID = ref(0)
const loading = ref(true)
const running = ref(false)
const status = ref('')
const error = ref('')
const controller = new AbortController()
let retryTimer

onMounted(async () => {
  try {
    const source = props.environments.find(environment => environment.id === props.domain.environment_id)
    if (!source?.cluster_id || !props.projectId) return
    const applications = await getApplications({ projectID: props.projectId }, { signal: controller.signal })
    targets.value = (applications || []).filter(app => app.environment?.cluster_id === source.cluster_id &&
      app.environment.project_id === source.project_id && app.environment_id !== source.id &&
      !app.ingress_environment_id && !app.ingress_namespace)
    if (targets.value.length === 1) targetID.value = targets.value[0].id
  } catch (cause) {
    if (!controller.signal.aborted) error.value = cause.message || '读取目标应用失败'
  } finally {
    loading.value = false
  }
})

onBeforeUnmount(() => {
  clearTimeout(retryTimer)
  controller.abort()
})

function transfer() {
  if (running.value) return
  const target = targets.value.find(app => app.id === targetID.value)
  if (!target) return
  error.value = ''
  status.value = '正在检查目标服务和证书…'
  running.value = true
  advance(target, Date.now() + 5 * 60 * 1000)
}

async function advance(target, deadline) {
  try {
    const result = await transferManagedDomain(target.id, props.domain.id, props.domain.environment_id, { signal: controller.signal })
    if (result?.status === 'completed') {
      emit('completed', target)
      return
    }
    if (result?.status !== 'waiting_certificate') throw new Error('未返回有效的迁移状态')
    if (Date.now() >= deadline) throw new Error('目标证书仍在签发，流量未切换。稍后可再次确认迁移。')
    status.value = '正在等待目标证书签发。就绪后将自动切换，请保留此页面。'
    retryTimer = setTimeout(() => advance(target, deadline), 5000)
  } catch (cause) {
    running.value = false
    status.value = ''
    if (!controller.signal.aborted) error.value = cause.message || '迁移域名失败'
  }
}
</script>

<style scoped>
.domain-name { margin: 0 0 var(--space-12); font-weight: 600; overflow-wrap: anywhere; }
</style>
