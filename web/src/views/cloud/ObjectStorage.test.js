import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ObjectStorage from './ObjectStorage.vue'

const cloud = vi.hoisted(() => ({
  createCloudContainer: vi.fn(),
  deleteCloudContainer: vi.fn(),
  deleteCloudObject: vi.fn(),
  getCloudConnections: vi.fn(),
  getCloudBucketPublicAccess: vi.fn(),
  getCloudContainers: vi.fn(),
  getCloudContainerCORS: vi.fn(),
  getCloudObjects: vi.fn(),
  updateCloudContainer: vi.fn(),
  updateCloudContainerCORS: vi.fn(),
  setCloudBucketPublicAccess: vi.fn(),
  uploadCloudObject: vi.fn(),
  downloadCloudObjectURL: vi.fn(),
  getOSSApplicationCredentials: vi.fn(),
  previewOSSApplicationCredential: vi.fn(),
  createOSSApplicationCredential: vi.fn(),
  issueOSSApplicationKey: vi.fn(),
  disableOSSApplicationKey: vi.fn(),
  deleteOSSApplicationKey: vi.fn(),
  setOSSRotationReminder: vi.fn(),
}))

vi.mock('../../api/cloud-resources.js', () => cloud)

beforeEach(() => {
  vi.clearAllMocks()
  cloud.getCloudConnections.mockResolvedValue([{ id: 8, name: '生产', provider: 'aliyun' }])
  cloud.getCloudContainers.mockResolvedValue([{ name: 'assets', region: 'cn-hangzhou', storage_class: 'Standard' }])
  cloud.getCloudObjects.mockResolvedValue({ objects: [{ key: 'logo.png', size: 10, last_modified: '2026-09-26T00:00:00Z' }] })
  cloud.getCloudContainerCORS.mockResolvedValue({ rules: [] })
  cloud.updateCloudContainerCORS.mockResolvedValue({})
  cloud.createCloudContainer.mockResolvedValue({})
  cloud.deleteCloudContainer.mockResolvedValue({})
  cloud.deleteCloudObject.mockResolvedValue({})
  cloud.downloadCloudObjectURL.mockReturnValue('/download')
})

describe('ObjectStorage', () => {
  it('previews an OSS grant before issuing a secret and clears it after delivery', async () => {
    cloud.getOSSApplicationCredentials.mockResolvedValue([])
    cloud.previewOSSApplicationCredential.mockResolvedValue({
      application: 'Cylism AI', bucket: 'assets', region: 'cn-hangzhou', prefix: 'cylism-ai/',
      account_id: '12345', versioned: true, actions: ['oss:PutObject', 'oss:DeleteObjectVersion'],
      resource: 'acs:oss:*:12345:assets/cylism-ai/*',
    })
    cloud.createOSSApplicationCredential.mockResolvedValue({ access_key_id: 'key-1', access_key_secret: 'test-secret' })
    const wrapper = mount(ObjectStorage)
    const click = label => wrapper.findAll('button').find(button => button.text() === label).trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="container-credentials-assets"]').trigger('click')
    await flushPromises()
    await click('新增凭据')
    await wrapper.get('input[placeholder="例如 Cylism AI"]').setValue('Cylism AI')
    await wrapper.get('input[placeholder="例如 cylism-ai/"]').setValue('cylism-ai')
    await wrapper.get('#oss-credential-form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('assets/cylism-ai/*')
    expect(wrapper.text()).toContain('oss:DeleteObjectVersion')
    expect(cloud.createOSSApplicationCredential).not.toHaveBeenCalled()

    await click('确认签发')
    await flushPromises()
    expect(cloud.createOSSApplicationCredential).toHaveBeenCalledExactlyOnceWith(8, 'assets', 'cn-hangzhou', {
      application: 'Cylism AI', prefix: 'cylism-ai/', account_id: '12345', versioned: true,
    })
    expect(wrapper.findAll('input[readonly]').map(field => field.element.value)).toEqual(['key-1', 'test-secret'])
    await click('完成')
    await flushPromises()
    expect(wrapper.findAll('input[readonly]')).toHaveLength(0)
    wrapper.unmount()
  })

  it('requires confirmation to remove a disabled key and shows due rotation reminders', async () => {
    const item = {
      id: 1, application: 'Cylism AI', prefix: 'cylism-ai/', rotation_days: 0, steps: { attached: true },
      keys: [
        { id: 'key-old', status: 'inactive' },
        { id: 'key-current', status: 'active', created_at: '2024-01-01T00:00:00Z' },
      ],
    }
    cloud.getOSSApplicationCredentials.mockResolvedValue([item])
    cloud.deleteOSSApplicationKey.mockImplementation(async () => { item.keys[0].status = 'deleted' })
    cloud.setOSSRotationReminder.mockImplementation(async (_connection, _bucket, _id, days) => { item.rotation_days = days })
    const wrapper = mount(ObjectStorage)
    const click = label => wrapper.findAll('[role="dialog"] button').find(button => button.text() === label).trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="container-credentials-assets"]').trigger('click')
    await flushPromises()
    await click('删除')
    expect(wrapper.text()).toContain('AccessKey ID key-old')
    expect(cloud.deleteOSSApplicationKey).not.toHaveBeenCalled()
    await click('确认删除')
    await flushPromises()
    expect(cloud.deleteOSSApplicationKey).toHaveBeenCalledExactlyOnceWith(8, 'assets', 1, 'key-old')
    expect(wrapper.text()).toContain('已删除')
    expect(wrapper.text()).not.toContain('已到轮换时间')

    await click('轮换提醒')
    await wrapper.get('#oss-rotation-reminder-form input').setValue('90')
    await wrapper.get('#oss-rotation-reminder-form').trigger('submit')
    await flushPromises()
    expect(cloud.setOSSRotationReminder).toHaveBeenCalledExactlyOnceWith(8, 'assets', 1, 90)
    expect(wrapper.text()).toContain('已到轮换时间')
    wrapper.unmount()
  })

  it('reads and updates public access on the selected bucket and region', async () => {
    cloud.getCloudBucketPublicAccess.mockResolvedValue({ block_public_access: true })
    cloud.setCloudBucketPublicAccess.mockResolvedValue({ block_public_access: false })
    const wrapper = mount(ObjectStorage)
    await flushPromises()

    await wrapper.get('[data-testid="container-public-access-assets"]').trigger('click')
    await flushPromises()
    const dialog = wrapper.get('[role="dialog"]')
    const checkbox = dialog.get('input[type="checkbox"]')
    const save = dialog.findAll('button').find(button => button.text() === '保存')
    expect(checkbox.element.checked).toBe(true)
    expect(save.element.disabled).toBe(true)
    await checkbox.setValue(false)
    await save.trigger('click')
    await flushPromises()

    expect(cloud.getCloudBucketPublicAccess).toHaveBeenCalledExactlyOnceWith(8, 'assets', 'cn-hangzhou')
    expect(cloud.setCloudBucketPublicAccess).toHaveBeenCalledExactlyOnceWith(8, 'assets', { block_public_access: false }, 'cn-hangzhou')
    wrapper.unmount()
  })

  it('keeps container creation available while the remote bucket list is pending', async () => {
    let resolveContainers
    cloud.getCloudContainers.mockReturnValue(new Promise(resolve => { resolveContainers = resolve }))
    const wrapper = mount(ObjectStorage)
    await flushPromises()

    expect(wrapper.text()).not.toContain('正在读取云连接')
    expect(wrapper.text()).toContain('正在读取存储容器')
    await wrapper.get('[data-testid=container-create]').trigger('click')
    expect(wrapper.get('[data-testid=container-region]').exists()).toBe(true)

    resolveContainers([])
    await flushPromises()
    wrapper.unmount()
  })

  it('uses the shared tabbed page header for its containers workspace', async () => {
    const wrapper = mount(ObjectStorage)
    await flushPromises()

    expect(wrapper.get('[data-header-variant="tabbed"] .page-title').text()).toBe('对象存储')
    expect(wrapper.findAll('.section-tab')).toHaveLength(1)
    expect(wrapper.get('[data-testid="object-storage-tab-containers"]').text()).toBe('存储容器')
    expect(wrapper.get('[data-testid="object-storage-tab-containers"]').classes()).toContain('is-active')
  })

  it('creates containers and deletes objects from the dedicated page', async () => {
    const wrapper = mount(ObjectStorage)
    await flushPromises()

    await wrapper.get('[data-testid=container-create]').trigger('click')
    expect(wrapper.get('[data-testid=container-region]').element.value).toBe('')
    await wrapper.get('[data-testid=container-name]').setValue('backups')
    await wrapper.get('[data-testid=container-region]').setValue('cn-shanghai')
    await wrapper.get('[data-testid=container-save]').trigger('click')
    await flushPromises()
    expect(cloud.createCloudContainer).toHaveBeenCalledWith(8, expect.objectContaining({ name: 'backups', region: 'cn-shanghai' }))

    await wrapper.get('[data-testid=open-container-assets]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="object-delete-logo.png"]').trigger('click')
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(cloud.getCloudObjects).toHaveBeenCalledWith(8, 'assets', expect.objectContaining({ prefix: '', region: 'cn-hangzhou', limit: 10, token: '' }), expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(cloud.deleteCloudObject).toHaveBeenCalledWith(8, 'assets', { key: 'logo.png', confirm: true }, 'cn-hangzhou')
  })

  it('opens objects in a modal instead of expanding below the container table', async () => {
    const wrapper = mount(ObjectStorage)
    await flushPromises()

    await wrapper.get('[data-testid=open-container-assets]').trigger('click')
    await flushPromises()

    expect(wrapper.find('.object-modal').exists()).toBe(true)
    expect(wrapper.find('.object-modal').text()).toContain('logo.png')
    expect(wrapper.find('.objects-section').exists()).toBe(false)

    await wrapper.get('.object-modal .base-modal-close').trigger('click')
    expect(wrapper.find('.object-modal').exists()).toBe(false)
  })

  it('loads existing CORS rules and saves all of them for the bucket region', async () => {
    cloud.getCloudContainerCORS.mockResolvedValue({ rules: [
      { allowed_origins: ['https://one.example'], allowed_methods: ['GET'], allowed_headers: ['*'], expose_headers: [], max_age_seconds: 0 },
      { allowed_origins: ['https://two.example'], allowed_methods: ['POST'], allowed_headers: ['Content-Type'], expose_headers: ['ETag'], max_age_seconds: 600 },
    ] })
    const wrapper = mount(ObjectStorage)
    await flushPromises()
    await wrapper.get('[data-testid=container-cors-assets]').trigger('click')
    await flushPromises()
    expect(cloud.getCloudContainerCORS).toHaveBeenCalledWith(8, 'assets', 'cn-hangzhou')
    expect(wrapper.findAll('.cors-rule')).toHaveLength(2)
    await wrapper.get('[data-testid=cors-save]').trigger('click')
    await flushPromises()
    expect(cloud.updateCloudContainerCORS).toHaveBeenCalledWith(8, 'assets', expect.objectContaining({ rules: [
      expect.objectContaining({ allowed_origins: ['https://one.example'] }),
      expect.objectContaining({ allowed_origins: ['https://two.example'], allowed_methods: ['POST'] }),
    ] }), 'cn-hangzhou')
  })

  it('removes bucket CORS when access is disabled', async () => {
    cloud.getCloudContainerCORS.mockResolvedValue({ rules: [{ allowed_origins: ['*'], allowed_methods: ['GET'] }] })
    const wrapper = mount(ObjectStorage)
    await flushPromises()
    await wrapper.get('[data-testid=container-cors-assets]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid=cors-enabled]').setValue(false)
    await wrapper.get('[data-testid=cors-save]').trigger('click')
    await flushPromises()
    expect(cloud.updateCloudContainerCORS).toHaveBeenCalledWith(8, 'assets', expect.objectContaining({ rules: [] }), 'cn-hangzhou')
  })
})

vi.mock('../../api/list-pages.js', async importOriginal => {
 const original = await importOriginal()
 const { listPageFixture } = await import('../../test-support/list-page-fixture.js')
 return { ...original, getListPage: async (path, query, options) => {
  const rows = await (async () => { const { getCloudContainers } = await import('../../api/cloud-resources.js'); return getCloudContainers(query.connection_id, options) })()
  return listPageFixture(rows, query)
 } }
})
