import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { getUnusedTemplateSecretKeys } from '../../api/applications.js'
import TemplateConfigurationEditor from './TemplateConfigurationEditor.vue'

const kubernetesAPI = vi.hoisted(() => ({
  getConfigMap: vi.fn(),
  inspectSecretKey: vi.fn(),
  updateConfigMap: vi.fn(),
  updateSecretKey: vi.fn(),
}))

vi.mock('../../api/applications.js', () => ({
  getUnusedTemplateSecretKeys: vi.fn(),
}))
vi.mock('../../api/kubernetes.js', () => ({
  createClusterKubernetesApi: vi.fn(() => kubernetesAPI),
}))

function editor(overrides = {}, props = {}) {
  const form = reactive({ config_items: [], secret_items: [], file_mounts: [], delete_secret_keys: [], ...overrides })
  const wrapper = mount(TemplateConfigurationEditor, { props: { form, ...props } })
  return { form, wrapper }
}
const addFile = wrapper => wrapper.findAll('button').find(button => button.text() === '添加文件').trigger('click')
const clickButton = (wrapper, label) => wrapper.findAll('button').find(button => button.text() === label).trigger('click')
const savedSecret = (key, file_only = true) => ({ key, original_key: key, value: '', enabled: true, file_only })
const secretMount = (key, mount_path) => ({ source_type: 'application_secret', key, mount_path })

async function removeFirstMount(wrapper) {
  await wrapper.find('.file-settings-button').trigger('click')
  await wrapper.find('[aria-label="移除配置文件"]').trigger('click')
}

describe('TemplateConfigurationEditor', () => {
  it('shows files in a flat list and edits only the selected file', async () => {
    const { wrapper, form } = editor({ config_items: [{ key: 'a.yaml', value: 'port: 80', file_only: true }, { key: 'b.yaml', value: 'port: 81', file_only: true }], file_mounts: ['a.yaml', 'b.yaml'].map(key => ({ source_type: 'application_config', key, mount_path: `/etc/app/${key}` })) })
    const files = wrapper.findAll('.configuration-file')
    expect(wrapper.find('details').exists()).toBe(false)
    expect(wrapper.find('[aria-label="文件名称"]').exists()).toBe(false)
    await files[0].get('[aria-label="编辑文件 a.yaml"]').trigger('click')
    await files[0].find('[aria-label="文件内容"]').setValue('port: 90')
    await clickButton(wrapper, '完成')
    expect(wrapper.find('[aria-label="文件内容"]').exists()).toBe(false)
    await files[1].get('[aria-label="编辑文件 b.yaml"]').trigger('click')
    expect(files[1].find('[aria-label="文件内容"]').element.value).toBe('port: 81')
    await clickButton(wrapper, '完成')
    await files[0].get('[aria-label="编辑文件 a.yaml"]').trigger('click')
    expect(files[0].find('[aria-label="文件名称"]').element.value).toBe('a.yaml')
    expect(files[0].find('[aria-label="文件内容"]').element.value).toBe('port: 90')
    expect(form.config_items[0].value).toBe('port: 90')
    wrapper.unmount()
  })

  it('hides database-binding variables from ordinary configuration while preserving them in the form', () => {
    const { form, wrapper } = editor({
      config_items: [
        { key: 'DATABASE_HOST', value: 'mysql.internal', enabled: true },
        { key: 'DATABASE_NAME', value: 'account_db', enabled: true },
        { key: 'APP_MODE', value: 'production', enabled: true },
      ],
      secret_items: [{ key: 'DATABASE_PASSWORD', original_key: 'DATABASE_PASSWORD', value: '', enabled: true }],
    }, { databasePrefix: 'DATABASE' })

    expect(wrapper.findAll('.environment-entry')).toHaveLength(1)
    expect(wrapper.find('.environment-entry input[aria-label="环境变量名称"]').element.value).toBe('APP_MODE')
    expect(wrapper.text()).toContain('数据库连接变量由数据库绑定提供')
    expect(form.config_items.map(item => item.key)).toEqual(['DATABASE_HOST', 'DATABASE_NAME', 'APP_MODE'])
    expect(form.secret_items.map(item => item.key)).toEqual(['DATABASE_PASSWORD'])
    wrapper.unmount()
  })

  it('moves an environment variable into encrypted storage when its source changes', async () => {
    const { form, wrapper } = editor({ config_items: [{ key: 'TOKEN', value: 'secret-value', enabled: true }] })
    await wrapper.find('.environment-entry select').setValue('application_secret')
    expect(form.config_items).toEqual([])
    expect(form.secret_items).toMatchObject([{ key: 'TOKEN', value: 'secret-value' }])
    wrapper.unmount()
  })

  it('reveals and edits a referenced Secret file through its source key', async () => {
    kubernetesAPI.inspectSecretKey.mockResolvedValue({ value: 'PUBLIC_URL=https://old.test\n' })
    kubernetesAPI.updateSecretKey.mockResolvedValue({})
    const { wrapper } = editor({
      file_mounts: [{ source_type: 'secret', source_name: 'runtime-secret', key: 'env', mount_path: '/app/secrets/env' }],
    }, { clusterId: 8, namespace: 'apps', secrets: [{ name: 'runtime-secret', type: 'Opaque', keys: ['env'] }] })

    kubernetesAPI.inspectSecretKey.mockClear()
    await wrapper.get('[aria-label="查看内容 env"]').trigger('click')
    expect(kubernetesAPI.inspectSecretKey).not.toHaveBeenCalled()
    await wrapper.findAll('button').find(button => button.text() === '查看 Secret 内容').trigger('click')
    await flushPromises()
    expect(kubernetesAPI.inspectSecretKey).toHaveBeenCalledWith('apps', 'runtime-secret', 'env', { cache: 'no-store' })
    await wrapper.get('#referenced-file-content').setValue('PUBLIC_URL=https://new.test\n')
    await wrapper.findAll('button').find(button => button.text() === '保存文件内容').trigger('click')
    await flushPromises()
    expect(kubernetesAPI.updateSecretKey).toHaveBeenCalledWith('apps', 'runtime-secret', 'env', 'PUBLIC_URL=https://new.test\n')
    expect(wrapper.find('#referenced-file-content').exists()).toBe(false)
    wrapper.unmount()
  })

  it('edits a referenced ConfigMap key while preserving the other data keys', async () => {
    kubernetesAPI.getConfigMap.mockResolvedValue({ data: { 'app.env': 'MODE=old\n', 'other.conf': 'keep' } })
    kubernetesAPI.updateConfigMap.mockResolvedValue({})
    const { wrapper } = editor({
      file_mounts: [{ source_type: 'configmap', source_name: 'app-config', key: 'app.env', mount_path: '/app/app.env' }],
    }, { clusterId: 8, namespace: 'apps', configmaps: [{ name: 'app-config', keys: ['app.env', 'other.conf'] }] })

    await wrapper.get('[aria-label="查看内容 app.env"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('#referenced-file-content').element.value).toBe('MODE=old\n')
    await wrapper.get('#referenced-file-content').setValue('MODE=new\n')
    await wrapper.findAll('button').find(button => button.text() === '保存文件内容').trigger('click')
    await flushPromises()
    expect(kubernetesAPI.updateConfigMap).toHaveBeenCalledWith('apps', 'app-config', { data: { 'app.env': 'MODE=new\n', 'other.conf': 'keep' } })
    wrapper.unmount()
  })

  it('keeps multiple new files distinct and removes unused inline contents', async () => {
    const { form, wrapper } = editor()
    await addFile(wrapper)
    await addFile(wrapper)
    const files = wrapper.findAll('.configuration-file')
    await files[1].find('[aria-label="文件名称"]').setValue('second.yaml')
    await files[1].find('[aria-label="文件内容"]').setValue('second')
    await files[0].find('.file-settings-button').trigger('click')
    await files[0].find('[aria-label="文件名称"]').setValue('first.yaml')
    await files[0].find('[aria-label="文件内容"]').setValue('first')
    expect(form.config_items.map(item => [item.key, item.value, item.file_only])).toEqual([['first.yaml', 'first', true], ['second.yaml', 'second', true]])
    expect(wrapper.findAll('.environment-entry')).toHaveLength(0)
    await files[0].find('[aria-label="移除配置文件"]').trigger('click')
    expect(form.config_items.map(item => item.key)).toEqual(['second.yaml'])
    expect(form.file_mounts.map(item => item.key)).toEqual(['second.yaml'])
    wrapper.unmount()
  })

  it('moves an inline file into sensitive storage without losing its content or path', async () => {
    const { form, wrapper } = editor()
    await addFile(wrapper)
    await wrapper.find('[aria-label="文件名称"]').setValue('env')
    await wrapper.find('[aria-label="文件内容"]').setValue('MYSQL_DSN=example')
    await wrapper.find('[aria-label="文件挂载路径"]').setValue('/app/secrets/env')
    await wrapper.find('[aria-label="文件来源类型"].select-menu-native').setValue('application_secret')
    expect(form.config_items).toEqual([])
    expect(form.secret_items).toMatchObject([{ key: 'env', value: 'MYSQL_DSN=example', file_only: true }])
    expect(form.file_mounts).toMatchObject([{ source_type: 'application_secret', key: 'env', mount_path: '/app/secrets/env' }])
    await wrapper.find('[aria-label="同时注入环境变量"]').setValue(true)
    expect(form.secret_items[0].file_only).toBe(false)
    wrapper.unmount()
  })

  it('preserves saved sensitive contents and legacy environment injection', async () => {
    const { form, wrapper } = editor({ secret_items: [{ key: 'env', value: '', original_key: 'env', enabled: true, file_only: false }], file_mounts: [{ source_type: 'application_secret', key: 'env', source_name: '', mount_path: '/app/secrets/env' }] })
    await wrapper.find('.file-settings-button').trigger('click')
    expect(wrapper.find('[aria-label="文件内容"]').attributes('placeholder')).toContain('留空保留原值')
    expect(wrapper.find('[aria-label="同时注入环境变量"]').element.checked).toBe(true)
    await wrapper.find('[aria-label="文件来源类型"].select-menu-native').setValue('application_config')
    expect(wrapper.emitted('error')[0][0]).toContain('重新填写内容')
    expect(form.file_mounts[0].source_type).toBe('application_secret')
    expect(form.secret_items[0].original_key).toBe('env')
    wrapper.unmount()
  })

  it('renames shared file keys together and retains legacy variables when unmounting', async () => {
    const { form, wrapper } = editor({ config_items: [{ key: 'config.yaml', value: 'port: 80', enabled: true, file_only: false }], file_mounts: ['/first/config.yaml', '/second/config.yaml'].map(mount_path => ({ source_type: 'application_config', key: 'config.yaml', mount_path })) })
    await wrapper.find('.file-settings-button').trigger('click')
    await wrapper.find('[aria-label="文件名称"]').setValue('app.yaml')
    expect(form.file_mounts.map(file => file.key)).toEqual(['app.yaml', 'app.yaml'])
    await wrapper.find('[aria-label="移除配置文件"]').trigger('click')
    await wrapper.find('.file-settings-button').trigger('click')
    await wrapper.find('[aria-label="移除配置文件"]').trigger('click')
    expect(form.config_items).toMatchObject([{ key: 'app.yaml', value: 'port: 80', file_only: false }])
    expect(wrapper.findAll('.environment-entry')).toHaveLength(1)
    wrapper.unmount()
  })

  it('does not overwrite another entry when changing storage', async () => {
    const { form, wrapper } = editor({ secret_items: [{ key: 'env', value: '', original_key: 'env', enabled: true }] })
    await addFile(wrapper)
    await wrapper.find('[aria-label="文件名称"]').setValue('env')
    await wrapper.find('[aria-label="文件来源类型"].select-menu-native').setValue('application_secret')
    expect(wrapper.emitted('error')[0][0]).toContain('同名配置')
    expect(form.file_mounts[0].source_type).toBe('application_config')
    expect(form.secret_items).toHaveLength(1)
    wrapper.unmount()
  })

  it.each(['保留值', '删除值'])('confirms the last reference with %s', async choice => {
    const key = 'client-secret'
    const { form, wrapper } = editor({
      secret_items: [savedSecret(key), savedSecret('MYSQL_DSN', false)],
      file_mounts: [secretMount(key, '/a/key'), secretMount(key, '/b/key')],
    })
    await removeFirstMount(wrapper)
    expect(form.file_mounts.map(file => file.mount_path)).toEqual(['/b/key'])
    expect(form.delete_secret_keys).toEqual([])
    expect(wrapper.text()).not.toContain('移除敏感配置')

    await removeFirstMount(wrapper)
    expect(wrapper.text()).toContain('最后一个引用')
    await clickButton(wrapper, '取消')
    expect(form.file_mounts).toHaveLength(1)
    await removeFirstMount(wrapper)
    await clickButton(wrapper, choice)
    expect(form.file_mounts).toEqual([])
    expect(form.delete_secret_keys).toEqual(choice === '删除值' ? [key] : [])
    expect(form.secret_items.map(item => item.key)).toEqual(choice === '删除值' ? ['MYSQL_DSN'] : [key, 'MYSQL_DSN'])
    expect(form.secret_items.find(item => item.key === 'MYSQL_DSN').value).toBe('')
    expect(wrapper.findAll('.environment-entry')).toHaveLength(1)
    wrapper.unmount()
  })

  it('preserves the environment reference when removing the only mount', async () => {
    const { form, wrapper } = editor({
      secret_items: [savedSecret('credential', false)],
      file_mounts: [secretMount('credential', '/app/secret')],
    })
    await removeFirstMount(wrapper)
    expect(form.file_mounts).toEqual([])
    expect(form.secret_items).toEqual([savedSecret('credential', false)])
    expect(form.delete_secret_keys).toEqual([])
    expect(wrapper.findAll('.environment-entry')).toHaveLength(1)
    wrapper.unmount()
  })

  it('queues and deselects historical keys without editing valid saved values', async () => {
    getUnusedTemplateSecretKeys.mockResolvedValue({ revision: 3, unused_secret_keys: ['old-file', 'old-token', 'reused-key'] })
    const { form, wrapper } = editor({
      secret_items: [savedSecret('MYSQL_DSN', false), savedSecret('reused-key', false)],
    }, { applicationId: 1, templateId: 2, revision: 3 })

    await clickButton(wrapper, '清理无引用的敏感配置')
    await flushPromises()
    expect(getUnusedTemplateSecretKeys).toHaveBeenCalledWith(1, 2)
    expect(wrapper.findAll('input[type=checkbox][value]').map(input => input.element.value)).toEqual(['old-file', 'old-token'])
    await wrapper.find('input[value="old-token"]').setValue(true)
    await clickButton(wrapper, '确认清理选项')
    expect(form.delete_secret_keys).toEqual(['old-token'])
    expect(form.secret_items).toEqual([savedSecret('MYSQL_DSN', false), savedSecret('reused-key', false)])

    await clickButton(wrapper, '清理无引用的敏感配置')
    await flushPromises()
    expect(wrapper.find('input[value="old-token"]').element.checked).toBe(true)
    await wrapper.find('input[value="old-token"]').setValue(false)
    await clickButton(wrapper, '确认清理选项')
    expect(form.delete_secret_keys).toEqual([])
    wrapper.unmount()
  })

  it('rejects cleanup selections from a newer revision', async () => {
    getUnusedTemplateSecretKeys.mockResolvedValue({ revision: 4, unused_secret_keys: ['old-key'] })
    const { form, wrapper } = editor({}, { applicationId: 1, templateId: 2, revision: 3 })
    await clickButton(wrapper, '清理无引用的敏感配置')
    await flushPromises()
    expect(wrapper.emitted('error')?.[0]).toEqual(['模板已更新，请重新打开后清理'])
    expect(wrapper.find('input[value="old-key"]').exists()).toBe(false)
    expect(form.delete_secret_keys).toEqual([])
    wrapper.unmount()
  })
})
