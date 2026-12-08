<template>
  <BaseModal teleport open title="Traefik 切流网关" :show-close="!busy" :close-on-overlay="false" :close-on-escape="!busy && !confirming && !error" @close="emit('close')">
    <EmptyState v-if="loading && !status" variant="loading" message="正在检查网关配置..." />
    <div v-else-if="status" class="gateway-status">
      <div class="gateway-status-row">
        <span>跨环境入口能力</span>
        <span class="badge" :class="status.ready ? 'badge-online' : status.configured ? 'badge-warn' : 'badge-offline'">{{ status.ready ? '已就绪' : status.configured ? '等待生效' : '未启用' }}</span>
      </div>
      <p v-if="status.detail" class="form-hint">{{ status.detail }}</p>
      <p v-if="status.ready" class="form-hint">网关已完成更新，可返回应用迁移预检继续切流。</p>
      <template v-else-if="status.can_enable">
        <p class="form-hint">启用将修改当前集群的 Traefik HelmChartConfig。网关更新期间可能影响正在建立的连接。该配置会影响整个集群，请确认这是受信任的集群，且仅管理员能管理 Ingress 和 Service。</p>
      </template>
    </div>
    <template #actions>
      <button class="btn" :disabled="busy" @click="emit('close')">关闭</button>
      <button class="btn" :disabled="busy || loading" @click="refresh">刷新状态</button>
      <button v-if="status?.can_enable" class="btn btn-primary" :disabled="busy || loading" @click="confirming = true">启用切流能力</button>
    </template>
  </BaseModal>
  <ConfirmDialog v-if="confirming" teleport open title="确认启用切流网关" message="当前集群的 Traefik 会允许 ExternalName Service 类型的 Ingress 后端，Helm 将更新网关。请确认集群内的入口及 Service 由受信任的管理员管理。" confirm-text="确认启用" :busy="busy" @cancel="confirming = false" @confirm="enable" />
  <ErrorNoticeModal teleport :open="!!error" :message="error" @close="error = ''" />
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { enableTraefikCutover, getTraefikCutoverStatus } from '../../api/system-components.js'
import { usePolling } from '../../composables/usePolling.js'
import BaseModal from '../../components/BaseModal.vue'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'

const props = defineProps({ clusterId: { type: [String, Number], required: true } })
const emit = defineEmits(['close', 'ready'])
const status = ref(null)
const loading = ref(false)
const busy = ref(false)
const confirming = ref(false)
const error = ref('')
const polling = usePolling(refresh, { interval: 5000 })

function updateStatus(result) {
  const becameReady = result?.ready && !status.value?.ready
  status.value = result
  if (result?.configured && !result.ready) polling.start()
  else polling.stop()
  if (becameReady) emit('ready')
}

async function refresh() {
  if (loading.value || busy.value) return
  loading.value = true
  error.value = ''
  try {
    updateStatus(await getTraefikCutoverStatus(props.clusterId))
  } catch (cause) {
    polling.stop()
    status.value = null
    error.value = cause.message || '读取网关配置失败'
  } finally {
    loading.value = false
  }
}

async function enable() {
  if (!status.value?.can_enable || busy.value) return
  busy.value = true
  error.value = ''
  try {
    updateStatus(await enableTraefikCutover(props.clusterId, status.value.revision))
  } catch (cause) {
    error.value = cause.message || '启用切流能力失败，请刷新后检查'
  } finally {
    busy.value = false
    confirming.value = false
  }
}

onMounted(refresh)
</script>

<style scoped>
.gateway-status { display: grid; gap: var(--space-12); }
.gateway-status-row { display: flex; align-items: center; justify-content: space-between; gap: var(--space-12); }
.gateway-status .form-hint { margin: 0; }
</style>
