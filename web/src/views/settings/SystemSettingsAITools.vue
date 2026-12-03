<template>
  <section class="settings-section">
    <SurfaceCard padding="none" class="settings-list-card">
      <div class="cloud-provider-toolbar">
        <div class="settings-action-row">
          <button type="button" class="btn btn-primary" :disabled="loading || !settings" @click="edit">
            {{ settings?.revision ? '编辑配置' : '配置 Cylism AI' }}
          </button>
          <button type="button" class="btn" :disabled="loading" @click="refresh">刷新</button>
        </div>
      </div>
      <EmptyState v-if="loading" variant="loading" message="正在读取 Cylism AI 配置" />
      <EmptyState v-else-if="settings && !settings.revision" message="尚未接入 Cylism AI" />
      <div v-else-if="settings?.revision" class="cloud-provider-table">
        <DataTable aria-label="Cylism AI 工具配置">
          <thead><tr><th>站点</th><th>来源</th><th>可查询的应用</th><th>可滚动重启的应用</th><th>目录同步</th></tr></thead>
          <tbody>
            <tr>
              <td>{{ settings.base_url }}</td>
              <td>{{ settings.source }}</td>
              <td>{{ settings.application_ids.join('、') }}</td>
              <td>{{ settings.restart_application_ids?.join('、') || '—' }}</td>
              <td><span class="badge" :class="{ 'badge-online': settings.sync_status === 'synced' }">{{ status[settings.sync_status] }}</span></td>
            </tr>
          </tbody>
        </DataTable>
      </div>
    </SurfaceCard>
    <BaseModal teleport :open="open" title="Cylism AI 工具接入" :show-close="!saving" :close-on-overlay="!saving" :close-on-escape="!saving" @close="close">
      <form id="ai-tools-settings-form" @submit.prevent="save">
        <label class="form-group">
          <span class="form-label">Cylism AI 站点</span>
          <input v-model.trim="draft.base_url" class="form-input" type="url" required placeholder="https://ai.crazycoding.top" />
        </label>
        <label class="form-group">
          <span class="form-label">工具来源标识</span>
          <input v-model.trim="draft.source" class="form-input" required maxlength="24" placeholder="manager" />
        </label>
        <label class="form-group">
          <span class="form-label">授权应用 ID</span>
          <input v-model.trim="applicationIDs" class="form-input" required placeholder="例如 19, 25" />
          <span class="form-hint">填写允许查询的 Manager 应用 ID，多个 ID 用逗号分隔。</span>
        </label>
        <label class="form-group">
          <span class="form-label">允许滚动重启的应用 ID</span>
          <input v-model.trim="restartApplicationIDs" class="form-input" placeholder="例如 19" />
          <span class="form-hint">只能填写已授权查询的应用。留空关闭重启工具。</span>
        </label>
        <label class="form-group">
          <span class="form-label">审批签名公钥</span>
          <input v-model.trim="draft.approval_public_key" class="form-input" maxlength="43" :required="Boolean(restartApplicationIDs)" />
          <span class="form-hint">从 Cylism AI 的接入服务详情复制。</span>
        </label>
        <label class="form-group">
          <span class="form-label">发布密钥{{ credentialsRequired ? '' : '（留空保留）' }}</span>
          <input v-model="publishKey" class="form-input" type="password" autocomplete="new-password" :required="credentialsRequired" />
        </label>
        <label class="form-group">
          <span class="form-label">调用密钥{{ credentialsRequired ? '' : '（留空保留）' }}</span>
          <input v-model="invokeKey" class="form-input" type="password" autocomplete="new-password" :required="credentialsRequired" />
        </label>
        <label class="settings-action-row">
          <input v-model="draft.enabled" type="checkbox" />
          <span>启用工具发布和调用</span>
        </label>
      </form>
      <template #actions>
        <button type="button" class="btn" :disabled="saving" @click="close">取消</button>
        <button type="submit" form="ai-tools-settings-form" class="btn btn-primary" :disabled="saving">保存</button>
      </template>
    </BaseModal>
    <ErrorNoticeModal teleport :open="Boolean(error)" :message="error" @close="error = ''" />
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import BaseModal from '../../components/BaseModal.vue'
import DataTable from '../../components/DataTable.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SurfaceCard from '../../components/SurfaceCard.vue'
import { api } from '../../api/index.js'

const path = '/settings/cylism-ai-tools'
const status = { disabled: '已停用', pending: '等待同步', retrying: '同步失败，自动重试中', synced: '已同步' }
const settings = ref(null)
const draft = ref({})
const applicationIDs = ref('')
const restartApplicationIDs = ref('')
const publishKey = ref('')
const invokeKey = ref('')
const error = ref('')
const open = ref(false)
const loading = ref(false)
const saving = ref(false)
const credentialsRequired = computed(() => !draft.value.revision ||
  settings.value?.base_url !== draft.value.base_url.replace(/\/$/, '') || settings.value?.source !== draft.value.source)

async function refresh() {
  if (loading.value) return
  loading.value = true
  try {
    settings.value = await api.get(path)
  } catch (cause) {
    error.value = cause.message
  } finally {
    loading.value = false
  }
}

function edit() {
  const { base_url, source, application_ids, restart_application_ids, approval_public_key, enabled, revision } = settings.value
  draft.value = revision ? { base_url, source, enabled, revision } : { base_url: '', source: 'manager', enabled: true, revision: 0 }
  draft.value.approval_public_key = approval_public_key ?? ''
  applicationIDs.value = application_ids?.join(', ') ?? ''
  restartApplicationIDs.value = restart_application_ids?.join(', ') ?? ''
  open.value = true
}

function close() {
  publishKey.value = ''
  invokeKey.value = ''
  open.value = false
}

async function save() {
  const parseIDs = value => value ? value.split(/[,，]/).map(id => id.trim()) : []
  const ids = parseIDs(applicationIDs.value)
  const restartIDs = parseIDs(restartApplicationIDs.value)
  if (!ids.length || [...ids, ...restartIDs].some(value => !/^[1-9]\d*$/.test(value) || !Number.isSafeInteger(Number(value)))) {
    error.value = '请输入有效的应用 ID，多个 ID 用逗号分隔'
    return
  }
  saving.value = true
  const input = {
    ...draft.value, application_ids: ids.map(Number), restart_application_ids: restartIDs.map(Number),
    publish_key: publishKey.value, invoke_key: invokeKey.value,
  }
  publishKey.value = ''
  invokeKey.value = ''
  try {
    settings.value = await api.put(path, input)
    close()
  } catch (cause) {
    error.value = cause.message
  } finally {
    saving.value = false
  }
}

defineExpose({ refresh })
onMounted(refresh)
</script>

<style scoped src="./SystemSettings.shared.css"></style>
