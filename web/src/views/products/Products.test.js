import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import PersonalWorkbench from './PersonalWorkbench.vue'
import ProductCenter from './ProductCenter.vue'
import ProductDetail from './ProductDetail.vue'
import ProductEditor from './ProductEditor.vue'

const mocks = vi.hoisted(() => ({ list: vi.fn(), page: vi.fn(), get: vi.fn(), workspace: vi.fn(), deleteWorkspace: vi.fn(), options: vi.fn(), create: vi.fn(), update: vi.fn(), remove: vi.fn(), clear: vi.fn(), push: vi.fn(), replace: vi.fn(), workbench: vi.fn(), lifecyclePage: vi.fn(), runtimePage: vi.fn(), githubBindings: vi.fn(), discoverIcon: vi.fn() }))
vi.mock('../../api/products.js', () => ({ getProducts: mocks.list, getProductPage: mocks.page, getProduct: mocks.get, getProjectWorkspace: mocks.workspace, deleteProjectWorkspace: mocks.deleteWorkspace, getProductResourceOptions: mocks.options, createProduct: mocks.create, updateProduct: mocks.update, deleteProduct: mocks.remove, clearProducts: mocks.clear, discoverWebsiteIcon: mocks.discoverIcon }))
vi.mock('../../api/product-lifecycle.js', () => ({ getProductWorkbench: mocks.workbench, getLifecyclePage: mocks.lifecyclePage }))
vi.mock('../../api/github.js', () => ({ getGitHubBindings: mocks.githubBindings }))
vi.mock('../../api/list-pages.js', async importOriginal => ({ ...await importOriginal(), getWorkspacePage: mocks.runtimePage }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: mocks.push, replace: mocks.replace }) }))
const route = reactive({ params: { id: '7' }, query: {}, fullPath: '/projects/12?tab=overview' })
const mountPage = (component, props = {}) => mount(component, { props, global: { stubs: { RouterLink: { name: 'RouterLink', props: ['to'], template: '<a :href="to"><slot /></a>' }, BaseModal: { props: ['open', 'title'], template: '<section v-if="open" class="base-modal"><h2>{{ title }}</h2><slot /><slot name="actions" /></section>' }, ProjectEnvironments: { name: 'ProjectEnvironments', props: { projectID: String, embedded: Boolean }, emits: ['changed'], template: '<div class="environments-stub" />' }, ProductLifecycle: { name: 'ProductLifecycle', props: ['kind'], emits: ['show-channels'], template: '<div class="lifecycle-stub" :data-kind="kind"><button v-if="kind === \'distributions\'" @click="$emit(\'show-channels\')">发行渠道</button></div>' }, Teleport: true } } })
beforeEach(() => {
  vi.clearAllMocks()
  route.params.id = '7'
  route.params.projectID = '12'
  mocks.workspace.mockImplementation(async () => ({ ...await mocks.get(), project_id: 12, project_slug: 'app' }))
  mocks.deleteWorkspace.mockResolvedValue({ deleted: 1 })
  route.query = {}
  mocks.list.mockResolvedValue([])
  mocks.workbench.mockImplementation(async () => ({ products: await mocks.list(), tasks: [], versions: [], distributions: [] }))
  mocks.lifecyclePage.mockResolvedValue({ items: [], total: 0 })
  mocks.runtimePage.mockResolvedValue({ items: [], total: 0 })
  mocks.githubBindings.mockResolvedValue([])
  mocks.page.mockResolvedValue({ items: [], total: 0 })
  mocks.options.mockResolvedValue({ projects: [], applications: [] })
  mocks.get.mockResolvedValue({ id: 7, name: '离线工具', stage: 'developing', channels: [{ id: 1, platform: 'google_play', publish_status: 'in_review', online_version: '1.0' }], projects: [{ id: 2, name: 'backend' }], applications: [] })
  mocks.create.mockResolvedValue({ id: 7 })
  mocks.update.mockResolvedValue({ id: 7 })
  mocks.remove.mockResolvedValue({ deleted: 1 })
  mocks.clear.mockResolvedValue({ deleted: 11 })
})

describe('personal products workflows', () => {
  it('requires typed confirmation before clearing current and archived products regardless of filters', async () => {
    mocks.page.mockResolvedValue({ items: [{ id: 7, name: 'App', stage: 'developing' }], total: 1 })
    const page = mountPage(ProductCenter)
    await flushPromises()
    await page.get('[aria-label="搜索产品"]').setValue('App')
    await flushPromises()
    await page.findAll('button').find(button => button.text() === '清空全部产品').trigger('click')
    expect(page.get('.base-modal').text()).toContain('已归档产品')
    expect(page.get('.base-modal').text()).toContain('不会被删除或停止')
    expect(page.get('[data-testid="product-delete-confirm"]').attributes('disabled')).toBeDefined()
    await page.get('.base-modal form').trigger('submit')
    expect(mocks.clear).not.toHaveBeenCalled()
    await page.get('[aria-label="清空产品确认文字"]').setValue('删除全部产品')
    await page.get('[data-testid="product-delete-cancel"]').trigger('click')
    expect(mocks.clear).not.toHaveBeenCalled()
    await page.findAll('button').find(button => button.text() === '清空全部产品').trigger('click')
    expect(page.get('[aria-label="清空产品确认文字"]').element.value).toBe('')
    await page.get('[aria-label="清空产品确认文字"]').setValue('删除全部产品')
    mocks.page.mockResolvedValue({ items: [], total: 0 })
    await page.get('.base-modal form').trigger('submit')
    await flushPromises()
    expect(mocks.clear).toHaveBeenCalledExactlyOnceWith('删除全部产品')
    expect(mocks.remove).not.toHaveBeenCalled()
    expect(page.text()).toContain('共 0 个产品')
    expect(page.find('.base-modal').exists()).toBe(false)
    page.unmount()
  })

  it('deletes an archived product from the list after confirmation and corrects pagination', async () => {
    mocks.page.mockImplementation(async query => query.offset === 10 ? { items: [{ id: 17, name: 'Archived App', stage: 'archived' }], total: 11 } : { items: [{ id: 7, name: 'First App', stage: 'archived' }], total: 11 })
    const page = mountPage(ProductCenter)
    await flushPromises()
    await page.findAll('.section-tab').find(button => button.text() === '已归档').trigger('click')
    await flushPromises()
    await page.get('[aria-label="下一页"]').trigger('click')
    await flushPromises()
    await page.get('[aria-label="删除产品：Archived App"]').trigger('click')
    expect(mocks.remove).not.toHaveBeenCalled()
    expect(page.get('.base-modal').text()).toContain('Archived App')
    mocks.page.mockImplementation(async query => ({ items: query.offset === 0 ? [{ id: 7, name: 'First App', stage: 'archived' }] : [], total: 10 }))
    await page.get('.base-modal form').trigger('submit')
    await flushPromises()
    expect(mocks.remove).toHaveBeenCalledExactlyOnceWith(17)
    expect(page.text()).toContain('First App')
    expect(page.text()).not.toContain('Archived App')
    expect(mocks.page.mock.calls.at(-1)[0]).toMatchObject({ scope: 'archived', offset: 0 })
    page.unmount()
  })

  it('keeps a product and displays the standard error modal when deletion fails', async () => {
    mocks.remove.mockRejectedValueOnce(new Error('删除失败，请重试'))
    const page = mountPage(ProductDetail)
    await flushPromises()
    await page.get('[aria-label="删除产品"]').trigger('click')
    await page.get('.base-modal form').trigger('submit')
    await flushPromises()
    expect(page.text()).toContain('删除失败，请重试')
    expect(page.text()).toContain('离线工具')
    expect(mocks.push).not.toHaveBeenCalled()
    page.unmount()
  })

  it('preserves products after a failed clear and disables repeated submission while clearing', async () => {
    mocks.page.mockResolvedValue({ items: [{ id: 7, name: 'App', stage: 'developing' }], total: 1 })
    let rejectClear
    mocks.clear.mockImplementationOnce(() => new Promise((resolve, reject) => { rejectClear = reject }))
    const page = mountPage(ProductCenter)
    await flushPromises()
    await page.findAll('button').find(button => button.text() === '清空全部产品').trigger('click')
    await page.get('[aria-label="清空产品确认文字"]').setValue('删除全部产品')
    await page.get('.base-modal form').trigger('submit')
    expect(page.get('[data-testid="product-delete-confirm"]').attributes('disabled')).toBeDefined()
    expect(page.get('[data-testid="product-delete-cancel"]').attributes('disabled')).toBeDefined()
    await page.get('.base-modal form').trigger('submit')
    expect(mocks.clear).toHaveBeenCalledTimes(1)
    rejectClear(new Error('清空失败'))
    await flushPromises()
    expect(page.text()).toContain('清空失败')
    expect(page.text()).toContain('App')
    expect(page.text()).toContain('共 1 个产品')
    expect(mocks.page).toHaveBeenCalledTimes(1)
    page.unmount()
  })

  it('returns to the product center after deleting a product from its detail', async () => {
    const page = mountPage(ProductDetail)
    await flushPromises()
    await page.get('[aria-label="删除产品"]').trigger('click')
    await page.get('.base-modal form').trigger('submit')
    await flushPromises()
    expect(mocks.remove).toHaveBeenCalledExactlyOnceWith(7)
    expect(mocks.push).toHaveBeenCalledWith('/products')
    expect(mocks.update).not.toHaveBeenCalled()
    page.unmount()
  })

  it('associates the current management platform without a project or application', async () => {
    const editor = mount(ProductEditor, { props: { open: true, product: { id: 7, name: 'Cylism Manager' }, initialTab: 'resources', options: { projects: [], applications: [], platform: { name: 'Cylism Manager（当前管理平台）' } } }, global: { stubs: { Teleport: true } } })
    await editor.get('[aria-label="关联当前管理平台"]').setValue(true)
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[0][0]).toMatchObject({ platform_linked: true, project_ids: [], application_ids: [] })
    await editor.get('[aria-label="关联当前管理平台"]').setValue(false)
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[1][0].platform_linked).toBe(false)
    editor.unmount()
  })

  it('hides platform resource details and preserves self association in basic edits', async () => {
    mocks.get.mockResolvedValue({ id: 7, name: 'Cylism Manager', stage: 'operating', platform_linked: true })
    const page = mountPage(ProductDetail)
    await flushPromises()
    expect(page.find('.product-resource-section').exists()).toBe(false)
    expect(page.text()).not.toContain('发布与更新')
    expect(page.findAll('.product-table-card')).toHaveLength(0)
    expect(page.text()).not.toContain('关联运维项目')
    expect(page.text()).not.toContain('相关部署组件与访问入口')
    expect(page.text()).not.toContain('已有数据库绑定')
    await page.findAll('button').find(button => button.text() === '编辑基本信息').trigger('click')
    await page.get('[aria-label="产品名称"]').setValue('Manager')
    await page.getComponent(ProductEditor).get('form').trigger('submit')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith(7, expect.objectContaining({ name: 'Manager', platform_linked: true }))
    page.unmount()
  })

  it('requires a namespace prefix when creating a project', async () => {
    const editor = mount(ProductEditor, { props: { open: true, projectMode: true }, global: { stubs: { Teleport: true } } })
    const slug = editor.get('[aria-label="项目英文名"]')
    expect(slug.element.required).toBe(true)
    expect(slug.element.validity.valueMissing).toBe(true)
    await slug.setValue('cylism-account')
    expect(slug.element.checkValidity()).toBe(true)
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[0][0].project_slug).toBe('cylism-account')
    editor.unmount()
  })

  it('opens a new standalone product and navigates to its detail after saving', async () => {
    const page = mountPage(ProductCenter)
    await flushPromises()
    await page.findAll('button').find(button => button.text() === '创建产品').trigger('click')
    await flushPromises()
    await page.get('[aria-label="产品名称"]').setValue('离线工具')
    await page.getComponent(ProductEditor).get('form').trigger('submit')
    await flushPromises()
    expect(mocks.create).toHaveBeenCalledWith(expect.objectContaining({ name: '离线工具', stage: 'idea', project_ids: [], application_ids: [] }))
    expect(mocks.push).toHaveBeenCalledWith('/products/7')
    expect(mocks.options).not.toHaveBeenCalled()
    page.unmount()
  })

  it('keeps failed edits open and reports the server error through the shared modal', async () => {
    mocks.create.mockRejectedValue(new Error('关联资源无权访问'))
    const page = mountPage(ProductCenter)
    await flushPromises()
    await page.findAll('button').find(button => button.text() === '创建产品').trigger('click')
    await flushPromises()
    await page.get('[aria-label="产品名称"]').setValue('离线工具')
    await page.getComponent(ProductEditor).get('form').trigger('submit')
    await flushPromises()
    expect(page.text()).toContain('关联资源无权访问')
    expect(page.get('[aria-label="产品名称"]').element.value).toBe('离线工具')
    expect(mocks.push).not.toHaveBeenCalled()
    page.unmount()
  })

  it('removes product-level action inputs without clearing legacy data when saving other fields', async () => {
    const product = reactive({ id: 7, name: 'App', next_action: '跟进商店审核', next_due_date: '2026-12-01' })
    const editor = mount(ProductEditor, { props: { open: true, product }, global: { stubs: { Teleport: true } } })
    expect(editor.text()).not.toContain('下一步行动')
    expect(editor.text()).not.toContain('截止日期')
    expect(editor.find('input[type="date"]').exists()).toBe(false)
    await editor.get('[aria-label="产品名称"]').setValue('Updated App')
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[0][0]).toEqual(expect.objectContaining({
      name: 'Updated App', next_action: '跟进商店审核', next_due_date: '2026-12-01',
    }))
    expect(product.name).toBe('App')
    expect(product.next_action).toBe('跟进商店审核')
    expect(product.next_due_date).toBe('2026-12-01')
    editor.unmount()
  })

  it('edits material links and preserves retired public data and other fields', async () => {
    const product = reactive({ id: 7, name: 'App', channels: [{ id: 1, platform: 'web', publish_status: 'published', online_version: '1.0' }], public_bio: 'Existing bio', public_url: 'https://example.com/showcase', public_showcase: true, projects: [{ id: 2 }], applications: [{ id: 4 }] })
    const editor = mount(ProductEditor, { props: { open: true, product, initialTab: 'links' }, global: { stubs: { Teleport: true } } })
    expect(editor.findAll('.section-tab').map(button => button.text())).toEqual(['资料链接'])
    expect(editor.find('[aria-label="产品名称"]').exists()).toBe(false)
    expect(editor.find('[aria-label="发行平台"]').exists()).toBe(false)
    expect(editor.text()).not.toContain('公开资料')
    await editor.findAll('button').find(button => button.text() === '添加资料链接').trigger('click')
    await editor.get('input[type="url"]').setValue('https://example.com/repo')
    await editor.get('form').trigger('submit')
    const payload = editor.emitted('save')[0][0]
    expect(payload).toMatchObject({ name: 'App', links: [{ kind: 'repository', url: 'https://example.com/repo' }], public_showcase: true, public_bio: 'Existing bio', public_url: 'https://example.com/showcase', project_ids: [2], application_ids: [4], channels: [{ id: 1, online_version: '1.0', publish_status: 'published' }] })
    expect(product.links).toBeUndefined()
    expect(product.public_bio).toBe('Existing bio')
    expect(product.channels[0].online_version).toBe('1.0')
    editor.unmount()
  })

  it('keeps channel progress read-only while allowing pause and resume without losing metadata', async () => {
    const product = reactive({ id: 7, name: 'App', channels: [{ id: 1, platform: 'web', name: 'Website', publish_status: 'in_review', online_version: '1.0', pending_version: '1.1' }] })
    const editor = mount(ProductEditor, { props: { open: true, product, initialTab: 'channels' }, global: { stubs: { Teleport: true } } })
    expect(editor.findAll('.section-tab').map(button => button.text())).toEqual(['发行渠道'])
    expect(editor.get('.channel-heading-label strong').text()).toBe('Web')
    expect(editor.get('.channel-heading-label .cell-secondary').text()).toBe('Website')
    expect(editor.text()).toContain('备注名称（可选）')
    expect(editor.find('[aria-label="发行状态"]').exists()).toBe(false)
    await editor.get('[aria-label="暂停发行"]').setValue(true)
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[0][0].channels[0]).toMatchObject({ publish_status: 'paused', online_version: '1.0', pending_version: '1.1' })
    await editor.get('[aria-label="暂停发行"]').setValue(false)
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[1][0].channels[0].publish_status).toBe('in_review')
    expect(product.channels[0].publish_status).toBe('in_review')
    editor.unmount()
  })

  it('archives after confirmation and preserves channels and resource links', async () => {
    const page = mountPage(ProductDetail)
    await flushPromises()
    await page.findAll('button').find(button => button.text() === '归档').trigger('click')
    expect(mocks.update).not.toHaveBeenCalled()
    await page.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith(7, expect.objectContaining({ stage: 'archived', project_ids: [2], channels: [expect.objectContaining({ id: 1, online_version: '1.0' })] }))
    page.unmount()
  })

  it('shows release records and opens channel editing directly in one modal', async () => {
    const page = mountPage(ProductDetail)
    await flushPromises()
    await page.findAll('.section-tab').find(button => button.text() === '发行').trigger('click')
    expect(page.findAll('.section-tab').map(button => button.text())).toEqual(['总览', '事项', '版本', '发行'])
    expect(page.findAll('.lifecycle-stub').map(element => element.attributes('data-kind'))).toEqual(['distributions'])
    expect(page.findAll('.base-modal')).toHaveLength(0)
    await page.get('.lifecycle-stub button').trigger('click')
    expect(page.get('.base-modal').text()).toContain('发行渠道')
    expect(page.get('.base-modal').text()).toContain('Google Play')
    expect(page.get('.base-modal').text()).toContain('线上 1.0')
    expect(page.findAll('.base-modal')).toHaveLength(1)
    expect(page.findAll('button').some(button => button.text() === '管理渠道')).toBe(false)
    const editor = page.getComponent(ProductEditor)
    expect(editor.get('.section-tab.is-active').text()).toBe('发行渠道')
    expect(editor.find('[aria-label="发行平台"]').exists()).toBe(true)
    expect(editor.find('[aria-label="产品名称"]').exists()).toBe(false)
    await editor.findAll('button').find(button => button.text() === '取消').trigger('click')
    expect(page.findAll('.base-modal')).toHaveLength(0)
    expect(page.text()).not.toContain('编辑基本信息')
    expect(page.text()).not.toContain('归档')
    expect(page.find('[aria-label="删除产品"]').exists()).toBe(false)
    await page.findAll('.section-tab').find(button => button.text() === '总览').trigger('click')
    const overviewActions = page.get('.product-overview-heading .product-actions')
    expect(overviewActions.text()).toContain('归档')
    expect(overviewActions.find('[aria-label="删除产品"]').exists()).toBe(true)
    await overviewActions.findAll('button').find(button => button.text() === '编辑基本信息').trigger('click')
    await flushPromises()
    expect(editor.findAll('.section-tab').map(button => button.text())).toEqual(['基本信息'])
    expect(editor.get('[aria-label="产品名称"]').element.value).toBe('离线工具')
    expect(mocks.options).not.toHaveBeenCalled()
    page.unmount()
  })

  it('shows four primary tabs and opens the material links editor', async () => {
    mocks.get.mockResolvedValue({ id: 7, name: 'App', stage: 'developing', projects: [{ id: 2, name: 'backend' }], links: [{ kind: 'repository', label: '源码', url: 'https://example.com/repo' }], public_bio: '公开介绍' })
    const page = mountPage(ProductDetail)
    await flushPromises()
    expect(page.findAll('.section-tab').map(button => button.text())).toEqual(['总览', '事项', '版本', '发行'])
    expect(page.text()).not.toContain('研发与交付')
    expect(page.find('details').exists()).toBe(false)
    expect(page.find('[aria-labelledby="product-resources-heading"]').exists()).toBe(false)
    expect(page.text()).not.toContain('关联运维项目')
    expect(page.text()).not.toContain('已有数据库绑定')
    expect(page.text()).not.toContain('公开简介')
    for (const [buttonLabel, section] of [['管理链接', '资料链接']]) {
      await page.findAll('button').find(button => button.text() === buttonLabel).trigger('click')
      await flushPromises()
      const editor = page.getComponent(ProductEditor)
      expect(editor.findAll('.section-tab').map(button => button.text())).toEqual([section])
      expect(editor.find('[aria-label="产品名称"]').exists()).toBe(false)
      await editor.findAll('button').find(button => button.text() === '取消').trigger('click')
    }
    expect(mocks.options).not.toHaveBeenCalled()
    page.unmount()
  })

  it.each([{}, { links: [], projects: [], applications: [], related_applications: [], database_resources: [], public_bio: '', public_url: '' }])('hides empty overview cards while keeping editors accessible: %j', async emptyFields => {
    mocks.get.mockResolvedValue({ id: 7, name: 'App', stage: 'developing', ...emptyFields })
    const page = mountPage(ProductDetail)
    await flushPromises()
    expect(page.findAll('.surface-card')).toHaveLength(1)
    expect(page.findAll('.product-table-card')).toHaveLength(0)
    expect(page.find('.product-resource-section').exists()).toBe(false)
    expect(page.find('.product-overview-summary').exists()).toBe(false)
    for (const emptyMessage of ['未关联项目', '暂无关联部署组件', '相关组件暂无数据库绑定', '暂无代码仓库', '未填写']) expect(page.text()).not.toContain(emptyMessage)
    for (const [buttonLabel, section] of [['添加资料链接', '资料链接']]) {
      await page.findAll('button').find(button => button.text() === buttonLabel).trigger('click')
      await flushPromises()
      const editor = page.getComponent(ProductEditor)
      expect(editor.get('.section-tab.is-active').text()).toBe(section)
      await editor.findAll('button').find(button => button.text() === '取消').trigger('click')
    }
    page.unmount()
  })

  it.each([
    [{ projects: [{ id: 2, name: 'backend', environments: [{ id: 3, name: 'production', namespace: 'backend-prod' }] }] }, '关联运维项目', 'backend-prod'],
    [{ applications: [{ id: 4, name: 'api' }] }, '相关部署组件与访问入口', 'api'],
    [{ related_applications: [{ id: 4, name: 'derived-api', endpoints: [{ id: 5, domain: 'app.example.com', service_port: 8080 }] }] }, '相关部署组件与访问入口', 'app.example.com'],
    [{ database_resources: [{ instance_id: 8, name: 'App database', application_id: 4 }] }, '已有数据库绑定', 'App database'],
  ])('omits resource sections even when associations exist: %j', async (fields, heading, content) => {
    mocks.get.mockResolvedValue({ id: 7, name: 'App', stage: 'operating', ...fields })
    const page = mountPage(ProductDetail)
    await flushPromises()
    expect(page.findAll('.product-table-card')).toHaveLength(0)
    expect(page.text()).not.toContain(heading)
    expect(page.text()).not.toContain(content)
    expect(page.text()).not.toContain('服务与资源')
    expect(page.text()).not.toContain('管理关联')
    expect(mocks.options).not.toHaveBeenCalled()
    expect(page.find('details').exists()).toBe(false)
    page.unmount()
  })

  it.each([
    { public_bio: '公开介绍' },
    { public_url: 'https://example.com/showcase', public_showcase: true },
  ])('omits retired public information while keeping material links available: %j', async fields => {
    mocks.get.mockResolvedValue({ id: 7, name: 'App', stage: 'operating', ...fields })
    const page = mountPage(ProductDetail)
    await flushPromises()
    expect(page.find('.product-detail-list').exists()).toBe(false)
    expect(page.findAll('.surface-card')).toHaveLength(1)
    expect(page.text()).not.toContain('公开资料')
    expect(page.text()).not.toContain('公开简介')
    expect(page.find('a[href="https://example.com/showcase"]').exists()).toBe(false)
    await page.findAll('button').find(button => button.text() === '添加资料链接').trigger('click')
    expect(page.getComponent(ProductEditor).get('.section-tab.is-active').text()).toBe('资料链接')
    page.unmount()
  })

  it.each([['channels', 'distributions'], ['resources', 'overview'], ['showcase', 'overview']])('preserves existing %s deep links', async (legacyTab, primaryTab) => {
    route.query = { tab: legacyTab }
    const page = mountPage(ProductDetail)
    await flushPromises()
    expect(page.find('.section-tabs-header .section-tab.is-active').text()).toBe(primaryTab === 'overview' ? '总览' : '发行')
    if (legacyTab === 'channels') {
      expect(page.findAll('.section-tab.is-active').map(button => button.text())).toEqual(['发行', '发行渠道'])
      expect(page.get('.base-modal').text()).toContain('发行渠道')
    }
    else expect(page.find('details').exists()).toBe(false)
    page.unmount()
  })

  it('summarizes owned products and exposes actionable channel details without fake operational data', async () => {
    mocks.list.mockResolvedValue([
      { id: 7, name: '活跃产品', stage: 'developing', next_action: '修复审核问题', next_due_date: '2000-01-01', channels: [{ id: 1, platform: 'app_store', publish_status: 'rejected' }] },
      { id: 8, name: '已归档作品', stage: 'archived', next_action: '隐藏行动' },
    ])
    const page = mountPage(PersonalWorkbench)
    await flushPromises()
    expect(page.text()).toContain('修复审核问题')
    expect(page.text()).toContain('已逾期')
    expect(page.text()).toContain('审核拒绝')
    expect(page.text()).not.toContain('隐藏行动')
    expect(page.text()).not.toContain('运行正常')
    page.unmount()
  })

  it('shows failures separately from an empty successful workbench', async () => {
    mocks.list.mockRejectedValue(new Error('网络不可用'))
    const page = mountPage(PersonalWorkbench)
    await flushPromises()
    expect(page.text()).toContain('网络不可用')
    expect(page.text()).not.toContain('还没有活跃产品')
    expect(page.find('.product-stat-grid').exists()).toBe(false)
    page.unmount()
  })
})


describe('project workspace workflows', () => {
  it('shows only a saved icon in the list and detail, with a letter fallback', async () => {
    const product = {
      id: 7, project_id: 12, name: '用户中心',
      channels: [
        { platform: 'app_store', public_url: 'https://apps.apple.com/app/example' },
        { platform: 'web', public_url: 'https://account.example.com/login?source=testing' },
      ],
      links: [{ kind: 'repository', url: 'https://github.com/owner/account' }],
    }
    for (const component of [ProductCenter, ProductDetail]) {
      const configured = { ...product, icon_url: 'https://account.example.com/assets/app-icon.svg' }
      mocks.page.mockResolvedValue({ items: [product, { ...configured, id: 8 }], total: 2 })
      mocks.get.mockResolvedValue(configured)
      const page = mountPage(component, { projectMode: true })
      try {
        await flushPromises()
        if (component === ProductCenter) expect(page.findAll('.product-mark')[0].text()).toBe('用')
        expect(page.findAll('.product-mark img')).toHaveLength(1)
        const image = page.get('.product-mark img')
        expect(image.attributes('src')).toBe(configured.icon_url)
        await image.trigger('error')
        expect(page.find('.product-mark img').exists()).toBe(false)
        expect(page.findAll('.product-mark').at(-1).text()).toBe('用')
      } finally {
        page.unmount()
      }
    }
  })

  it('fetches an icon only after the website address is submitted and includes it in the form save', async () => {
    const iconURL = 'https://account.example.com/assets/app-icon-mLh8xxAP.png'
    mocks.discoverIcon.mockResolvedValueOnce({ url: iconURL })
    const editor = mountPage(ProductEditor, { open: true, projectMode: true, product: { id: 7, name: '用户中心' } })
    const lookupButton = '[aria-label="从网址获取"]'
    try {
      const input = editor.get('.icon-input-row input')
      expect(mocks.discoverIcon).not.toHaveBeenCalled()
      await editor.get(lookupButton).trigger('click')
      expect(editor.findAll('.icon-input-row input')).toHaveLength(1)
      expect(editor.get('.icon-input-row input').element).toBe(input.element)
      expect(input.attributes('type')).toBe('text')
      expect(editor.get(`label[for="${input.attributes('id')}"]`).text()).toBe('网站地址')
      await input.setValue('account.example.com/login?from=portal')
      await editor.get('form').trigger('submit')
      expect(editor.emitted('save')).toBeUndefined()
      expect(mocks.discoverIcon).not.toHaveBeenCalled()
      await input.trigger('keydown.enter')
      expect(mocks.discoverIcon).toHaveBeenCalledExactlyOnceWith('https://account.example.com/login?from=portal', { signal: expect.any(AbortSignal) })
      await flushPromises()
      expect(input.attributes('type')).toBe('url')
      expect(input.element.value).toBe(iconURL)
      expect(editor.get('.icon-preview').attributes('src')).toBe(iconURL)
      expect(editor.find(lookupButton).exists()).toBe(true)
      expect(editor.emitted('save')).toBeUndefined()
      await editor.get('form').trigger('submit')
      expect(editor.emitted('save')[0][0]).toMatchObject({ icon_url: iconURL })
    } finally {
      editor.unmount()
    }
  })

  it('preserves the manual icon when a website lookup fails', async () => {
    mocks.discoverIcon.mockRejectedValueOnce(new Error('未找到可用的网站图标'))
    const iconURL = 'https://example.com/manual.svg'
    const editor = mountPage(ProductEditor, { open: true, product: { id: 7, name: '用户中心', icon_url: iconURL } })
    const button = text => editor.findAll('button').find(item => item.text() === text)
    try {
      const input = editor.get('.icon-input-row input')
      await editor.get('[aria-label="从网址获取"]').trigger('click')
      await input.setValue('https://example.com')
      await button('获取图标').trigger('click')
      await flushPromises()
      expect(editor.get('.error-notice').text()).toContain('未找到可用的网站图标')
      expect(input.element.value).toBe('https://example.com')
      await editor.get('[data-testid="dismiss-error-notice"]').trigger('click')
      await editor.get('[aria-label="取消获取图标"]').trigger('click')
      expect(input.attributes('type')).toBe('url')
      expect(input.element.value).toBe(iconURL)
    } finally {
      editor.unmount()
    }
  })

  it('previews an uploaded icon and applies or removes it only on save', async () => {
    const publicURL = 'https://assets.example/project-icons/0123456789abcdef0123456789abcdef.png'
    const clipboard = vi.fn().mockResolvedValue(undefined)
    const previousClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: clipboard } })
    const createPreview = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:pending-icon')
    const revokePreview = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const editor = mountPage(ProductEditor, { open: true, projectMode: true, product: { id: 7, name: '同频词遇', icon_url: publicURL } })
    try {
      await editor.get('[aria-label="复制直链"]').trigger('click')
      expect(clipboard).toHaveBeenCalledWith(publicURL)
      const input = editor.get('input[type="file"]')
      const file = new File(['icon'], 'icon.png', { type: 'image/png' })
      Object.defineProperty(input.element, 'files', { value: [file] })
      await input.trigger('change')
      expect(createPreview).toHaveBeenCalledWith(file)
      expect(editor.get('img[alt="图标预览"]').attributes('src')).toBe('blob:pending-icon')
      expect(editor.text()).toContain('保存后可通过直链公开访问')
      expect(editor.emitted('save')).toBeUndefined()
      await editor.get('form').trigger('submit')
      expect(editor.emitted('save')[0][0].iconFile).toBe(file)

      await editor.get('[aria-label="取消选图"]').trigger('click')
      expect(revokePreview).toHaveBeenCalledWith('blob:pending-icon')
      expect(editor.get('img[alt="图标预览"]').attributes('src')).toBe(publicURL)
      await editor.get('[aria-label="移除图标"]').trigger('click')
      await editor.get('form').trigger('submit')
      expect(editor.emitted('save')[1][0]).toMatchObject({ icon_url: '' })
    } finally {
      editor.unmount()
      createPreview.mockRestore()
      revokePreview.mockRestore()
      if (previousClipboard) Object.defineProperty(navigator, 'clipboard', previousClipboard)
      else delete navigator.clipboard
    }
  })

  it('uses the project ID for navigation and safe deletion while retaining lifecycle IDs', async () => {
    mocks.page.mockResolvedValue({ items: [{ id: 7, project_id: 12, name: 'App', stage: 'idea' }], total: 1 })
    const page = mountPage(ProductCenter, { projectMode: true })
    await flushPromises()
    expect(page.text()).toContain('项目中心')
    expect(page.text()).not.toContain('清空全部产品')
    expect(page.findAll('a').some(link => link.attributes('href') === '/projects/12')).toBe(true)
    await page.get('[aria-label="删除项目：App"]').trigger('click')
    await page.get('.base-modal form').trigger('submit')
    await flushPromises()
    expect(mocks.deleteWorkspace).toHaveBeenCalledExactlyOnceWith(12)
    expect(mocks.remove).not.toHaveBeenCalled()
    page.unmount()
  })

  it('loads all five project tabs without a cluster and refreshes metadata after environment settings change', async () => {
    const page = mountPage(ProductDetail, { projectMode: true })
    await flushPromises()
    expect(mocks.workspace).toHaveBeenCalledWith('12', expect.anything())
    expect(mocks.get.mock.calls).toHaveLength(1)
    const backLink = page.get('a.back-link')
    expect(backLink.text()).toBe('返回项目中心')
    expect(backLink.attributes('href')).toBe('/projects')
    expect(backLink.element.nextElementSibling).toBe(page.get('h1').element)
    expect(page.findAll('.section-tab').map(button => button.text())).toEqual(['总览', '待办', '版本', '环境', '发行'])
    await page.findAll('.section-tab').find(button => button.text() === '待办').trigger('click')
    expect(page.getComponent({ name: 'ProductLifecycle' }).props('kind')).toBe('tasks')
    await page.findAll('.section-tab').find(button => button.text() === '环境').trigger('click')
    expect(page.getComponent({ name: 'ProjectEnvironments' }).props()).toMatchObject({ projectID: '12', embedded: true })
    page.getComponent({ name: 'ProjectEnvironments' }).vm.$emit('changed')
    await flushPromises()
    expect(mocks.workspace).toHaveBeenCalledTimes(2)
    expect(page.find('[aria-label="更多项目操作"]').exists()).toBe(false)
    await page.findAll('.section-tab').find(button => button.text() === '总览').trigger('click')
    await page.get('[aria-label="更多项目操作"]').trigger('click')
    await page.findAll('.project-actions-menu button').find(button => button.text() === '删除项目').trigger('click')
    await page.get('.base-modal form').trigger('submit')
    await flushPromises()
    expect(mocks.deleteWorkspace).toHaveBeenCalledWith(12)
    expect(mocks.push).toHaveBeenCalledWith('/projects')
    page.unmount()
  })

  it('shows only the deployed version in environment rows and hides completed tasks', async () => {
    mocks.get.mockResolvedValue({
      id: 7, name: '代理管理', stage: 'operating',
      links: [{ kind: 'repository', label: '管理台源码', url: 'https://example.com/repo' }],
      related_applications: [{ id: 18, project_id: 12, environment: { id: 11, name: 'testing', cluster_id: 3 } }],
      transferred_applications: [{ id: 19, environment_id: 9, environment: 'legacy' }],
    })
    mocks.githubBindings.mockResolvedValue([{ id: 7, release_unit_id: 0, component: '管理台', repository: 'SurryChen/cylism-account' }])
    mocks.lifecyclePage.mockImplementation(async (_, kind) => kind === 'versions'
      ? { items: [{ name: 'v1.0.0-rc.1', deployment_ids: [42], github_sources: [{ binding_id: 1, component: 'VLESS Reality', tag: 'v1.14.4' }] }] }
      : { items: [{ id: 1, title: '验证新版', status: 'todo' }, { id: 2, title: '已关闭事项', status: 'done' }] })
    mocks.runtimePage.mockImplementation(async ({ environment_id: id }) => id === 11
      ? { items: [{ id: 18, name: 'vless-reality', active_release: { id: 42, version: 'v1.13.18' }, runtime: { status: 'running' } }], total: 1 }
      : { items: [{ id: 19, name: 'legacy-app', runtime: { status: 'not_released' } }], total: 1 })
    const page = mountPage(ProductDetail, { projectMode: true })
    await flushPromises()
    expect(page.get('[aria-label="项目版本"]').text()).toContain('发版候选')
    expect(page.get('[aria-label="项目版本"]').text()).not.toContain('v1.14.4')
    expect(page.get('[aria-label="代码组件"]').text()).toContain('管理台')
    expect(page.get('[aria-label="代码组件"]').text()).toContain('SurryChen/cylism-account')
    expect(page.get('[aria-label="代码组件"]').text()).not.toContain('v1.14.4')
    const environmentOverview = page.get('[aria-label="环境概览"]')
    expect(environmentOverview.text()).toContain('testing')
    expect(environmentOverview.text()).toContain('v1.13.18')
    expect(environmentOverview.text()).not.toContain('产品版本 v1.0.0-rc.1')
    expect(environmentOverview.text()).not.toContain('VLESS Reality · v1.14.4')
    expect(environmentOverview.text()).toContain('legacy-app')
    expect(page.findAllComponents({ name: 'RouterLink' }).find(link => link.text() === 'testing').props('to')).toEqual({
      path: '/applications', query: { project_id: 12, environment_id: 11, return_to: '/projects/12?tab=overview' },
    })
    expect(page.findAllComponents({ name: 'RouterLink' }).find(link => link.text() === 'vless-reality').props('to')).toEqual({
      path: '/applications', query: { project_id: 12, environment_id: 11, application_id: 18, tab: 'runtime', return_to: '/projects/12?tab=overview' },
    })
    expect(page.get('.overview-links').text()).toContain('管理台源码')
    expect(page.get('.overview-tasks').text()).toContain('验证新版')
    expect(page.text()).not.toContain('已关闭事项')
    await page.findAll('button').find(button => button.text() === '查看版本').trigger('click')
    expect(page.getComponent({ name: 'ProductLifecycle' }).props('kind')).toBe('versions')
    page.unmount()
  })

  it('opens channel editing with only one modal visible', async () => {
    route.query = { tab: 'channels' }
    const page = mountPage(ProductDetail, { projectMode: true })
    await flushPromises()
    expect(page.findAll('.base-modal')).toHaveLength(1)
    expect(page.getComponent(ProductEditor).props()).toMatchObject({ open: true, initialTab: 'channels' })
    expect(page.get('[aria-label="发行平台"]').text()).toContain('Google Play')
    expect(page.text()).toContain('线上 1.0')
    page.unmount()
  })

  it('starts an empty channel manager with an editable form and saves optional fields directly', async () => {
    mocks.get.mockResolvedValue({ id: 7, name: 'App', channels: [], projects: [{ id: 2 }], applications: [] })
    route.query = { tab: 'channels' }
    const page = mountPage(ProductDetail, { projectMode: true })
    await flushPromises()
    expect(page.findAll('.base-modal')).toHaveLength(1)
    expect(page.findAll('.channel-editor-row')).toHaveLength(1)
    expect(page.find('.channel-options').attributes('open')).toBeUndefined()
    expect(page.text()).not.toContain('暂无发行渠道')
    await page.get('[aria-label="渠道名称"]').setValue('官网')
    await page.get('[aria-label="访问或商店链接"]').setValue('https://example.com')
    await page.get('.base-modal form').trigger('submit')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledExactlyOnceWith(7, expect.objectContaining({
      name: 'App', project_ids: [2], channels: [expect.objectContaining({ platform: 'web', name: '官网', public_url: 'https://example.com' })],
    }))
    expect(page.getComponent(ProductEditor).props('open')).toBe(false)
    page.unmount()
  })

  it('waits for project data before opening a deep-linked channel editor', async () => {
    let resolveProduct
    mocks.workspace.mockImplementationOnce(() => new Promise(resolve => { resolveProduct = resolve }))
    route.query = { tab: 'channels' }
    const page = mountPage(ProductDetail, { projectMode: true })
    expect(page.findAll('.base-modal')).toHaveLength(0)
    resolveProduct({ id: 7, project_id: 12, name: 'App', channels: [{ id: 10, platform: 'web', name: 'Existing website', publish_status: 'published', public_url: 'https://example.com' }] })
    await flushPromises()
    expect(page.findAll('.channel-editor-row')).toHaveLength(1)
    expect(page.get('[aria-label="渠道名称"]').element.value).toBe('Existing website')
    expect(page.get('[aria-label="访问或商店链接"]').element.value).toBe('https://example.com')
    page.unmount()
  })

  it('retains channel edits and metadata after a save failure and supports retry', async () => {
    mocks.get.mockResolvedValue({ id: 7, name: 'App', channels: [{ id: 1, platform: 'web', name: 'Website', release_unit_id: 0, publish_status: 'in_review', online_version: '1.0', pending_version: '1.1', app_identifier: 'app-id', admin_url: 'https://admin.example.com', notes: 'Existing notes' }], projects: [{ id: 2 }], applications: [{ id: 4 }] })
    mocks.update.mockRejectedValueOnce(new Error('保存失败'))
    route.query = { tab: 'channels' }
    const page = mountPage(ProductDetail)
    await flushPromises()
    await page.get('[aria-label="渠道名称"]').setValue('Updated website')
    await page.getComponent(ProductEditor).get('form').trigger('submit')
    await flushPromises()
    expect(page.getComponent(ProductEditor).props('open')).toBe(true)
    expect(page.get('[aria-label="渠道名称"]').element.value).toBe('Updated website')
    expect(page.text()).toContain('保存失败')
    expect(mocks.update).toHaveBeenCalledWith(7, expect.objectContaining({
      project_ids: [2], application_ids: [4], channels: [expect.objectContaining({ id: 1, name: 'Updated website', release_unit_id: 0, publish_status: 'in_review', online_version: '1.0', pending_version: '1.1', app_identifier: 'app-id', admin_url: 'https://admin.example.com', notes: 'Existing notes' })],
    }))
    await page.getComponent(ProductEditor).get('form').trigger('submit')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledTimes(2)
    expect(page.getComponent(ProductEditor).props('open')).toBe(false)
    page.unmount()
  })

  it('adds and removes channels in the same form without mutating the original product', async () => {
    const product = reactive({ id: 7, name: 'App', channels: [{ id: 1, platform: 'web', name: 'Existing', release_unit_id: 9, publish_status: 'draft' }], release_units: [{ id: 9, name: 'Web client' }] })
    const editor = mount(ProductEditor, { props: { open: true, product, initialTab: 'channels' }, global: { stubs: { Teleport: true } } })
    await editor.findAll('button').find(button => button.text() === '添加渠道').trigger('click')
    expect(editor.findAll('.channel-editor-row')).toHaveLength(2)
    await editor.findAll('[aria-label="渠道名称"]')[1].setValue('New website')
    await editor.findAll('[aria-label="移除发行渠道"]')[0].trigger('click')
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[0][0].channels).toEqual([expect.objectContaining({ name: 'New website', platform: 'web' })])
    expect(product.channels).toEqual([{ id: 1, platform: 'web', name: 'Existing', release_unit_id: 9, publish_status: 'draft' }])
    await editor.get('[aria-label="移除发行渠道"]').trigger('click')
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[1][0].channels).toEqual([])
    expect(editor.text()).toContain('暂无发行渠道')
    editor.unmount()
  })

  it('preserves release unit scope and reveals optional URL validation errors', async () => {
    const product = { id: 7, name: 'App', channels: [{ id: 1, platform: 'web', release_unit_id: null, publish_status: 'draft' }, { id: 2, platform: 'web', release_unit_id: 0, publish_status: 'draft' }, { id: 3, platform: 'web', release_unit_id: 9, publish_status: 'draft' }], release_units: [{ id: 9, name: 'Web client' }] }
    const editor = mount(ProductEditor, { props: { open: true, product, initialTab: 'channels' }, global: { stubs: { Teleport: true } } })
    await editor.get('form').trigger('submit')
    expect(editor.emitted('save')[0][0].channels.map(channel => channel.release_unit_id)).toEqual([null, 0, 9])
    await editor.findAll('[aria-label="管理后台链接"]')[0].trigger('invalid')
    expect(editor.findAll('.channel-options')[0].element.open).toBe(true)
    editor.unmount()
  })

  it('limits channel additions to the backend maximum', async () => {
    const product = { id: 7, channels: Array.from({ length: 30 }, (_, index) => ({ id: index + 1, platform: 'web', publish_status: 'draft' })) }
    const page = mount(ProductEditor, { props: { open: true, product, initialTab: 'channels' }, global: { stubs: { Teleport: true } } })
    const add = page.findAll('button').find(button => button.text() === '添加渠道')
    expect(add.attributes('disabled')).toBeDefined()
    await add.trigger('click')
    expect(page.findAll('.channel-editor-row')).toHaveLength(30)
    page.unmount()
  })
})
