<template>
  <BaseModal teleport open title="复制环境并切流" size="large" :show-close="!busy" :close-on-overlay="false" :close-on-escape="!busy && !confirmation && !error && !gatewayOpen" @close="emit('close')">
    <div class="copy-environments">
      <div class="form-group">
        <label class="form-label">来源环境</label>
        <SelectMenu v-model.number="sourceID" aria-label="来源环境" :disabled="!!busy">
          <option v-for="environment in sources" :key="environment.id" :value="environment.id">{{ environment.name }} · {{ environment.namespace }}</option>
        </SelectMenu>
      </div>
      <div class="form-group">
        <label class="form-label">目标环境</label>
        <SelectMenu v-model.number="targetID" aria-label="目标环境" :disabled="!!busy">
          <option :value="0" disabled>选择同集群的目标环境</option>
          <option v-for="environment in targets" :key="environment.id" :value="environment.id">{{ environment.name }} · {{ environment.namespace }}</option>
        </SelectMenu>
      </div>
    </div>
    <form v-if="canCreateProduction && !targetID" class="copy-create" @submit.prevent="createProduction">
      <span class="cell-secondary">{{ productionNamespace }}</span>
      <button type="submit" class="btn btn-sm" :disabled="!!busy">新建正式环境</button>
    </form>
    <p v-if="checked && rows.length" class="cell-secondary copy-summary">可通过目标 Service 验证应用，再准备备用入口。切流后可切回来源环境。接管时迁移域名绑定，原副本保留供集群内调用。</p>
    <EmptyState v-if="busy === 'check' && !rows.length" variant="loading" message="正在预检应用..." />
    <EmptyState v-else-if="checked && !rows.length" message="来源环境没有可预检的应用" />
    <div v-else-if="rows.length" class="table-wrap copy-table">
      <DataTable>
        <thead><tr><th>选择</th><th>应用</th><th>域名入口</th><th>状态</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="item in rows" :key="item.id">
            <td><input v-if="canPrepare(item)" v-model="selected" type="checkbox" :value="item.id" :aria-label="'选择 ' + item.name" :disabled="!!busy" /></td>
            <td>
              <div class="cell-primary">{{ item.name }}</div>
              <div v-if="item.version" class="cell-secondary">{{ item.version }}</div>
              <div v-if="item.revision && item.phase" class="cell-secondary">{{ item.name }}.{{ target?.namespace }}.svc.cluster.local</div>
              <details v-if="item.config_maps?.length || item.secrets?.length" class="cell-secondary">
                <summary>配置引用</summary>
                <div v-if="item.config_maps?.length">ConfigMap {{ item.config_maps.join('、') }}</div>
                <div v-if="item.secrets?.length">Secret {{ item.secrets.join('、') }}</div>
              </details>
            </td>
            <td><div v-for="route in item.routes" :key="route">{{ route }}</div><span v-if="!item.routes?.length">—</span></td>
            <td>
              <span class="badge" :class="item.error ? 'badge-danger' : item.ready ? 'badge-online' : 'badge-offline'">{{ status(item) }}</span>
              <div v-if="item.error" class="cell-secondary copy-error">{{ item.error }}</div>
              <div v-if="item.cutover_error" class="cell-secondary copy-error">暂不可切流。{{ item.cutover_error }}</div>
            </td>
            <td>
              <div class="copy-actions">
                <button v-if="item.phase === 'preparing' && !item.running" class="btn btn-sm btn-primary" :disabled="!!busy || !canPrepare(item)" @click="confirm('prepare', [item])">{{ item.error ? '重试预配' : '继续预配' }}</button>
                <button v-if="item.phase === 'prepared' && item.ready && !item.route_ready && !item.legacy_route" class="btn btn-sm btn-primary" :disabled="!!busy || !item.revision" @click="confirm('prepare_route', [item])">准备目标入口</button>
                <button v-if="['prepared', 'switching'].includes(item.phase)" class="btn btn-sm" :disabled="!!busy || !item.revision || !item.ready || !item.route_ready || !!item.cutover_error" @click="confirm('switch', [item])">{{ item.phase === 'switching' ? '重试切流' : '切流' }}</button>
                <button v-if="['switching', 'routed'].includes(item.phase)" class="btn btn-sm" :disabled="!!busy || !item.revision" @click="confirm('rollback', [item])">切回</button>
                <button v-if="item.phase === 'routed'" class="btn btn-sm btn-primary" :disabled="!!busy || !item.revision || !item.ready || !item.route_ready || !!item.cutover_error" @click="confirm('adopt', [item])">接管</button>
                <button v-if="['preparing', 'prepared', 'canceling'].includes(item.phase)" class="btn btn-sm" :disabled="!!busy || !item.revision || item.running" @click="confirm('cancel', [item])">{{ item.phase === 'canceling' ? '重试取消' : '取消预配' }}</button>
              </div>
            </td>
          </tr>
        </tbody>
      </DataTable>
    </div>
    <template #actions>
      <button v-if="rows.some(item => item.legacy_route && item.cutover_error) && source?.cluster_id" class="btn gateway-settings" :disabled="!!busy" @click="gatewayOpen = true">配置切流网关</button>
      <button class="btn" :disabled="!!busy" @click="emit('close')">关闭</button>
      <button class="btn" :disabled="!!busy || !targetID" @click="check">{{ checked ? '刷新状态' : '预检' }}</button>
      <button class="btn btn-primary" :disabled="!!busy || !selectedItems.length || selectedItems.length > 20" @click="confirm('prepare', selectedItems)">预配所选{{ selectedItems.length ? ' · ' + selectedItems.length : '' }}</button>
    </template>
  </BaseModal>
  <TraefikCutoverSettings v-if="gatewayOpen" :cluster-id="source.cluster_id" @close="gatewayOpen = false" @ready="check" />
  <ConfirmDialog v-if="confirmation" teleport open :title="confirmation.title" :message="confirmation.message" confirm-tone="primary" :busy="Boolean(busy)" @cancel="confirmation = null" @confirm="execute" />
  <ErrorNoticeModal teleport :open="!!error" :message="error" @close="error = ''" />
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { copyProjectEnvironment, createProjectEnvironment } from '../../api/applications.js'
import BaseModal from '../../components/BaseModal.vue'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import DataTable from '../../components/DataTable.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import TraefikCutoverSettings from '../cluster/TraefikCutoverSettings.vue'

const props = defineProps({ project: { type: Object, required: true }, environments: { type: Array, required: true } })
const emit = defineEmits(['changed', 'close'])
const addedEnvironments = ref([])
const environments = computed(() => [...props.environments, ...addedEnvironments.value.filter(item => !props.environments.some(env => env.id === item.id))])
const sources = computed(() => environments.value.filter(item => item.cluster_id))
const sourceID = ref(sources.value.find(item => item.kind === 'testing')?.id || sources.value[0]?.id || 0)
const source = computed(() => sources.value.find(item => item.id === sourceID.value))
const targets = computed(() => sources.value.filter(item => item.id !== sourceID.value && item.cluster_id === source.value?.cluster_id && item.namespace !== source.value.namespace))
const preferredTarget = () => targets.value.find(item => item.kind === 'production')?.id || 0
const targetID = ref(preferredTarget())
const target = computed(() => targets.value.find(item => item.id === targetID.value))
const productionNamespace = computed(() => props.project.slug ? 'project-' + props.project.slug + '-production' : '')
const canCreateProduction = computed(() => !!source.value && !!productionNamespace.value && !environments.value.some(item => item.name === 'production'))
const rows = ref([])
const selected = ref([])
const busy = ref('')
const checked = ref(false)
const confirmation = ref(null)
const error = ref('')
const gatewayOpen = ref(false)

watch(sourceID, () => { targetID.value = preferredTarget() })
watch([sourceID, targetID], () => {
  rows.value = []
  selected.value = []
  checked.value = false
})

function canPrepare(item) {
  return !!item.revision && !item.running && (item.phase === 'preparing' || !item.phase && !item.error)
}
const selectedItems = computed(() => rows.value.filter(item => selected.value.includes(item.id) && canPrepare(item)))

function status(item) {
  if (item.phase === 'adopted') return '目标环境已接管'
  if (item.phase === 'routed') return '待验证公开入口'
  if (item.phase === 'switching') return '切流待确认'
  if (item.phase === 'canceling') return '取消预配中'
  if (item.phase === 'preparing') return item.error ? '预配待重试' : '预配中'
  if (item.phase === 'prepared') {
    if (!item.ready) return '等待目标就绪'
    return item.route_ready ? '备用入口已就绪' : '目标已就绪'
  }
  return item.error ? '无法预配' : '可预配'
}

async function createProduction() {
  busy.value = 'create'
  try {
    const environment = await createProjectEnvironment(props.project.id, { name: 'production', kind: 'production', cluster_id: source.value.cluster_id })
    addedEnvironments.value.push(environment)
    targetID.value = environment.id
    emit('changed')
  } catch (cause) { error.value = cause.message || '无法创建正式环境' }
  finally { busy.value = '' }
}

async function check() {
  busy.value = 'check'
  try {
    const result = await copyProjectEnvironment(props.project.id, sourceID.value, { action: 'check', target_environment_id: targetID.value })
    rows.value = [...(result || []), ...rows.value.filter(item => item.phase === 'adopted')]
    checked.value = true
  } catch (cause) {
    rows.value = []
    error.value = cause.message || '预检失败'
  } finally { busy.value = '' }
}

const prompts = {
  prepare: ['预配目标副本', '将复制应用引用的配置和 Secret，并启动同版本副本。请确认共享数据库、会话和后台任务允许两个环境同时运行。'],
  prepare_route: ['准备目标入口', '将在目标环境准备 TLS 证书和低优先级入口。现有域名仍由来源入口承载。'],
  switch: ['切换域名入口', '确认已通过目标 Service 验证关键功能后，提高目标入口优先级。切流后请访问表中列出的公开地址，验证登录和业务请求。'],
  rollback: ['切回来源环境', '现有公开域名会恢复指向来源环境。目标副本仍可用于排查。'],
  adopt: ['接管应用部署', '请确认通过公开域名验证了登录和关键功能。接管会移除来源入口，域名绑定和后续发布归属目标环境，并结束本次切回窗口。原副本和 Service 保留。'],
  cancel: ['取消目标预配', '将移除备用入口、目标副本和 Service。已复制的配置和 Secret 保留供其他应用使用。'],
}

function confirm(action, items) {
  const [title, defaultMessage] = prompts[action]
  const message = action === 'adopt' && items[0].legacy_route
    ? '请确认通过公开域名验证了关键功能。接管后，发布和回调使用目标环境，原命名空间仍承载入口，平台的切回操作结束。'
    : defaultMessage
  confirmation.value = { action, items, title, message: items.map(item => item.name).join('、') + '。' + message }
}

async function execute() {
  const { action, items } = confirmation.value
  busy.value = action
  try {
    const result = await copyProjectEnvironment(props.project.id, sourceID.value, {
      action, target_environment_id: targetID.value, confirmed: true,
      applications: items.map(item => ({ id: item.id, revision: item.revision })),
    })
    const updates = new Map((result || []).map(item => [item.id, item]))
    rows.value = rows.value.map(item => {
      const update = updates.get(item.id)
      return update ? { ...item, ...update, error: update.error || '' } : item
    })
    selected.value = selected.value.filter(id => !updates.has(id))
    if (action === 'adopt' && result?.some(item => item.phase === 'adopted')) emit('changed')
  } catch (cause) { error.value = cause.message || '操作失败，请刷新状态后重试' }
  finally { confirmation.value = null; busy.value = '' }
}
</script>

<style scoped>
.copy-environments { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-12); }
.copy-create, .copy-actions { display: flex; align-items: center; flex-wrap: wrap; gap: var(--space-8); }
.copy-summary, .copy-table { margin-top: var(--space-12); }
.copy-table { overflow-x: auto; }
.copy-error { margin-top: var(--space-4); min-width: 9rem; }
.copy-table td { vertical-align: top; overflow-wrap: anywhere; }
.copy-table summary { cursor: pointer; }
.gateway-settings { margin-right: auto; }
@media (max-width: 640px) { .copy-environments { grid-template-columns: 1fr; gap: 0; } }
</style>
