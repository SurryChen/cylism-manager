<template>
  <BaseModal teleport :open="open" :title="product?.id ? section.title : projectMode ? '创建项目' : '创建产品'" size="large" :show-close="!busy" :close-on-overlay="!busy" :close-on-escape="!busy && !iconLookup.error.value && !iconError" @close="$emit('close')">
    <SectionTabsHeader :title="section.title" compact :tabs="[section]" :active-tab="tab" />
    <form :id="formID" @submit.prevent="submit">
      <fieldset :disabled="busy" class="product-editor-fields">
        <div v-if="tab === 'basics'" class="product-form-grid">
          <label class="form-group product-full-width"><span class="form-label">名称 *</span><input v-model.trim="form.name" class="form-input" maxlength="128" required :aria-label="projectMode ? '项目名称' : '产品名称'" /></label>
          <label v-if="projectMode" class="form-group product-full-width">
            <span class="form-label">项目英文名{{ product?.id ? '' : ' *' }}</span>
            <input
              v-model.trim="form.project_slug"
              class="form-input"
              aria-label="项目英文名"
              :required="!product?.id"
              maxlength="40"
              pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
              placeholder="例如 cylism-account"
              title="仅支持小写英文字母、数字和连字符，且不能以连字符开头或结尾，最长 40 位"
              :disabled="Boolean(product?.projects?.find(item => item.id === product.project_id)?.environments?.length)"
            />
            <span class="form-hint">用于生成部署环境的命名空间。</span>
          </label>
          <label class="form-group"><span class="form-label">阶段</span><SelectMenu v-model="form.stage" aria-label="产品阶段"><option v-for="item in stages" :key="item.id" :value="item.id">{{ item.label }}</option></SelectMenu></label>
          <div class="form-group product-full-width">
            <label :for="iconInputID" class="form-label">{{ iconLookupOpen ? '网站地址' : iconFile ? '图标文件' : '图标地址（可选）' }}</label>
            <div class="icon-input-row" :aria-busy="iconLookup.loading.value">
              <div class="icon-address">
                <img v-if="iconPreview && !iconLookupOpen" :src="iconPreview" alt="图标预览" class="icon-preview" referrerpolicy="no-referrer" />
                <input :id="iconInputID" ref="iconInput" v-model.trim="iconInputValue" class="form-input" :type="iconLookupOpen || iconFile ? 'text' : 'url'" inputmode="url" :placeholder="iconLookupOpen ? '例如 example.com' : 'https://'" :readonly="Boolean(iconFile)" :disabled="iconLookup.loading.value" @keydown.enter="onIconInputEnter" />
              </div>
              <div class="icon-actions">
                <template v-if="iconLookupOpen">
                  <button type="button" class="btn" :disabled="!websiteAddress || iconLookup.loading.value" @click="fetchIcon">{{ iconLookup.loading.value ? '获取中…' : '获取图标' }}</button>
                  <button type="button" class="icon-button" title="取消获取图标" aria-label="取消获取图标" @click="setIconLookupMode(false)"><X :size="15" aria-hidden="true" /></button>
                </template>
                <template v-else>
                  <input ref="fileInput" type="file" accept="image/png,image/jpeg" hidden @change="selectIcon" />
                  <button v-if="!iconFile" type="button" class="icon-button" title="从网址获取" aria-label="从网址获取" @click="setIconLookupMode(true)"><Globe :size="15" aria-hidden="true" /></button>
                  <button type="button" class="icon-button" title="上传图标" aria-label="上传图标" @click="fileInput?.click()"><Upload :size="15" aria-hidden="true" /></button>
                  <button v-if="!iconFile && iconURL" type="button" class="icon-button" title="复制直链" aria-label="复制直链" @click="copyIconURL"><Copy :size="15" aria-hidden="true" /></button>
                  <button v-if="iconFile || form.icon_url" type="button" class="icon-button" :title="iconFile ? '取消选图' : '移除图标'" :aria-label="iconFile ? '取消选图' : '移除图标'" @click="clearIcon"><X :size="15" aria-hidden="true" /></button>
                </template>
              </div>
            </div>
            <p v-if="iconFile && !iconLookupOpen" class="icon-note product-muted">支持 2 MiB 以内的 PNG 或 JPEG，宽高各不超过 1024 像素。保存后可通过直链公开访问。</p>
          </div>
          <label v-if="projectMode" class="product-full-width product-muted"><input v-model="form.platform_linked" type="checkbox" aria-label="关联当前管理平台" /> 关联当前管理平台的发布记录（管理 Cylism Manager 自身时使用）</label>
          <label class="form-group product-full-width"><span class="form-label">简介</span><textarea v-model="form.summary" class="form-input" maxlength="1024" /></label>
        </div>
        <template v-else-if="tab === 'links'">
          <EmptyState v-if="!form.links.length" message="还没有资料链接" />
          <div v-for="(link, index) in form.links" :key="index" class="product-editor-row">
            <div class="product-actions"><span class="product-muted">资料 {{ index + 1 }}</span><button class="icon-button" type="button" title="移除资料链接" aria-label="移除资料链接" @click="form.links.splice(index, 1)"><Trash2 :size="15" /></button></div>
            <div class="product-form-grid">
              <label class="form-group"><span class="form-label">类型</span><SelectMenu v-model="link.kind" aria-label="资料类型"><option v-for="kind in linkKinds" :key="kind.id" :value="kind.id">{{ kind.label }}</option></SelectMenu></label>
              <label class="form-group"><span class="form-label">名称</span><input v-model="link.label" class="form-input" maxlength="128" placeholder="例如：客户端仓库" /></label>
              <label class="form-group product-full-width"><span class="form-label">链接 *</span><input v-model.trim="link.url" class="form-input" type="url" required placeholder="https://" /></label>
            </div>
          </div>
          <button class="btn btn-sm product-section-gap" type="button" :disabled="form.links.length >= 30" @click="form.links.push({ kind: 'repository', label: '', url: '' })">添加资料链接</button>
        </template>
        <template v-else-if="tab === 'channels'">
          <p class="product-muted channel-intro">添加一次，发行时直接选择。版本和审核进度随发行记录更新。</p>
          <EmptyState v-if="!form.channels.length" message="暂无发行渠道" />
          <div v-for="(channel, index) in form.channels" :key="channel" class="product-editor-row channel-editor-row">
            <div class="product-actions channel-heading">
              <div class="channel-heading-label">
                <strong>{{ labelFor(platforms, channel.platform) }}</strong>
                <span v-if="channel.name && channel.name !== labelFor(platforms, channel.platform)" class="cell-secondary">{{ channel.name }}</span>
                <span v-if="channel.id" class="badge" :class="channelClass(channel.publish_status)">{{ labelFor(channelStatuses, channel.publish_status) }}</span>
                <span v-if="channel.online_version" class="cell-secondary">线上 {{ channel.online_version }}</span>
                <span v-if="channel.pending_version" class="cell-secondary">待发布 {{ channel.pending_version }}</span>
              </div>
              <button class="icon-button" type="button" title="移除发行渠道" aria-label="移除发行渠道" @click="form.channels.splice(index, 1)"><Trash2 :size="15" /></button>
            </div>
            <div class="product-form-grid">
              <label class="form-group"><span class="form-label">发行渠道</span><SelectMenu v-model="channel.platform" aria-label="发行平台"><option v-for="item in platforms" :key="item.id" :value="item.id">{{ item.label }}</option></SelectMenu></label>
              <label class="form-group"><span class="form-label">备注名称（可选）</span><input v-model.trim="channel.name" class="form-input" aria-label="渠道名称" maxlength="128" placeholder="用于区分同一平台的不同入口" /></label>
              <label class="form-group product-full-width"><span class="form-label">访问或商店链接（可选）</span><input v-model.trim="channel.public_url" class="form-input" aria-label="访问或商店链接" type="url" placeholder="https://" /></label>
              <label v-if="product?.release_units?.length" class="form-group product-full-width">
                <span class="form-label">发布端</span>
                <SelectMenu :model-value="channel.release_unit_id ?? ''" aria-label="渠道发布端" @update:model-value="channel.release_unit_id = $event === '' ? null : Number($event)">
                  <option value="">不限发布端</option>
                  <option :value="0">项目默认</option>
                  <option v-for="unit in product.release_units" :key="unit.id" :value="unit.id">{{ unit.name }}</option>
                </SelectMenu>
              </label>
            </div>
            <details class="channel-options">
              <summary>更多设置<ChevronDown :size="14" aria-hidden="true" /></summary>
              <div class="product-form-grid">
                <label class="form-group"><span class="form-label">平台应用标识（可选）</span><input v-model.trim="channel.app_identifier" class="form-input" aria-label="平台应用标识" maxlength="256" placeholder="App ID / 包名 / Bundle ID" /></label>
                <label class="form-group"><span class="form-label">管理后台链接（可选）</span><input v-model.trim="channel.admin_url" class="form-input" aria-label="管理后台链接" type="url" placeholder="https://" @invalid="$event.target.closest('details').open = true" /></label>
                <label class="form-group product-full-width"><span class="form-label">备注（可选）</span><textarea v-model="channel.notes" class="form-input" aria-label="渠道备注" maxlength="1024" rows="2" /></label>
                <label class="product-full-width product-muted"><input type="checkbox" :checked="channel.publish_status === 'paused'" aria-label="暂停发行" @change="setChannelPaused(channel, $event.target.checked)" /> 暂停发行</label>
              </div>
            </details>
          </div>
          <button class="btn btn-sm product-section-gap" type="button" :disabled="form.channels.length >= 30" @click="addChannel"><Plus :size="15" aria-hidden="true" />添加渠道</button>
          <p v-if="product?.channels?.length" class="product-muted channel-footnote">有发行记录的渠道可在「更多设置」中暂停，历史记录会保留。</p>
        </template>
        <template v-else-if="tab === 'resources'">
          <p class="product-muted">可不关联运维资源。项目中的环境和应用入口沿用已有资料，修改关联不会改变部署。</p>
          <template v-if="options.platform || form.platform_linked">
            <h3 class="product-section-title">管理平台自身</h3>
            <div class="product-checklist"><label><input v-model="form.platform_linked" type="checkbox" aria-label="关联当前管理平台" />{{ options.platform?.name || 'Cylism Manager（当前管理平台）' }}</label></div>
            <p class="product-muted">关联后可在产品版本中选择平台更新记录；平台的发布与回滚仍在系统设置中操作。</p>
          </template>
          <h3 class="product-section-title">运维项目</h3>
          <div v-if="options.projects.length" class="product-checklist"><label v-for="item in options.projects" :key="item.id"><input v-model="form.project_ids" type="checkbox" :value="item.id" />{{ item.name }}</label></div>
          <EmptyState v-else message="暂无可关联的自有项目" />
          <h3 class="product-section-title product-section-gap">指定部署组件（可选）</h3>
          <div v-if="options.applications.length" class="product-checklist"><label v-for="item in options.applications" :key="item.id"><input v-model="form.application_ids" type="checkbox" :value="item.id" />{{ projectName(item.project_id) }} / {{ item.name }} <span class="product-muted">环境 #{{ item.environment_id }}</span></label></div>
          <EmptyState v-else message="暂无可关联的部署组件" />
          <h3 class="product-section-title product-section-gap">数据库资源</h3>
          <p class="product-muted">数据库信息由关联项目或部署组件的数据库绑定自动汇总，无需在产品中重复填写。在数据库管理中登记或创建实例、配置业务连接并绑定应用后，总览会自动展示对应资源。</p>
          <router-link class="btn btn-sm" to="/cloud-services/databases" @click="$emit('close')">数据库管理</router-link>
        </template>
      </fieldset>
    </form>
    <template #actions><button class="btn" :disabled="busy" @click="$emit('close')">取消</button><button class="btn btn-primary" :disabled="busy || iconLookupOpen" type="submit" :form="formID">{{ busy ? '保存中...' : product?.id ? '保存' : projectMode ? '创建项目' : '创建产品' }}</button></template>
  </BaseModal>
  <ErrorNoticeModal teleport :open="Boolean(iconLookup.error.value)" title="图标获取失败" :message="iconLookup.error.value?.message || ''" @close="iconLookup.error.value = null" />
  <ErrorNoticeModal teleport :open="Boolean(iconError)" :message="iconError" @close="iconError = ''" />
</template>

<script setup>
import { computed, nextTick, ref, useId, watch } from 'vue'
import { ChevronDown, Copy, Globe, Plus, Trash2, Upload, X } from 'lucide-vue-next'
import BaseModal from '../../components/BaseModal.vue'
import EmptyState from '../../components/EmptyState.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import SectionTabsHeader from '../../components/SectionTabsHeader.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import { discoverWebsiteIcon } from '../../api/products.js'
import { useAsyncResource } from '../../composables/useAsyncResource.js'
import { editableProduct, webURL, stages, platforms, channelStatuses, channelClass, labelFor, linkKinds } from './product-utils.js'

const props = defineProps({ projectMode: Boolean, open: Boolean, busy: Boolean, initialTab: { type: String, default: 'basics' }, product: { type: Object, default: null }, options: { type: Object, default: () => ({ projects: [], applications: [] }) } })
const emit = defineEmits(['close', 'save'])
const formID = `product-form-${useId()}`
const iconInputID = `${formID}-icon`
const form = ref(editableProduct())
const iconLookup = useAsyncResource(async ({ signal }, address) => {
  const site = webURL(address.includes('://') ? address : `https://${address}`)
  if (!site || /[\s\\]/.test(address)) throw new Error('请输入有效的网站地址，例如 https://example.com')
  site.hash = ''
  const result = await discoverWebsiteIcon(site.href, { signal })
  return result.url
})
const iconLookupOpen = ref(false)
const websiteAddress = ref('')
const discoveredIconURL = ref('')
const iconInput = ref(null)
const fileInput = ref(null)
const iconFile = ref(null)
const iconError = ref('')
const localIconPreview = ref('')
const iconURL = computed(() => webURL(form.value.icon_url)?.href)
const iconPreview = computed(() => localIconPreview.value || ([props.product?.icon_url, discoveredIconURL.value].includes(form.value.icon_url) ? iconURL.value : ''))
const iconInputValue = computed({
  get: () => {
    if (iconLookupOpen.value) return websiteAddress.value
    return iconFile.value?.name || form.value.icon_url
  },
  set(value) {
    if (iconLookupOpen.value) websiteAddress.value = value
    else form.value.icon_url = value
  },
})
watch(iconFile, (file, _, onCleanup) => {
  const url = file ? URL.createObjectURL(file) : ''
  localIconPreview.value = url
  if (url) onCleanup(() => URL.revokeObjectURL(url))
})
const tab = ref('basics')
const tabs = [{ id: 'basics', label: '基本信息', title: '编辑基本信息' }, { id: 'links', label: '资料链接', title: '管理资料链接' }, { id: 'channels', label: '发行渠道', title: '管理发行渠道' }, { id: 'resources', label: '资源关联', title: '管理资源关联' }]
const section = computed(() => tabs.find(item => item.id === tab.value))
watch(() => props.open, open => {
  iconLookup.cancel()
  iconLookup.error.value = null
  iconError.value = ''
  iconFile.value = null
  iconLookupOpen.value = false
  websiteAddress.value = ''
  discoveredIconURL.value = ''
  if (!open) return
  form.value = editableProduct(props.product || {})
  tab.value = tabs.some(item => item.id === props.initialTab) ? props.initialTab : 'basics'
  if (tab.value === 'channels' && !form.value.channels.length) addChannel()
}, { immediate: true })
function submit() {
  if (props.busy || iconLookupOpen.value) return
  emit('save', iconFile.value ? { ...form.value, icon_url: '', iconFile: iconFile.value } : form.value)
}
function selectIcon(event) {
  const file = event.target.files?.[0]
  event.target.value = ''
  if (!file) return
  if (file.size > 2 * 1024 * 1024 || !['image/png', 'image/jpeg'].includes(file.type)) {
    iconError.value = '请选择 2 MB 以内的 PNG 或 JPEG 图片'
    return
  }
  iconFile.value = file
}
function clearIcon() {
  if (iconFile.value) iconFile.value = null
  else form.value.icon_url = ''
}
async function copyIconURL() {
  try {
    await navigator.clipboard.writeText(iconURL.value)
  } catch {
    iconError.value = '复制失败，请手动复制图标地址'
  }
}
function setIconLookupMode(open) {
  if (!open) iconLookup.cancel()
  iconLookupOpen.value = open
  void nextTick(() => iconInput.value?.focus())
}
function onIconInputEnter(event) {
  if (!iconLookupOpen.value) return
  event.preventDefault()
  void fetchIcon()
}
async function fetchIcon() {
  if (!websiteAddress.value || iconLookup.loading.value || props.busy) return
  const url = await iconLookup.refresh(websiteAddress.value)
  if (!url || !props.open || !iconLookupOpen.value) return
  form.value.icon_url = url
  discoveredIconURL.value = url
  setIconLookupMode(false)
}
function addChannel() {
  if (form.value.channels.length >= 30) return
  form.value.channels.push({ platform: 'web', name: '', publish_status: 'draft', app_identifier: '', admin_url: '', public_url: '', online_version: '', pending_version: '', notes: '' })
}
function setChannelPaused(channel, paused) {
  const original = props.product?.channels?.find(item => item.id === channel.id)?.publish_status
  channel.publish_status = paused ? 'paused' : original && original !== 'paused' ? original : 'draft'
}
function projectName(id) { return props.options.projects.find(item => item.id === id)?.name || `项目 #${id}` }
</script>

<style scoped>
.product-editor-fields { min-width: 0; padding: 0; border: 0; margin: 0; }
.icon-input-row, .icon-address, .icon-actions { display: flex; align-items: center; gap: var(--space-8); }
.icon-input-row { flex-wrap: wrap; }
.icon-address { flex: 1 1 12rem; min-width: 0; }
.icon-address .form-input { min-width: 0; }
.icon-actions { flex: none; margin-inline-start: auto; white-space: nowrap; }
.icon-preview { flex: none; width: 34px; height: 34px; border-radius: var(--radius-control); object-fit: contain; }
.icon-note { margin: var(--space-4) 0 0; font-size: 12px; }
.channel-intro { margin: 0 0 var(--space-16); }
.channel-heading-label { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-8); min-width: 0; }
.channel-heading-label strong { overflow-wrap: anywhere; font-size: 13px; }
.channel-heading > .icon-button { flex-shrink: 0; }
.channel-options { margin-top: var(--space-16); }
.channel-options summary { display: flex; align-items: center; gap: var(--space-4); width: fit-content; color: var(--text-secondary); cursor: pointer; font-size: 12px; list-style: none; }
.channel-options summary::-webkit-details-marker { display: none; }
.channel-options[open] summary { margin-bottom: var(--space-16); }
.channel-options[open] summary svg { transform: rotate(180deg); }
.channel-options textarea { min-height: 64px; }
.channel-footnote { margin: var(--space-12) 0 0; font-size: 12px; }
</style>
