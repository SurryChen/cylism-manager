<template>
  <p class="form-hint">{{ source.name }} → {{ target?.name || '目标环境' }}</p>
  <EmptyState v-if="busy && !item" variant="loading" message="正在读取旧迁移状态…" />
  <EmptyState v-else-if="!item" message="没有可继续的旧迁移任务" />
  <template v-else>
    <p class="form-hint" role="status">{{ phaseLabel }}<template v-if="item.version"> · {{ item.version }}</template></p>
    <p v-if="item.error" class="form-hint">{{ item.error }}</p>
    <p v-if="item.cutover_error" class="form-hint">{{ item.cutover_error }}</p>
    <p v-if="item.routes?.length" class="form-hint">{{ item.routes.join('、') }}</p>
  </template>
  <div class="legacy-move-actions">
    <button v-if="item?.legacy_route && item.cutover_error" class="btn btn-sm" :disabled="busy" @click="gatewayOpen = true">配置切流网关</button>
    <button class="btn btn-sm" :disabled="busy || !target" @click="run('check')">刷新状态</button>
    <button v-for="action in actions" :key="action" class="btn btn-sm" :class="{ 'btn-primary': action === 'adopt' }" :disabled="busy" @click="confirmation = action">{{ prompts[action][0] }}</button>
  </div>
  <TraefikCutoverSettings v-if="gatewayOpen" :cluster-id="source.cluster_id" @close="gatewayOpen = false" @ready="run('check')" />
  <ConfirmDialog v-if="confirmation" teleport open :title="prompts[confirmation][0]" :message="confirmation === 'adopt' && item.legacy_route ? legacyAdoptMessage : prompts[confirmation][1]" :busy="busy" confirm-tone="primary" @cancel="confirmation = ''" @confirm="run(confirmation)" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { copyProjectEnvironment } from '../../api/applications.js'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import EmptyState from '../../components/EmptyState.vue'
import TraefikCutoverSettings from '../cluster/TraefikCutoverSettings.vue'

const props = defineProps({ applicationId: { type: String, required: true }, source: { type: Object, required: true }, target: Object, checkpoint: { type: Object, required: true } })
const emit = defineEmits(['adopted', 'busy', 'error', 'closed-task'])
const item = ref(null)
const busy = ref(false)
const confirmation = ref('')
const gatewayOpen = ref(false)
watch([busy, confirmation, gatewayOpen], ([pending, confirming, gateway]) => emit('busy', pending || Boolean(confirming) || gateway))

const prompts = {
  prepare: ['继续预配', '继续准备先前已登记的目标副本。请确认源和目标可以同时运行。'],
  prepare_route: ['准备目标入口', '为目标环境准备证书和备用入口，公开流量仍由当前入口承载。'],
  switch: ['切流', '确认已通过目标 Service 验证关键功能。切流后请验证公开域名的登录和业务请求。'],
  rollback: ['切回', '将公开域名恢复到来源环境，保留目标副本。'],
  adopt: ['接管', '确认已验证公开域名的登录和业务请求。接管后域名绑定和后续发布使用目标环境，原副本和 Service 保留。'],
  cancel: ['取消预配', '移除该任务的备用入口、目标副本和 Service。已复制的配置和 Secret 保留。'],
}
const legacyAdoptMessage = '请确认已验证公开域名。接管后发布和回调使用目标环境，原命名空间继续承载入口。'
const phaseLabel = computed(() => ({
  preparing: '目标预配待完成', prepared: '目标已预配', switching: '切流待确认', routed: '待验证公开入口', canceling: '正在取消预配',
}[item.value?.phase] || '旧迁移任务'))
const actions = computed(() => {
  const current = item.value
  if (!current?.revision || current.running) return []
  const canRoute = current.ready && current.route_ready && !current.cutover_error
  switch (current.phase) {
    case 'preparing': return ['prepare', 'cancel']
    case 'prepared': return [
      ...(current.ready && !current.route_ready && !current.legacy_route ? ['prepare_route'] : []),
      ...(canRoute ? ['switch'] : []), 'cancel',
    ]
    case 'switching': return canRoute ? ['switch', 'rollback'] : ['rollback']
    case 'routed': return canRoute ? ['rollback', 'adopt'] : ['rollback']
    case 'canceling': return ['cancel']
    default: return []
  }
})

async function run(action) {
  if (busy.value || !props.target) return
  busy.value = true
  try {
    const results = await copyProjectEnvironment(props.source.project_id, props.source.id, {
      action, target_environment_id: props.target.id, confirmed: action !== 'check',
      applications: [{ id: Number(props.applicationId), ...(action === 'check' ? {} : { revision: item.value.revision }) }],
    })
    const updated = results?.[0]
    if (updated?.phase === 'adopted') {
      emit('adopted', { project_id: props.target.project_id, environment_id: props.target.id })
    } else if (updated?.phase) {
      item.value = updated
    } else if (updated?.closed && action === 'check') {
      emit('closed-task')
    } else {
      item.value = { ...props.checkpoint, error: updated?.error || '旧迁移状态已变更，请重新打开窗口' }
    }
  } catch (cause) {
    emit('error', cause.message || '读取或处理旧迁移失败')
  } finally {
    confirmation.value = ''
    busy.value = false
  }
}

void run('check')
</script>

<style scoped>
.legacy-move-actions { display: flex; flex-wrap: wrap; gap: var(--space-8); margin-top: var(--space-12); }
</style>
