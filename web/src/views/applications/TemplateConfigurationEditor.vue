<template>
  <div class="template-configuration">
    <section class="configuration-section">
      <div class="configuration-heading">
        <h4>环境变量 <small v-if="environmentItems.length">{{ environmentItems.length }} 项</small></h4>
        <button type="button" class="btn btn-sm" @click="addVariable">添加变量</button>
      </div>
      <p v-if="databaseBindingKeys.size" class="form-hint configuration-hint">数据库连接变量由数据库绑定提供，请在「数据库连接与迁移」中管理。</p>
      <div v-if="environmentItems.length" class="environment-list">
        <div v-for="{ item, source } in environmentItems" :key="itemID(item)" class="environment-entry">
          <div class="environment-row">
            <input v-model.trim="item.key" class="form-input" required aria-label="环境变量名称" placeholder="例如 LOG_LEVEL" />
            <SelectMenu :model-value="source" aria-label="变量存储方式" @update:model-value="changeVariableSource(item, source, $event)"><option value="application_config">普通值</option><option value="application_secret">敏感值</option></SelectMenu>
            <button type="button" class="icon-button" title="变量设置" :aria-label="`变量设置 ${item.key}`" @click="variableSettings = item"><Settings2 :size="15" /></button>
            <button type="button" class="icon-button" title="移除环境变量" aria-label="移除环境变量" @click="removeVariable(item, source)"><Trash2 :size="15" /></button>
          </div>
          <SensitiveValueEditor v-if="source === 'application_secret'" :item="item" :application-id="applicationId" :template-id="templateId" :revision="revision" @error="emit('error', $event)" />
          <textarea v-else v-model="item.value" class="form-input configuration-value" rows="2" aria-label="环境变量值" placeholder="变量值"></textarea>
        </div>
      </div>
      <p v-else class="form-hint">尚未配置环境变量</p>
    </section>

    <section class="configuration-section configuration-file-section">
      <div class="configuration-heading">
        <h4>配置文件 <small v-if="form.file_mounts.length">{{ form.file_mounts.length }} 个文件</small></h4>
        <div class="file-actions">
          <slot name="file-actions" />
          <button type="button" class="btn btn-sm" @click="addFile">添加文件</button>
        </div>
      </div>
      <div v-if="form.file_mounts.length" class="configuration-files">
        <div v-for="file in form.file_mounts" :key="itemID(file)" class="configuration-file file-mount-row">
          <div class="file-row">
            <div class="file-summary">
              <div class="file-title"><strong>{{ file.key || '新配置文件' }}</strong><span class="badge">{{ file.source_type.includes('secret') ? 'Secret' : 'ConfigMap' }}</span></div>
              <small>{{ file.mount_path || '未填写挂载路径' }}</small>
            </div>
            <div class="file-actions">
              <button v-if="!isApplicationSource(file.source_type) && file.source_name && file.key" type="button" class="btn btn-sm" :aria-label="`查看内容 ${file.key}`" @click="openReferencedFile(file)">查看内容</button>
              <button v-if="isApplicationSource(file.source_type)" type="button" class="btn btn-sm file-settings-button" :aria-label="`编辑文件 ${file.key || '新配置文件'}`" @click="openFileEditor(file)">编辑</button>
              <button v-else type="button" class="icon-button file-settings-button" title="挂载设置" :aria-label="`挂载设置 ${file.key || '新配置文件'}`" @click="openFileEditor(file)"><Settings2 :size="15" /></button>
            </div>
          </div>
          <BaseModal :open="file.settings_open" :title="file.key ? `编辑配置文件 · ${file.key}` : '添加配置文件'" size="large" :close-on-escape="!pendingRemoval" @close="file.settings_open = false">
            <div class="file-fields">
            <div class="file-source-row"><SelectMenu :model-value="file.source_type" aria-label="文件来源类型" @update:model-value="changeFileSource(file, $event)"><option value="application_config">编写普通文件</option><option value="application_secret">编写敏感文件</option><option value="configmap">引用已有 ConfigMap</option><option value="secret">引用已有 Secret</option></SelectMenu><button type="button" class="icon-button" title="移除配置文件" aria-label="移除配置文件" @click="removeFile(file)"><Trash2 :size="15" /></button></div>
            <template v-if="isApplicationSource(file.source_type)">
              <div class="file-location-row">
                <label class="file-field"><span class="form-label">文件名称</span><input class="form-input" :value="file.key" required aria-label="文件名称" placeholder="例如 config.yaml" @input="renameFile(file, $event.target.value)" /></label>
                <label class="file-field"><span class="form-label">容器内文件路径</span><input v-model.trim="file.mount_path" class="form-input" required aria-label="文件挂载路径" placeholder="/etc/app/config.yaml" /></label>
              </div>
            </template>
            <template v-else>
              <label class="form-label">已有资源</label>
              <SelectMenu :model-value="file.source_name" aria-label="文件来源资源" required @update:model-value="changeFileResource(file, $event)"><option value="" disabled>选择资源</option><option v-for="resource in resourcesFor(file.source_type)" :key="resource.name" :value="resource.name">{{ resource.name }}</option></SelectMenu>
              <label class="form-label">资源 Key</label>
              <SelectMenu :model-value="file.key" aria-label="文件来源键" required @update:model-value="changeFileKey(file, $event)"><option value="" disabled>选择 Key</option><option v-for="key in keysFor(file)" :key="key" :value="key">{{ key }}</option></SelectMenu>
            </template>
            <template v-if="!isApplicationSource(file.source_type)"><label class="form-label">容器内文件路径</label><input v-model.trim="file.mount_path" class="form-input" required aria-label="文件挂载路径" placeholder="/etc/app/config.yaml" /></template>
            <div v-if="entryFor(file)" class="file-options"><label class="check-row"><input :checked="!entryFor(file).file_only" type="checkbox" aria-label="同时注入环境变量" @change="entryFor(file).file_only = !$event.target.checked" /> 同时注入环境变量</label><label class="check-row"><input v-model="entryFor(file).externally_managed" type="checkbox" /> 允许外部修改</label></div>
            <p class="form-hint file-location-hint">请使用独立配置目录，挂载会覆盖该目录中的原有文件。</p>
            <template v-if="isApplicationSource(file.source_type)">
              <SensitiveFileEditor v-if="file.source_type === 'application_secret' && entryFor(file)?.original_key && templateId" :key="entryFor(file).original_key" :item="entryFor(file)" :application-id="applicationId" :template-id="templateId" :revision="revision" @error="emit('error', $event)" />
              <template v-else-if="entryFor(file)"><label class="form-label file-content-label">文件内容</label><textarea v-model="entryFor(file).value" class="form-input configuration-value file-content" rows="5" aria-label="文件内容" :placeholder="file.source_type === 'application_secret' && entryFor(file).original_key ? '已保存敏感内容；留空保留原值' : '填写文件内容'"></textarea></template>
            </template>
            </div>
            <template #actions><button type="button" class="btn" @click="file.settings_open = false">完成</button></template>
          </BaseModal>
        </div>
      </div>
      <p v-else class="form-hint">尚未配置文件</p>
    </section>
    <slot />
    <div v-if="templateId" class="configuration-toolbar">
      <button type="button" class="btn btn-sm" :disabled="loadingUnused" @click="inspectUnused">清理无引用的敏感配置</button>
      <span v-if="deleteKeys.length" class="form-hint">已标记删除 {{ deleteKeys.length }} 项，保存模板后生效。</span>
    </div>
    <BaseModal :open="Boolean(variableSettings)" :title="variableSettings?.key ? `变量设置 · ${variableSettings.key}` : '变量设置'" size="small" @close="variableSettings = null">
      <template v-if="variableSettings">
        <label class="check-row"><input v-model="variableSettings.enabled" type="checkbox" /> 启用</label>
        <label class="check-row"><input v-model="variableSettings.externally_managed" type="checkbox" /> 允许外部修改</label>
      </template>
      <template #actions><button type="button" class="btn" @click="variableSettings = null">完成</button></template>
    </BaseModal>
    <BaseModal :open="Boolean(pendingRemoval)" title="移除敏感配置" size="small" @close="pendingRemoval = null">
      <p v-if="pendingRemoval">移除 {{ pendingRemoval.item.key }} 的最后一个引用。保存时是否同时删除加密值？</p>
      <p class="form-hint">{{ historyHint }}</p>
      <template #actions>
        <button type="button" class="btn" @click="pendingRemoval = null">取消</button>
        <button type="button" class="btn" @click="finishRemoval(false)">保留值</button>
        <button type="button" class="btn btn-danger" @click="finishRemoval(true)">删除值</button>
      </template>
    </BaseModal>
    <BaseModal :open="showUnused" title="清理无引用的敏感配置" size="medium" @close="showUnused = false">
      <p class="form-hint">{{ historyHint }}</p>
      <EmptyState v-if="!unusedKeys.length" message="没有无引用的敏感配置" />
      <label v-for="key in unusedKeys" :key="key" class="check-row">
        <input v-model="selectedUnused" type="checkbox" :value="key" /> <span>{{ key }} · 无环境变量或文件挂载引用</span>
      </label>
      <template #actions>
        <button type="button" class="btn" @click="showUnused = false">关闭</button>
        <button type="button" class="btn btn-danger" :disabled="!unusedKeys.length" @click="markUnusedForDeletion">确认清理选项</button>
      </template>
    </BaseModal>
    <BaseModal :open="Boolean(referencedFile)" :title="referencedFile ? `${referencedFile.source_type === 'secret' ? 'Secret' : 'ConfigMap'} · ${referencedFile.source_name}/${referencedFile.key}` : '配置文件内容'" size="large" @close="closeReferencedFile">
      <p class="form-hint">编辑会直接更新被引用资源。其他引用同一资源的工作负载也会使用新内容，应用进程若只在启动时读取配置，需要重新启动。</p>
      <p v-if="referencedFile?.source_type === 'secret' && !referencedSecretRevealed" class="form-hint">Secret 内容默认隐藏。点击查看后会记录审计日志。</p>
      <p v-if="referencedFile?.source_type === 'secret' && referencedSecretRevealed && !referencedSecretEditable" class="form-hint">此类 Secret 在 Manager 中仅支持查看。</p>
      <EmptyState v-if="referencedFileLoading" variant="loading" message="正在读取文件内容..." />
      <div v-else-if="referencedFile?.source_type === 'secret' && !referencedSecretRevealed" class="referenced-secret-reveal"><button type="button" class="btn btn-sm" :disabled="referencedFileLoading" @click="revealReferencedSecret">查看 Secret 内容</button></div>
      <div v-else-if="referencedSecretRevealed || referencedFileData" class="form-group"><label class="form-label" for="referenced-file-content">文件内容</label><textarea id="referenced-file-content" v-model="referencedFileContent" class="form-input configuration-value" rows="12" spellcheck="false" :readonly="!referencedFileEditable" :disabled="referencedFileSaving" /></div>
      <p v-if="referencedFileError" class="referenced-file-error" role="alert">{{ referencedFileError }}</p>
      <template #actions><button type="button" class="btn" :disabled="referencedFileSaving" @click="closeReferencedFile">关闭</button><button v-if="referencedFileEditable" type="button" class="btn btn-primary" :disabled="referencedFileSaving || referencedFileLoading" @click="saveReferencedFile">{{ referencedFileSaving ? '保存中...' : '保存文件内容' }}</button></template>
    </BaseModal>
  </div>
</template>

<script setup>
import { computed, ref, toRaw } from 'vue'
import { databaseBindingKeys as keysForDatabaseBinding } from './databaseBindings.js'
import { Settings2, Trash2 } from 'lucide-vue-next'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import { createClusterKubernetesApi } from '../../api/kubernetes.js'
import SensitiveFileEditor from './SensitiveFileEditor.vue'
import SensitiveValueEditor from './SensitiveValueEditor.vue'
import { getUnusedTemplateSecretKeys } from '../../api/applications.js'

const props = defineProps({ form: { type: Object, required: true }, configmaps: { type: Array, default: () => [] }, secrets: { type: Array, default: () => [] }, applicationId: { type: [String, Number], default: '' }, applicationName: { type: String, default: '' }, templateId: { type: [String, Number], default: '' }, revision: { type: Number, default: 0 }, databasePrefix: { type: String, default: '' }, databaseBindings: { type: Array, default: () => [] }, clusterId: { type: [String, Number], default: '' }, namespace: { type: String, default: '' } })
const emit = defineEmits(['error'])
const historyHint = '保存后仅清理当前模板中的值。历史发布仍保留脱敏的键名，依赖该值的旧发布可能无法重试或回滚。'
const pendingRemoval = ref(null)
const loadingUnused = ref(false)
const showUnused = ref(false)
const unusedKeys = ref([])
const selectedUnused = ref([])
const deleteKeys = computed(() => props.form.delete_secret_keys || [])
const variableSettings = ref(null)
const referencedFile = ref(null)
const referencedSecretEditable = computed(() => props.secrets.find(item => item.name === referencedFile.value?.source_name)?.type === 'Opaque')
const referencedFileContent = ref('')
const referencedFileData = ref(null)
const referencedFileLoading = ref(false)
const referencedFileSaving = ref(false)
const referencedFileError = ref('')
const referencedSecretRevealed = ref(false)
const referencedFileEditable = computed(() => referencedFile.value?.source_type === 'secret'
  ? referencedSecretRevealed.value && referencedSecretEditable.value
  : Boolean(referencedFileData.value))
let nextItemID = 0
const itemIDs = new WeakMap()
function itemID(item) {
  const key = toRaw(item)
  if (!itemIDs.has(key)) itemIDs.set(key, ++nextItemID)
  return itemIDs.get(key)
}
const isApplicationSource = source => source === 'application_config' || source === 'application_secret'
const itemsFor = source => source === 'application_secret' ? props.form.secret_items : props.form.config_items
const entryFor = file => isApplicationSource(file.source_type) ? (itemsFor(file.source_type).find(item => item === file.entry) || itemsFor(file.source_type).find(item => item.key === file.key)) : null
const resourcesFor = source => source === 'secret' ? props.secrets : props.configmaps
const keysFor = file => resourcesFor(file.source_type).find(resource => resource.name === file.source_name)?.keys || []
const databaseBindingKeys = computed(() => new Set([...props.databaseBindings, ...(props.databasePrefix ? [{ prefix: props.databasePrefix }] : [])].flatMap(keysForDatabaseBinding)))
const environmentItems = computed(() => ['application_config', 'application_secret'].flatMap(source => itemsFor(source).filter(item => !databaseBindingKeys.value.has(item.key) && (source !== 'application_secret' || !item.file_only) && !props.form.file_mounts.some(file => file.source_type === source && entryFor(file) === item)).map(item => ({ item, source }))))

function referencesSecret(file, key) {
  return file.key === key && (file.source_type === 'application_secret' || (file.source_type === 'secret' && file.source_name === `${props.applicationName}-secret`))
}
function queueDeletion(key) { props.form.delete_secret_keys = [...new Set([...deleteKeys.value, key])] }
function removeVariable(item, source) {
  if (source !== 'application_secret' || !item.original_key) { removeItem(item, source); return }
  if (props.form.file_mounts.some(file => referencesSecret(file, item.key))) { item.file_only = true; return }
  pendingRemoval.value = { item, apply: () => { item.file_only = true } }
}
function finishRemoval(deleteValue) {
  const { item, apply } = pendingRemoval.value
  pendingRemoval.value = null
  apply()
  if (deleteValue) {
    removeItem(item, 'application_secret')
    queueDeletion(item.original_key)
  }
}
async function inspectUnused() {
  const form = props.form
  loadingUnused.value = true
  try {
    const template = await getUnusedTemplateSecretKeys(props.applicationId, props.templateId)
    if (props.form !== form) return
    if (template.revision !== props.revision) throw new Error('模板已更新，请重新打开后清理')
    unusedKeys.value = (template.unused_secret_keys || []).filter(key => deleteKeys.value.includes(key) ||
      (!form.secret_items.some(item => item.key === key && (!item.file_only || item.value)) &&
       !form.file_mounts.some(file => referencesSecret(file, key))))
    selectedUnused.value = unusedKeys.value.filter(key => deleteKeys.value.includes(key))
    showUnused.value = true
  } catch (error) {
    if (props.form === form) emit('error', error.message || '读取无引用的敏感配置失败')
  } finally {
    loadingUnused.value = false
  }
}
function markUnusedForDeletion() {
  props.form.delete_secret_keys = [...deleteKeys.value.filter(key => !unusedKeys.value.includes(key)), ...selectedUnused.value]
  showUnused.value = false
}

async function openReferencedFile(file) {
  if (!props.clusterId || !props.namespace) { emit('error', '应用没有可用的集群或命名空间'); return }
  closeReferencedFile()
  referencedFile.value = { ...file }
  const openedFile = referencedFile.value
  if (file.source_type === 'secret') return
  referencedFileLoading.value = true
  try {
    const resource = await createClusterKubernetesApi(props.clusterId).getConfigMap(props.namespace, file.source_name)
    if (referencedFile.value !== openedFile) return
    if (!Object.hasOwn(resource?.data || {}, file.key)) throw new Error('ConfigMap 中不存在此 Key')
    referencedFileData.value = resource.data
    referencedFileContent.value = resource.data[file.key]
  } catch (error) {
    if (referencedFile.value === openedFile) referencedFileError.value = error.message || '读取 ConfigMap 内容失败'
  } finally {
    if (referencedFile.value === openedFile) referencedFileLoading.value = false
  }
}

async function revealReferencedSecret() {
  const file = referencedFile.value
  if (!file || referencedFileLoading.value) return
  referencedFileLoading.value = true
  referencedFileError.value = ''
  try {
    const { inspectSecretKey } = createClusterKubernetesApi(props.clusterId)
    const result = await inspectSecretKey(props.namespace, file.source_name, file.key, { cache: 'no-store' })
    if (referencedFile.value !== file) return
    referencedFileContent.value = result.value
    referencedSecretRevealed.value = true
  } catch (error) {
    if (referencedFile.value === file) referencedFileError.value = error.message || '读取 Secret 内容失败'
  } finally {
    if (referencedFile.value === file) referencedFileLoading.value = false
  }
}

async function saveReferencedFile() {
  if (!referencedFile.value || referencedFileSaving.value || !referencedFileEditable.value) return
  referencedFileSaving.value = true
  referencedFileError.value = ''
  try {
    const api = createClusterKubernetesApi(props.clusterId)
    if (referencedFile.value.source_type === 'secret') {
      await api.updateSecretKey(props.namespace, referencedFile.value.source_name, referencedFile.value.key, referencedFileContent.value)
    } else {
      await api.updateConfigMap(props.namespace, referencedFile.value.source_name, { data: { ...referencedFileData.value, [referencedFile.value.key]: referencedFileContent.value } })
    }
    referencedFileSaving.value = false
    closeReferencedFile()
  } catch (error) {
    referencedFileError.value = error.message || '保存配置文件失败'
  } finally {
    referencedFileSaving.value = false
  }
}

function closeReferencedFile() {
  if (referencedFileSaving.value) return
  referencedFile.value = null
  referencedFileContent.value = ''
  referencedFileData.value = null
  referencedFileLoading.value = false
  referencedFileError.value = ''
  referencedSecretRevealed.value = false
}

function newItem(fileOnly = false) { return { key: '', value: '', enabled: true, externally_managed: false, file_only: fileOnly } }
function openFileEditor(file) {
  for (const mount of props.form.file_mounts) mount.settings_open = mount === file
}
function addVariable() { props.form.config_items.push(newItem()) }
function removeItem(item, source) { const items = itemsFor(source); const index = items.indexOf(item); if (index !== -1) items.splice(index, 1) }
function changeVariableSource(item, source, next) {
  if (source === next) return
  if (item.key && itemsFor(next).some(other => other.key === item.key)) { emit('error', '目标存储中已存在同名配置，请先修改名称'); return }
  if (source === 'application_secret' && item.original_key && !item.value) { emit('error', '敏感值不会读取为普通值，请重新填写内容后再切换存储方式'); return }
  removeItem(item, source)
  itemsFor(next).push({ ...item, original_key: undefined })
}
function addFile() {
  const entry = newItem(true)
  props.form.config_items.push(entry)
  // Keep the reference to distinguish a new empty file from other empty entries.
  const stored = props.form.config_items.at(-1)
  const file = { source_type: 'application_config', source_name: '', key: '', mount_path: '', entry: stored }
  props.form.file_mounts.push(file)
  openFileEditor(props.form.file_mounts.at(-1))
}
function removeUnusedFileEntry(item, source) {
  if (source === 'application_secret' && item?.original_key) return
  if (item?.file_only && !props.form.file_mounts.some(file => file.source_type === source && entryFor(file) === item)) removeItem(item, source)
}
function changeMountReference(file, apply) {
  const secret = props.form.secret_items.find(item => referencesSecret(file, item.key))
  if (secret?.original_key && secret.file_only && !props.form.file_mounts.some(other => other !== file && referencesSecret(other, secret.key))) {
    pendingRemoval.value = { item: secret, apply }
  } else {
    apply()
  }
}
function removeFile(file) {
  changeMountReference(file, () => {
    const item = entryFor(file)
    props.form.file_mounts.splice(props.form.file_mounts.indexOf(file), 1)
    removeUnusedFileEntry(item, file.source_type)
  })
}
function changeFileResource(file, name) {
  if (file.source_name === name) return
  changeMountReference(file, () => {
    file.source_name = name
    file.key = ''
  })
}
function changeFileKey(file, key) {
  if (file.key === key) return
  changeMountReference(file, () => { file.key = key })
}
function renameFile(file, key) {
  const item = entryFor(file)
  if (item) {
    for (const mount of props.form.file_mounts) { if (mount.source_type === file.source_type && entryFor(mount) === item) mount.key = key }
    item.key = key
    file.entry = item
  } else {
    const existing = itemsFor(file.source_type).find(candidate => candidate.key === key)
    const next = existing || { ...newItem(true), key }
    if (!existing) itemsFor(file.source_type).push(next)
    file.entry = itemsFor(file.source_type).find(candidate => candidate === next || candidate.key === key)
  }
  file.key = key
}
function changeFileSource(file, next) {
  if (file.source_type === next) return
  const source = file.source_type
  const previous = entryFor(file)
  if (isApplicationSource(next) && file.key && itemsFor(next).some(item => item.key === file.key)) { emit('error', '目标存储中已存在同名配置，请先修改文件名称'); return }
  if (previous?.original_key && source === 'application_secret' && next === 'application_config' && !previous.value) { emit('error', '敏感文件不会读取为普通文件，请重新填写内容后再切换存储方式'); return }
  changeMountReference(file, () => {
    file.source_type = next
    file.source_name = ''
    file.entry = null
    if (isApplicationSource(next)) {
      const item = { ...newItem(true), key: previous?.key || '', value: previous?.value || '' }
      itemsFor(next).push(item)
      file.entry = itemsFor(next).at(-1)
      file.key = item.key
    } else file.key = ''
    removeUnusedFileEntry(previous, source)
  })
}
</script>

<style scoped>
.configuration-section{border-bottom:1px solid var(--border-muted);padding:var(--space-12) 0}
.configuration-section:first-child{padding-top:0}
.configuration-heading{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:var(--space-8);margin-bottom:var(--space-8)}
.configuration-heading h4{margin:0;color:var(--text-primary);font-size:13px}
.configuration-heading small{margin-left:6px;color:var(--text-muted);font-size:11px;font-weight:400}
.configuration-hint{margin-bottom:var(--space-8)}
.configuration-toolbar{display:flex;align-items:center;justify-content:space-between;gap:var(--space-12);margin:var(--space-12) 0}
.configuration-toolbar>.btn{flex:none}
.form-hint{margin:0;color:var(--text-secondary);font-size:12px;line-height:1.6}
.environment-list{display:grid;gap:var(--space-12)}
.environment-entry{padding-bottom:var(--space-12);border-bottom:1px solid var(--border-muted)}
.environment-entry:last-child{border-bottom:0;padding-bottom:0}
.environment-row{display:grid;grid-template-columns:minmax(0,1fr) 110px repeat(2,34px);gap:8px;margin-bottom:8px;align-items:center}
.configuration-value{font-family:var(--font-mono);font-size:12px;resize:vertical}
.file-options{display:flex;flex-wrap:wrap;gap:0 var(--space-16)}
.check-row{display:flex;align-items:center;gap:8px;margin:12px 0;font-size:12px}
.configuration-file + .configuration-file{border-top:1px solid var(--border-muted)}
.file-row{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:8px;padding:8px 0}
.file-actions{display:flex;align-items:center;flex-wrap:wrap;gap:8px}
.file-title{display:flex;align-items:center;gap:8px}
.file-title strong{font-size:13px;font-weight:600}
.file-title .badge{font-size:10px;font-weight:400}
.file-settings-button.icon-button{background:transparent;border-color:transparent}
.file-location-hint{margin:var(--space-8) 0 var(--space-12)}
.file-content-label{display:block;color:var(--text-secondary);font-size:11px;margin-bottom:8px}
.file-summary{display:grid;gap:4px;min-width:0;flex:1;font-size:12px}
.file-summary strong,.file-summary small{overflow-wrap:anywhere}
.file-summary small{color:var(--text-secondary);font-weight:400;font-size:11px}
.referenced-secret-reveal{padding:8px 0}.referenced-file-error{margin:8px 0 0;color:var(--danger);font-size:12px}
.file-fields>.form-label{display:block;margin:12px 0 6px}
.file-location-row{display:grid;grid-template-columns:1fr 1fr;gap:var(--space-12);margin-top:var(--space-12)}
.file-field{display:grid;gap:6px;min-width:0}
.file-source-row{display:flex;align-items:center;gap:8px}
.file-source-row>.select-menu{flex:1;min-width:0}
@media(max-width:640px){.file-location-row{grid-template-columns:1fr}.configuration-toolbar{align-items:flex-start}.environment-row{grid-template-columns:minmax(0,1fr) 90px repeat(2,34px)}}
</style>
