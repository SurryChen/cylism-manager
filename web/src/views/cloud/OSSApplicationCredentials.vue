<template>
  <BaseModal :open="true" :title="'应用访问凭据 · ' + bucket.name" :size="mode === 'list' ? 'large' : 'medium'"
    :show-close="!busy && mode !== 'issued'" :close-on-overlay="!busy && mode !== 'issued' && !confirm" :close-on-escape="!busy && mode !== 'issued' && !confirm && !error" @close="goBack">
    <div v-if="mode === 'list'" class="credential-layout">
      <div class="credential-toolbar">
        <span class="cell-secondary">{{ bucket.region }}</span>
        <div class="btn-group">
          <button class="btn btn-sm" type="button" :disabled="busy" @click="load">刷新记录</button>
          <button class="btn btn-sm btn-primary" type="button" :disabled="busy || !loaded" @click="mode = 'form'">新增凭据</button>
        </div>
      </div>
      <EmptyState v-if="!loaded && busy" variant="loading" message="正在读取应用访问凭据…" />
      <EmptyState v-else-if="!items.length" :message="loaded ? '当前 Bucket 尚无应用访问凭据' : '凭据列表暂不可用'" />
      <div v-else class="table-wrap">
        <DataTable>
          <thead><tr><th>应用 / 前缀</th><th>签发进度</th><th>AccessKey ID</th><TableActionCell header /></tr></thead>
          <tbody>
            <tr v-for="item in items" :key="item.id">
              <td><strong>{{ item.application }}</strong><div class="cell-secondary credential-wrap">{{ item.prefix }}</div></td>
              <td>
                <span class="badge badge-offline">{{ stepLabel(item) }}</span>
                <p v-if="item.last_error" class="cell-secondary credential-note">{{ item.last_error }}</p>
              </td>
              <td>
                <div v-for="key in item.keys || []" :key="key.id" class="credential-key">
                  <code>{{ key.id }}</code>
                  <span class="badge" :class="key.status === 'active' ? 'badge-online' : 'badge-offline'">{{ keyLabels[key.status] || key.status }}</span>
                  <button v-if="key.status === 'active'" class="btn btn-sm" type="button" :disabled="busy" @click="confirm = { item, key, action: 'disable' }">停用</button>
                  <button v-if="key.status === 'inactive'" class="btn btn-sm btn-danger" type="button" :disabled="busy" @click="confirm = { item, key, action: 'delete' }">删除</button>
                  <span v-if="rotationDeadline(item, key)" class="cell-secondary credential-deadline">
                    <span v-if="rotationDeadline(item, key) <= now" class="badge badge-warn">已到轮换时间</span>
                    <span v-else>轮换提醒 {{ formatDeadline(rotationDeadline(item, key)) }}</span>
                  </span>
                </div>
                <span v-if="!item.keys?.length" class="cell-secondary">—</span>
              </td>
              <TableActionCell>
                <button class="btn btn-sm" type="button" :disabled="busy" @click="confirm = { item, action: 'issue' }">{{ issueLabel(item) }}</button>
                <button class="btn btn-sm" type="button" :disabled="busy" @click="editReminder(item)">轮换提醒</button>
              </TableActionCell>
            </tr>
          </tbody>
        </DataTable>
      </div>
      <p v-if="items.length" class="cell-secondary credential-note">轮换时先在应用中验证新密钥，再停用旧密钥。确认应用运行正常后，可删除已停用的密钥，释放 RAM 名额。</p>
    </div>
    <form v-else-if="mode === 'form'" id="oss-credential-form" class="credential-layout" @submit.prevent="preview">
      <label class="form-group"><span class="form-label">应用名称</span><input v-model.trim="application" class="form-input" required maxlength="128" placeholder="例如 Cylism AI" :disabled="busy"></label>
      <label class="form-group"><span class="form-label">对象前缀</span><input v-model.trim="prefix" class="form-input" required maxlength="512" placeholder="例如 cylism-ai/" :disabled="busy"></label>
    </form>
    <form v-else-if="mode === 'reminder'" id="oss-rotation-reminder-form" class="credential-layout" @submit.prevent="saveReminder">
      <label class="form-group">
        <span class="form-label">{{ reminderItem.application }}的轮换提醒周期（天）</span>
        <input v-model.number="reminderDays" class="form-input" type="number" min="0" max="3650" step="1" :disabled="busy" required>
      </label>
      <p class="cell-secondary credential-note">从每把启用密钥的签发时间起算，到期后在凭据列表显示提醒。填写 0 关闭提醒。</p>
    </form>
    <div v-else-if="mode === 'preview'" class="credential-layout">
      <dl class="credential-details">
        <dt>应用</dt><dd>{{ scope.application }}</dd>
        <dt>阿里云账号</dt><dd>{{ scope.account_id }}</dd>
        <dt>Bucket / 地域</dt><dd>{{ scope.bucket }} · {{ scope.region }}</dd>
        <dt>对象前缀</dt><dd><code>{{ scope.prefix }}</code></dd>
        <dt>授权资源</dt><dd class="credential-wrap"><code>{{ scope.resource }}</code></dd>
        <dt>允许操作</dt><dd class="credential-wrap">{{ scope.actions.join('、') }}</dd>
      </dl>
    </div>
    <div v-else-if="mode === 'issued'" class="credential-layout">
      <p class="cell-secondary credential-note">AccessKey Secret 仅在此处展示一次。请保存到应用的对象存储设置，再关闭窗口。</p>
      <dl class="credential-details">
        <dt>Bucket</dt><dd>{{ issued.bucket }}</dd>
        <dt>地域</dt><dd>{{ issued.region }}</dd>
        <dt>对象前缀</dt><dd><code>{{ issued.prefix }}</code></dd>
      </dl>
      <label class="form-group"><span class="form-label">AccessKey ID</span><input class="form-input" :value="issued.access_key_id" readonly @focus="$event.target.select()"></label>
      <label class="form-group"><span class="form-label">AccessKey Secret</span><input class="form-input" :value="issued.access_key_secret" autocomplete="off" spellcheck="false" readonly @focus="$event.target.select()"></label>
    </div>
    <template #actions>
      <button v-if="mode !== 'issued'" class="btn" type="button" :disabled="busy" @click="goBack">{{ mode === 'list' ? '关闭' : '返回' }}</button>
      <button v-if="mode === 'form'" class="btn btn-primary" type="submit" form="oss-credential-form" :disabled="busy">预览权限</button>
      <button v-if="mode === 'preview'" class="btn btn-primary" type="button" :disabled="busy" @click="create">{{ busy ? '签发中…' : '确认签发' }}</button>
      <button v-if="mode === 'reminder'" class="btn btn-primary" type="submit" form="oss-rotation-reminder-form" :disabled="busy">保存提醒</button>
      <button v-if="mode === 'issued'" class="btn btn-primary" type="button" @click="clearIssued">完成</button>
    </template>
  </BaseModal>
  <ConfirmDialog :open="Boolean(confirm)" :title="confirmCopy.title" :message="confirmCopy.message"
    :confirm-text="confirmCopy.button" :confirm-tone="confirm?.key ? 'danger' : 'primary'" :busy="busy"
    @cancel="confirm = null" @confirm="applyKeyAction" />
  <ErrorNoticeModal :open="Boolean(error)" :message="error" teleport @close="error = ''" />
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import BaseModal from '../../components/BaseModal.vue'
import ConfirmDialog from '../../components/ConfirmDialog.vue'
import DataTable from '../../components/DataTable.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import TableActionCell from '../../components/TableActionCell.vue'
import { createOSSApplicationCredential, deleteOSSApplicationKey, disableOSSApplicationKey, getOSSApplicationCredentials, issueOSSApplicationKey, previewOSSApplicationCredential, setOSSRotationReminder } from '../../api/cloud-resources.js'

const props = defineProps({ bucket: { type: Object, required: true } })
const emit = defineEmits(['close'])
const { connection, name, region } = props.bucket
const mode = ref('list')
const busy = ref(false)
const loaded = ref(false)
const items = ref([])
const application = ref('')
const prefix = ref('')
const scope = ref(null)
const issued = shallowRef(null)
const confirm = ref(null)
const error = ref('')
const reminderItem = ref(null)
const reminderDays = ref(0)
const now = ref(Date.now())
const dayMs = 86400000
const deadlineFormatter = new Intl.DateTimeFormat('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' })
const actionCopy = {
  issue: { title: '签发访问密钥', button: '确认签发', message: '轮换时，应用验证新密钥后再停用旧密钥。' },
  disable: { title: '停用密钥', button: '确认停用', message: '请先确认应用已停止使用此密钥。停用后，使用它的请求将失败。' },
  delete: { title: '删除已停用密钥', button: '确认删除', message: '删除后密钥无法恢复，并会释放一个 RAM 密钥名额。请确认应用已切换。' },
}
const confirmCopy = computed(() => {
  const copy = actionCopy[confirm.value?.action ?? 'issue']
  return { ...copy, message: confirm.value?.key ? 'AccessKey ID ' + confirm.value.key.id + '。' + copy.message : copy.message }
})

function rotationDeadline(item, key) {
  if (!item.rotation_days || key.status !== 'active') return 0
  return Date.parse(key.created_at) + item.rotation_days * dayMs
}

function formatDeadline(deadline) {
  return deadlineFormatter.format(deadline)
}

function editReminder(item) {
  reminderItem.value = item
  reminderDays.value = item.rotation_days || 0
  mode.value = 'reminder'
}

async function saveReminder() {
  if (busy.value) return
  busy.value = true
  try {
    await setOSSRotationReminder(connection, name, reminderItem.value.id, reminderDays.value)
    mode.value = 'list'
    await load()
  } catch (cause) {
    error.value = cause.message
  } finally {
    busy.value = false
  }
}

const keyLabels = { active: '启用', inactive: '停用', deleted: '已删除' }

function stepLabel(item) {
  if (item.pending_issue) return '待核对签发结果'
  if (item.keys?.some(key => key.status === 'active')) return '已有启用密钥'
  if (item.steps.attached) return '已授权，待签发'
  if (item.steps.policy) return '待绑定 RAM 策略'
  if (item.steps.user) return '待创建 RAM 策略'
  return '待创建 RAM 用户'
}

function issueLabel(item) {
  if (item.pending_issue || !item.steps.attached || item.last_error) return '重试签发'
  return item.keys?.some(key => key.status === 'active') ? '轮换' : '签发'
}

async function load() {
  busy.value = true
  try {
    items.value = await getOSSApplicationCredentials(connection, name) || []
    loaded.value = true
  } catch (cause) {
    if (!error.value) error.value = cause.message
  } finally {
    busy.value = false
  }
}

async function preview() {
  if (busy.value) return
  busy.value = true
  try {
    scope.value = await previewOSSApplicationCredential(connection, name, region, { application: application.value, prefix: prefix.value })
    mode.value = 'preview'
  } catch (cause) {
    error.value = cause.message
  } finally {
    busy.value = false
  }
}

function showIssued(key, target) {
  issued.value = { ...key, bucket: name, region: target.region, prefix: target.prefix }
  mode.value = 'issued'
}

async function create() {
  if (busy.value) return
  busy.value = true
  const target = scope.value
  try {
    const { application, prefix, account_id, versioned } = target
    const key = await createOSSApplicationCredential(connection, name, region, { application, prefix, account_id, versioned })
    showIssued(key, target)
  } catch (cause) {
    error.value = cause.message
    mode.value = 'list'
    await load()
  } finally {
    busy.value = false
  }
}

async function applyKeyAction() {
  if (busy.value || !confirm.value) return
  busy.value = true
  const { item, key, action } = confirm.value
  let shouldReload = true
  try {
    if (action === 'delete') {
      await deleteOSSApplicationKey(connection, name, item.id, key.id)
    } else if (action === 'disable') {
      await disableOSSApplicationKey(connection, name, item.id, key.id)
    } else {
      showIssued(await issueOSSApplicationKey(connection, name, item.id), item)
      shouldReload = false
    }
  } catch (cause) {
    error.value = cause.message
  } finally {
    confirm.value = null
    if (shouldReload) await load()
    busy.value = false
  }
}

function clearIssued() {
  issued.value = null
  mode.value = 'list'
  load()
}

function goBack() {
  if (busy.value || error.value || confirm.value || mode.value === 'issued') return
  if (mode.value === 'preview') mode.value = 'form'
  else if (mode.value === 'form' || mode.value === 'reminder') mode.value = 'list'
  else emit('close')
}

let reminderTimer
onMounted(() => {
  load()
  reminderTimer = setInterval(() => { now.value = Date.now() }, 60000)
})
onUnmounted(() => clearInterval(reminderTimer))
</script>

<style scoped>
.credential-layout { display: grid; gap: var(--space-16); }
.credential-toolbar, .credential-key { display: flex; align-items: center; flex-wrap: wrap; gap: var(--space-8); }
.credential-toolbar { justify-content: space-between; }
.credential-deadline { flex-basis: 100%; }
.credential-key + .credential-key { margin-top: var(--space-8); }
.credential-wrap, .credential-note { overflow-wrap: anywhere; white-space: normal; }
.credential-note { margin: 0; font-size: 12px; }
.credential-details { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: var(--space-8) var(--space-16); margin: 0; }
.credential-details dt { color: var(--text-secondary); }
.credential-details dd { margin: 0; overflow-wrap: anywhere; }
</style>
