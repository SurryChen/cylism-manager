import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import Applications from './Applications.vue'
import PageBackLink from '../../components/PageBackLink.vue'

vi.mock('../../api/index.js', () => ({
  api: { get: vi.fn().mockResolvedValue([]), post: vi.fn().mockResolvedValue({ id: 1 }), delete: vi.fn().mockResolvedValue({}) }
}))
const route = reactive({ query: { project_id: '1', environment_id: '2' } })
const push = vi.fn()
const replace = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push, replace }), useRoute: () => route }))

beforeEach(async () => {
  const { api } = await import('../../api/index.js')
  route.query = { project_id: '1', environment_id: '2' }
  push.mockReset().mockImplementation(async location => {
    if (location.path === '/applications') route.query = { ...location.query }
  })
  replace.mockReset().mockImplementation(async location => { route.query = { ...location.query } })
  api.get.mockReset()
  api.get.mockResolvedValue([])
  api.post.mockReset()
  api.post.mockResolvedValue({ id: 1 })
  api.delete.mockReset()
  api.delete.mockResolvedValue({})
})


function workspacePage(path, data) {
  const query = new URLSearchParams(path.split('?')[1])
  const apps = data.applications || []
  const rows = query.get('view') === 'access'
    ? apps.flatMap(app => (app.endpoints?.length ? app.endpoints : [null]).map((endpoint, index) => ({ key: app.id + '-' + index, app, endpoint })))
    : apps
  const offset = Number(query.get('offset')) || 0
  const limit = Number(query.get('limit')) || 10
  return { items: rows.slice(offset, offset + limit), total: rows.length, applications_total: apps.length, ready_applications: apps.filter(app => app.runtime?.status === 'running').length, application_names: apps.map(app => app.name) }
}

describe('Applications view', () => {
  it('copies an application into the selected environment and refreshes the runtime overview', async () => {
    const { api } = await import('../../api/index.js')
    const environments = [{ id: 2, name: 'production', cluster_id: 7, namespace: 'commerce-prod' }, { id: 3, name: 'testing', cluster_id: 7, namespace: 'commerce-test' }]
    const copied = { id: 20, environment_id: 2, name: 'order-api', runtime: { status: 'not_released' } }
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments }])
      if (path.startsWith('/workspace/overview')) return Promise.resolve(workspacePage(path, { applications: api.post.mock.calls.length ? [copied] : [] }))
      if (path === '/applications?project_id=1&environment_id=3') return Promise.resolve([{ id: 12, environment_id: 3, name: 'order-api' }])
      return Promise.resolve([])
    })
    api.post.mockResolvedValue(copied)
    const wrapper = mount(Applications, { global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '从其他环境复制应用').trigger('click')
    await flushPromises()
    expect(wrapper.get('#copy-application-form').text()).toContain('production')
    await wrapper.get('#copy-source-application').trigger('click')
    await wrapper.get('[role="option"]').trigger('click')
    expect(wrapper.get('#copy-application-form input[type="checkbox"]').element.checked).toBe(false)
    await wrapper.get('#copy-application-form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/applications/12/copy', {
      source_environment_id: 3, target_environment_id: 2, confirmed: true, include_secrets: false,
    })
    expect(wrapper.find('#copy-application-form').exists()).toBe(false)
    expect(wrapper.get('.workspace-applications-table').text()).toContain('order-api')
    wrapper.unmount()
  })

  it('switches workspace tabs across runtime, releases, configuration, and access', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', cluster_id: 7, namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/releases?')) return Promise.resolve({ items: [{ id: 10, application_id: 3, application_name: 'order-api', version: '1.0.0', image: 'orders:1.0.0', status: 'succeeded', created_at: '2026-10-10T00:00:00Z' }], total: 1 })
      if (path.startsWith('/workspace/overview')) return Promise.resolve(workspacePage(path, {
        applications: [{ id: 3, name: 'order-api', runtime: { status: 'running', ready_pods: 1, total_pods: 1 }, endpoints: [{ domain: 'api.example.com', path: '/', service_port: 80, tls_enabled: true }, { domain: 'record.example.com', path: '/', service_port: 80, ingress_enabled: false }] }],
        releases: [{ id: 10, application_id: 3, application_name: 'order-api', version: '1.0.0', image: 'orders:1.0.0', status: 'succeeded', created_at: '2026-10-10T00:00:00Z' }],
        recent_releases: [],
      }))
      if (path === '/applications/3/deployment-templates') return Promise.resolve([{ id: 4, name: '生产模板', is_default: true, default_version: '1.0.0', spec: { image: 'orders', replicas: 2 } }])
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await flushPromises()

    expect(wrapper.find('.overview-metrics').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="workspace-list"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="workspace-tab-runtime"]').attributes('aria-current')).toBe('page')
    expect(wrapper.text()).toContain('组件就绪 1/1')
    await wrapper.findAll('button').find(button => button.text() === '管理项目环境').trigger('click')
    expect(push).toHaveBeenCalledWith({ path: '/projects/1', query: {
      tab: 'environments', return_to: '/applications?project_id=1&environment_id=2&tab=runtime&application_id=all',
    } })
    expect(api.get).not.toHaveBeenCalledWith('/applications/3/deployment-templates', expect.anything())
    await wrapper.get('[data-testid="workspace-tab-releases"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-testid="workspace-list"]')).toHaveLength(1)
    expect(wrapper.get('.workspace-count').text()).toBe('1 条记录')
    expect(wrapper.text()).toContain('orders:1.0.0')
    await wrapper.get('[data-testid="workspace-tab-config"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-testid="workspace-list"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('生产模板')
    expect(wrapper.text()).toContain('查看配置')
    await wrapper.get('[data-testid="workspace-tab-access"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-testid="workspace-list"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('api.example.com')
    expect(wrapper.text()).toContain('仅记录域名')
    expect(wrapper.text()).toContain('启用 HTTP Ingress')
    wrapper.unmount()
  })

  it.each([true, false])('switches applications in the same workspace and preserves the tab in the URL (single: %s)', async single => {
    const { api } = await import('../../api/index.js')
    const environment = { id: 2, name: 'testing', cluster_id: 7, namespace: 'commerce-test' }
    const order = { id: 3, name: 'order-api', project_id: 1, environment_id: 2, environment }
    const apps = single ? [order] : [order, { ...order, id: 4, name: 'billing-api' }]
    api.get.mockImplementation(async path => {
      if (path === '/projects') return [{ id: 1, name: 'commerce', environments: [environment] }]
      if (path === '/applications?environment_id=2') return [...apps, { ...order, id: 5, name: 'other-project-app', management_project_id: 8 }]
      if (path.startsWith('/workspace/overview')) return workspacePage(path, { applications: apps })
      if (path === '/applications/3?releases=false') return { application: order }
      if (path === '/applications/3/deployment-templates') return [{ id: 4, name: '订单上线模板', spec: { image: 'orders' } }]
      if (path.startsWith('/applications/3/releases?')) return { items: [{ id: 9, version: '1.2.3', status: 'succeeded' }], total: 1 }
      if (path === '/applications/3/deploy-webhook') return { enabled: true, configured: false }
      return []
    })
    const wrapper = mount(Applications, { global: { stubs: {
      ApplicationRuntime: { template: '<div class="test-runtime">当前应用 Pod</div>' },
      Teleport: true,
      RouterLink: { props: ['to'], template: '<a><slot /></a>' },
    } } })
    try {
      await flushPromises()
      if (!single) {
        expect(wrapper.findAll('.workspace-applications-table tbody tr')).toHaveLength(2)
        await wrapper.findAll('button').find(button => button.text() === '查看运行').trigger('click')
        await flushPromises()
      }
      expect(wrapper.get('button[aria-label="应用"]').text()).toBe('order-api')
      expect(wrapper.get('button[aria-label="清空应用"]').exists()).toBe(true)
      expect(wrapper.get('.workspace-header-actions .back-link').text()).toBe('返回应用列表')
      expect(wrapper.get('.workspace-header').classes()).not.toContain('workspace-header-with-back')
      expect(wrapper.findAll('.section-tabs')).toHaveLength(1)
      expect(wrapper.text()).toContain('当前应用 Pod')
      expect(route.query.application_id).toBe('3')
      await wrapper.get('.application-actions summary').trigger('click')
      await wrapper.findAll('.application-actions button').find(button => button.text() === '应用设置').trigger('click')
      expect(wrapper.get('.application-settings-modal').isVisible()).toBe(true)
      await wrapper.get('.application-settings-modal [aria-label="关闭"]').trigger('click')
      await wrapper.get('[data-testid="workspace-tab-config"]').trigger('click')
      await flushPromises()
      expect(route.query).toMatchObject({ project_id: '1', environment_id: '2', application_id: '3', tab: 'config' })
      expect(wrapper.get('.detail-config-card').isVisible()).toBe(true)
      expect(wrapper.get('.detail-config-card').text()).toContain('订单上线模板')
      await wrapper.findAll('button').find(button => button.text() === '镜像仓库').trigger('click')
      expect(route.query).toMatchObject({ tab: 'registries', registry_from: 'config', application_id: '3' })
      await wrapper.findAll('button').find(button => button.text() === '返回应用部署').trigger('click')
      await flushPromises()
      expect(route.query).toMatchObject({ tab: 'config', application_id: '3' })
      expect(route.query.registry_from).toBeUndefined()
      await wrapper.get('[data-testid="workspace-tab-releases"]').trigger('click')
      await flushPromises()
      await wrapper.get('.detail-releases-card tbody tr').trigger('click')
      expect(push).toHaveBeenLastCalledWith({ path: '/applications/3/releases/9', query: { return_to: '/applications?project_id=1&environment_id=2&tab=releases&application_id=3' } })
      expect(wrapper.getComponent(PageBackLink).props('to')).toEqual({
        path: '/applications', query: { project_id: '1', environment_id: '2', application_id: 'all', tab: 'releases' },
      })
      await wrapper.get('button[aria-label="应用"]').trigger('click')
      expect(wrapper.text()).not.toContain('other-project-app')
      expect(wrapper.findAll('[role="option"]').map(option => option.text())).toEqual(apps.map(app => app.name))
      await wrapper.get('button[aria-label="清空应用"]').trigger('click')
      await flushPromises()
      expect(route.query).toMatchObject({ application_id: 'all', tab: 'releases' })
      expect(wrapper.find('button[aria-label="清空应用"]').exists()).toBe(false)
      expect(wrapper.get('button[aria-label="应用"]').text()).toBe('全部应用')
      expect(wrapper.find('.workspace-application-details').exists()).toBe(false)
      await wrapper.get('[data-testid="workspace-tab-runtime"]').trigger('click')
      await flushPromises()
      expect(wrapper.findAll('.workspace-applications-table tbody tr')).toHaveLength(apps.length)
    } finally {
      wrapper.unmount()
    }
  })

  it('opens an old application link in its current project and environment', async () => {
    const { api } = await import('../../api/index.js')
    route.query = { tab: 'access', return_to: '/applications?project_id=1&environment_id=2&return_to=%2Fprojects%2F8%3Ftab%3Denvironments' }
    api.get.mockImplementation(async path => path === '/applications/3?releases=false'
      ? { application: { id: 3, project_id: 1, management_project_id: 8, environment_id: 5 } }
      : [])
    const wrapper = mount(Applications, { props: { legacyApplicationID: '3' }, global: { stubs: { RouterLink: true } } })
    try {
      await flushPromises()
      expect(replace).toHaveBeenCalledWith({ path: '/applications', query: {
        project_id: '8', environment_id: '5', application_id: '3', tab: 'access', return_to: '/projects/8?tab=environments',
      } })
    } finally {
      wrapper.unmount()
    }
  })

  it('shows a dismissible dialog when deleting an associated project fails', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => path === '/projects' ? Promise.resolve([{ id: 1, name: '测试', slug: 'test', environments: [{ id: 2, name: 'production' }] }]) : Promise.resolve([]))
    api.delete.mockRejectedValueOnce(new Error('项目仍关联环境或应用，无法删除'))
    const wrapper = mount(Applications, { props: { section: 'projects' } })
    await flushPromises()

    await wrapper.get('[title="删除项目"]').trigger('click')
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()

    expect(document.body.querySelector('.error-notice')?.textContent).toContain('项目仍关联环境或应用，无法删除')
    expect(wrapper.find('[data-testid="applications-mutation-error"]').exists()).toBe(false)
    document.body.querySelector('[data-testid="dismiss-error-notice"]').click()
    await nextTick()
    expect(document.body.querySelector('.error-notice')).toBeNull()
    expect(wrapper.find('[data-testid="confirm-dialog-confirm"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('requires a project English name when creating a project', async () => {
    const { api } = await import('../../api/index.js')
    const wrapper = mount(Applications, { props: { section: 'projects' } })
    await flushPromises()

    await wrapper.findAll('button').find(button => button.text().includes('新建项目')).trigger('click')
    await wrapper.get('input[placeholder="commerce"]').setValue('commerce')
    await wrapper.get('.modal input[title="仅支持小写英文字母、数字和连字符，最长 40 位"]').setValue('shop')
    await wrapper.get('.modal form').trigger('submit')
    await flushPromises()

    expect(api.post).toHaveBeenCalledWith('/projects', { name: 'commerce', slug: 'shop', description: '' })
    wrapper.unmount()
  })

  it('asks to bind legacy environments before loading cluster runtime', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', cluster_id: 0, namespace: 'commerce-prod' }] }])
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await flushPromises()

    expect(wrapper.text()).toContain('当前环境尚未绑定集群')
    expect(api.get).not.toHaveBeenCalledWith('/workspace/overview?project_id=1&environment_id=2&view=runtime&limit=10&offset=0', expect.anything())
    wrapper.unmount()
  })

  it('deletes an unreleased deployment component after confirmation', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: '测试', environments: [{ id: 2, name: '开发', cluster_id: 7, namespace: 'test-dev' }] }])
      if (path.startsWith('/workspace/overview')) return Promise.resolve(workspacePage(path, { applications: [{ id: 9, name: 'order-api', runtime: { status: 'not_released' } }], domains: [], recent_releases: [] }))
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await flushPromises()
    await wrapper.get('[title="删除部署组件 order-api"]').trigger('click')
    expect(wrapper.text()).toContain('其上线模板和商城导入关联也会删除')
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(api.delete).toHaveBeenCalledWith('/applications/9')
    wrapper.unmount()
  })

  it('keeps the latest workspace data when the route context changes during a request', async () => {
    let resolveFirstWorkspace
    const firstWorkspace = new Promise(resolve => { resolveFirstWorkspace = resolve })
    const { api } = await import('../../api/index.js')
    route.query.project_id = '1'
    route.query.environment_id = '2'
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([
        { id: 1, name: 'first-project', environments: [{ id: 2, name: 'first-env' }] },
        { id: 3, name: 'second-project', environments: [{ id: 4, name: 'second-env' }] },
      ])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return firstWorkspace.then(data => workspacePage(path, data))
      if (path === '/workspace/overview?project_id=3&environment_id=4&view=runtime&limit=10&offset=0') {
        return Promise.resolve(workspacePage(path, { applications: [{ id: 2, name: 'new-api' }], domains: [], recent_releases: [] }))
      }
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await flushPromises()

    route.query.project_id = '3'
    route.query.environment_id = '4'
    await nextTick()
    await flushPromises()
    resolveFirstWorkspace({ applications: [{ id: 1, name: 'old-api' }], domains: [], recent_releases: [] })
    await flushPromises()

    expect(wrapper.text()).toContain('new-api')
    expect(wrapper.text()).not.toContain('old-api')
    wrapper.unmount()
    route.query.project_id = '1'
    route.query.environment_id = '2'
  })

  it('shows the workspace controls and empty state inside one list card', async () => {
    const wrapper = mount(Applications, { global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } } })
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(wrapper.find('.page-title').text()).toBe('应用部署')
    expect(wrapper.text()).not.toContain('暂无应用')
    expect(wrapper.text()).not.toContain('创建应用')
    expect(wrapper.findAll('[data-testid="workspace-list"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="workspace-list"] .empty-state').text()).toContain('请先选择项目与环境')
    expect(wrapper.get('[data-testid="workspace-list"] a[href="/projects"]').text()).toBe('打开项目中心')
    wrapper.unmount()
  })

  it('shows transferred applications in the target project using the original environment', async () => {
    const { api } = await import('../../api/index.js')
    const environment = { id: 2, project_id: 1, name: 'app', cluster_id: 7, namespace: 'project-self-app' }
    route.query.project_id = '4'
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([
        { id: 1, name: '自用', environments: [environment] },
        { id: 4, name: '用户中心', transferred_environments: [environment] },
      ])
      if (path.startsWith('/workspace/overview?project_id=4&environment_id=2&')) {
        return Promise.resolve(workspacePage(path, { applications: [{ id: 13, name: 'cylism-account', active_release: { version: '1.4.2' } }] }))
      }
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('自用 / app')
      expect(wrapper.text()).toContain('cylism-account')
      expect(wrapper.text()).toContain('1.4.2')
      await wrapper.findAll('button').find(button => button.text() === '新建应用').trigger('click')
      const actions = [...document.body.querySelectorAll('.base-modal-actions button')]
      expect(actions.find(button => button.textContent === '从模板导入').disabled).toBe(true)
      expect(actions.find(button => button.textContent === '手动创建').disabled).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })

  it('imports enabled catalog applications into the selected workspace environment', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', cluster_id: 7, namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [], domains: [], recent_releases: [] }))
      if (path === '/application-catalog') return Promise.resolve([
        { id: 10, name: '订单系统', enabled: true, components: [{ name: 'API', application_name: 'orders-api', spec: { container_port: 8080 } }] },
        { id: 11, name: '未启用', enabled: false, components: [] },
      ])
      return Promise.resolve([])
    })
    api.post.mockResolvedValue([{ components: [{}] }])
    const wrapper = mount(Applications)
    await flushPromises()

    const workspaceCard = wrapper.get('[data-testid="workspace-list"]')
    expect(workspaceCard.findAll('.workspace-toolbar-actions button').map(button => button.text())).toEqual(['管理项目环境', '新建应用'])
    await wrapper.findAll('button').find(button => button.text() === '新建应用').trigger('click')
    Array.from(document.body.querySelectorAll('.base-modal-actions button')).find(button => button.textContent === '从模板导入').click()
    await flushPromises()
    const modal = document.body.querySelector('.workspace-import-modal')
    expect(modal.textContent).toContain('commerce · production · commerce-prod')
    expect(modal.textContent).toContain('订单系统')
    expect(modal.textContent).not.toContain('未启用')
    modal.querySelector('input[type="checkbox"]').click()
    await nextTick()
    modal.querySelector('.btn-primary').click()
    await flushPromises()

    expect(api.post).toHaveBeenCalledWith('/application-catalog/import', { project_id: 1, environment_id: 2, item_ids: [10] })
    expect(document.body.querySelector('.workspace-import-modal')).toBeNull()
    expect(wrapper.find('.feedback-banner--success').exists()).toBe(false)
    expect(document.body.querySelector('.error-notice')).toBeNull()
    wrapper.unmount()
  })

  it('blocks catalog import when a component name is already used in the environment', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', cluster_id: 7, namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [{ id: 3, name: 'orders-api' }], domains: [], recent_releases: [] }))
      if (path === '/application-catalog') return Promise.resolve([{ id: 10, name: '订单系统', enabled: true, components: [{ name: 'API', application_name: 'orders-api', spec: { container_port: 8080 } }] }])
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await flushPromises()

    await wrapper.findAll('button').find(button => button.text() === '新建应用').trigger('click')
    Array.from(document.body.querySelectorAll('.base-modal-actions button')).find(button => button.textContent === '从模板导入').click()
    await flushPromises()
    const modal = document.body.querySelector('.workspace-import-modal')
    modal.querySelector('input[type="checkbox"]').click()
    await nextTick()

    expect(modal.textContent).toContain('名称冲突')
    expect(modal.querySelector('.btn-primary').disabled).toBe(true)
    expect(api.post).not.toHaveBeenCalledWith('/application-catalog/import', expect.anything())
    wrapper.unmount()
  })

  it('shows project and environment management when opened from its secondary navigation item', async () => {
    const wrapper = mount(Applications, { props: { section: 'projects' } })
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(wrapper.find('.page-title').text()).toBe('项目与环境')
    expect(wrapper.text()).toContain('新建项目')
    expect(wrapper.text()).not.toContain('暂无项目')
    expect(wrapper.text()).not.toContain('的环境')
    expect(wrapper.find('.card').exists()).toBe(false)
  })

  it('shows each project once and leaves environment details to the project page', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation((path) => {
      if (path === '/projects') {
        return Promise.resolve([{ id: 1, name: 'commerce', slug: 'commerce', default_image_registry: { name: 'hidden-default' }, environments: [
          { id: 2, name: 'production', cluster_id: 7, namespace: 'commerce-prod' },
          { id: 3, name: 'staging', cluster_id: 8, namespace: 'commerce-stage' },
        ] }])
      }
      if (path === '/clusters') return Promise.resolve([{ id: 7, name: '国内' }, { id: 8, name: '海外' }])
      return Promise.resolve([{ id: 3, project_id: 1, environment_id: 2, name: 'order-api' }])
    })
    const wrapper = mount(Applications, { props: { section: 'projects' } })
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(wrapper.findAll('th').map(th => th.text())).toEqual(['项目', '英文名', '说明', '已关联应用', '操作'])
    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(1)
    expect(rows[0].findAll('td').map(cell => cell.text())).toEqual(['commerce', 'commerce', '-', '1', '编辑管理环境删除'])
    expect(wrapper.text()).not.toContain('production')
    expect(wrapper.text()).not.toContain('commerce-prod')
    expect(wrapper.text()).not.toContain('hidden-default')
    expect(wrapper.text()).toContain('编辑')
    expect(wrapper.text()).toContain('删除')
    expect(wrapper.find('.btn-danger').attributes('disabled')).toBeUndefined()
  })

  it('uses the shared select menu for the workspace context', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation((path) => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'project-commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [], domains: [], recent_releases: [], failed_releases: [] }))
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(wrapper.findAll('.context-select')).toHaveLength(0)
    expect(wrapper.findAll('.workspace-picker')).toHaveLength(2)
    const [projectPicker, environmentPicker] = wrapper.findAll('.workspace-picker')
    expect(wrapper.get('[data-testid="workspace-list"] .workspace-toolbar').exists()).toBe(true)
    expect(projectPicker.get('.context-picker-label').text()).toBe('项目')
    expect(environmentPicker.get('.context-picker-label').text()).toBe('环境')
    expect(projectPicker.get('.select-menu-trigger').text()).toContain('commerce')
    expect(environmentPicker.get('.select-menu-trigger').text()).toContain('production')

    await projectPicker.get('.select-menu-trigger').trigger('click')
    const menu = document.body.querySelector('.select-menu-options[aria-label="项目"]')
    expect(menu.textContent).toContain('commerce')
    expect(menu.querySelector('.select-menu-option-description').textContent).toContain('未设置项目说明')
    expect(menu.querySelector('.select-menu-option.is-selected').textContent).toContain('commerce')
    wrapper.unmount()
  })

  it('prioritizes application runtime and opens its detail from the workspace', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [{ id: 3, name: 'order-api', workload_kind: 'deployment', endpoint_url: 'https://api.example.com', endpoint_count: 2, runtime: { status: 'running', ready_pods: 1, total_pods: 1 }, active_release: { version: '1.4.0' }, latest_release: { status: 'succeeded', created_at: '2026-08-03T10:00:00Z' } }], domains: [], recent_releases: [{ id: 9, application_id: 3, application_name: 'order-api', sequence: 4, image: 'order-api:1.4.0', status: 'succeeded', created_at: '2026-08-03T10:00:00Z' }] }))
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(wrapper.text()).toContain('运行中')
    expect(wrapper.text()).toContain('1.4.0')
    expect(wrapper.findAll('.workspace-applications-table th').map(header => header.text())).toEqual(['部署组件', '运行状态', 'Pod 就绪', '运行版本', '最近发布', '操作'])
    expect(wrapper.findAll('.workspace-applications-table tbody tr:first-child td').map(cell => cell.text()).slice(0, 3)).toEqual(['order-api', '运行中', '1/1'])
    expect(wrapper.text()).toContain('查看运行')
    expect(wrapper.text()).not.toContain('https://api.example.com')
  })

  it('loads selectable application templates for a release', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation((path) => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [{ id: 3, project_id: 1, environment_id: 2, name: 'order-api', project: { id: 1, name: 'commerce', default_image_registry_id: 12 }, environment: { name: 'production', namespace: 'commerce-prod' } }], domains: [], recent_releases: [], failed_releases: [] }))
      if (path === '/applications/3/deployment-templates') return Promise.resolve([{ id: 8, name: '标准生产配置', enabled: true, is_default: true, revision: 1, spec: { image: 'harbor.example.com/commerce/order-api', replicas: 2, container_port: 8080, service: { port: 80 } } }])
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(wrapper.text()).toContain('commerce')
    await wrapper.findAll('button').find(button => button.text() === '发布版本').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    const releaseModal = document.body.querySelector('.release-modal')
    expect(releaseModal).not.toBeNull()
    expect(releaseModal.textContent).toContain('标准生产配置')
    expect(releaseModal.querySelector('select').value).toBe('8')
    wrapper.unmount()
  })

  it('publishes an application with an existing template by version only', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation((path) => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [{ id: 3, project_id: 1, environment_id: 2, name: 'order-api', project: { id: 1, name: 'commerce' }, environment: { name: 'production', namespace: 'commerce-prod' } }], domains: [], recent_releases: [], failed_releases: [] }))
      if (path === '/applications/3/deployment-templates') return Promise.resolve([{ id: 8, name: '标准生产配置', enabled: true, is_default: true, revision: 2, spec: { image: 'harbor.example.com/commerce/order-api', replicas: 2, container_port: 8080, service: { port: 80 } } }])
      return Promise.resolve([])
    })
    api.post.mockImplementation(path => Promise.resolve(path.endsWith('/releases/preflight') ? { ready: true, checks: [{ name: '密钥', ok: true, detail: '已配置' }] } : { id: 9 }))
    const wrapper = mount(Applications)
    await new Promise(resolve => setTimeout(resolve, 0))
    await wrapper.findAll('button').find(button => button.text() === '发布版本').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    const releaseModal = document.body.querySelector('.release-modal')
    expect(releaseModal.textContent).toContain('模板 v2')
    expect(releaseModal.querySelector('input[type="number"]')).toBeNull()
    const version = releaseModal.querySelector('input[placeholder="1.4.2"]')
    version.value = '1.2.3'
    version.dispatchEvent(new Event('input'))
    await flushPromises()
    releaseModal.querySelectorAll('button').forEach(button => { if (button.textContent === '检查配置') button.click() })
    await flushPromises()
    await releaseModal.querySelector('form').dispatchEvent(new Event('submit'))
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(api.post).toHaveBeenCalledWith('/applications/3/releases', { template_id: 8, version: '1.2.3' })
    wrapper.unmount()
  })

  it('shows release notes in the version menu and for the selected formal version', async () => {
    const { api } = await import('../../api/index.js')
    const application = { id: 3, project_id: 1, environment_id: 2, name: 'order-api' }
    const notes = '支持数据库绑定\n优化发布预检'
    api.get.mockImplementation(async path => {
      if (path === '/projects') return [{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'commerce-prod' }] }]
      if (path.startsWith('/workspace/overview')) return workspacePage(path, { applications: [application] })
      if (path === '/applications/3/product-versions') return [
        { id: 9, name: '0.0.2', product_name: '用户中心', released_on: '2026-12-12', notes },
        { id: 8, name: '0.0.1', product_name: '用户中心', released_on: '2026-12-10' },
      ]
      return []
    })
    const wrapper = mount(Applications, { global: { stubs: { RouterLink: true, Teleport: true } } })
    try {
      await flushPromises()
      await wrapper.findAll('button').find(button => button.text() === '发布版本').trigger('click')
      await flushPromises()
      const versionPicker = wrapper.get('.release-modal button[aria-label="正式版本"]')
      await versionPicker.trigger('click')
      const options = wrapper.findAll('.release-modal [role="option"]')
      expect(options[0].get('small').text()).toBe('发行日期 2026-12-12 · 支持数据库绑定 优化发布预检')
      expect(options[1].get('small').text()).toBe('发行日期 2026-12-10')
      await options[0].trigger('click')
      expect(wrapper.get('.release-version-notes').element.textContent).toBe(notes)
      await wrapper.get('.release-modal select[aria-label="正式版本"]').setValue('8')
      expect(wrapper.find('.release-version-notes').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('resolves the migration target from the selected image at release time', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation((path) => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [{ id: 3, project_id: 1, environment_id: 2, name: 'order-api', project: { id: 1, name: 'commerce' }, environment: { name: 'production', namespace: 'commerce-prod' } }], domains: [], recent_releases: [], failed_releases: [] }))
      if (path === '/applications/3/deployment-templates') return Promise.resolve([{ id: 8, name: '标准生产配置', enabled: true, is_default: true, revision: 2, spec: { migration: { enabled: true }, image: 'harbor.example.com/commerce/order-api', replicas: 2, container_port: 8080, service: { port: 80 } } }])
      return Promise.resolve([])
    })
    api.post.mockImplementation(path => Promise.resolve(path.endsWith('/releases/preflight') ? { ready: true, checks: [{ name: '密钥', ok: true, detail: '已配置' }] } : { id: 9 }))
    const wrapper = mount(Applications)
    await new Promise(resolve => setTimeout(resolve, 0))
    await wrapper.findAll('button').find(button => button.text() === '发布版本').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))

    const releaseModal = document.body.querySelector('.release-modal')
    expect(releaseModal.textContent).toContain('模板 v2')
    expect(releaseModal.querySelector('input[type="number"]')).toBeNull()
    const version = releaseModal.querySelector('input[placeholder="1.4.2"]')
    expect(releaseModal.querySelector('[aria-label="数据库迁移目标版本"]')).toBeNull()
    expect(releaseModal.textContent).toContain('数据库迁移目标将从所选镜像自动读取')
    await releaseModal.querySelector('[aria-label="重新拉取镜像"]').click()
    version.value = '1.2.3'
    version.dispatchEvent(new Event('input'))
    await flushPromises()
    releaseModal.querySelectorAll('button').forEach(button => { if (button.textContent === '检查配置') button.click() })
    await flushPromises()
    await releaseModal.querySelector('form').dispatchEvent(new Event('submit'))
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(api.post).toHaveBeenCalledWith('/applications/3/releases', { template_id: 8, version: '1.2.3', force_image_pull: true })
    expect(api.post).toHaveBeenCalledWith('/applications/3/releases/preflight', { template_id: 8, version: '1.2.3', force_image_pull: true })
    wrapper.unmount()
  })

  it('allows an empty version when the selected template has a default', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation(path => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [{ id: 3, name: 'order-api' }], domains: [], recent_releases: [] }))
      if (path === '/applications/3/deployment-templates') return Promise.resolve([{ id: 8, name: '默认配置', enabled: true, is_default: true, default_version: '2.3.4', revision: 1, spec: { image: 'example.com/order-api', service: { port: 80 } } }])
      return Promise.resolve([])
    })
    api.post.mockImplementation(path => Promise.resolve(path.endsWith('/releases/preflight') ? { ready: true, checks: [] } : { id: 9 }))
    const wrapper = mount(Applications)
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '发布版本').trigger('click')
    await flushPromises()

    const modal = document.body.querySelector('.release-modal')
    expect(modal.textContent).toContain('留空则使用模板默认版本 2.3.4')
    expect(modal.querySelector('input[placeholder="2.3.4"]').required).toBe(false)
    modal.querySelectorAll('button').forEach(button => { if (button.textContent === '检查配置') button.click() })
    await flushPromises()
    modal.querySelector('form').dispatchEvent(new Event('submit'))
    await flushPromises()

    expect(api.post).toHaveBeenCalledWith('/applications/3/releases', { template_id: 8, version: '' })
    wrapper.unmount()
  })

  it('keeps domain binding out of the version release dialog', async () => {
    const { api } = await import('../../api/index.js')
    api.get.mockImplementation((path) => {
      if (path === '/projects') return Promise.resolve([{ id: 1, name: 'commerce', environments: [{ id: 2, name: 'production', namespace: 'commerce-prod' }] }])
      if (path.startsWith('/workspace/overview?project_id=1&environment_id=2&')) return Promise.resolve(workspacePage(path, { applications: [{ id: 3, project_id: 1, environment_id: 2, name: 'order-api', project: { id: 1, name: 'commerce' }, environment: { name: 'production', namespace: 'commerce-prod' } }], domains: [], recent_releases: [], failed_releases: [] }))
      if (path === '/applications/3/deployment-templates') return Promise.resolve([{ id: 8, name: '标准生产配置', enabled: true, is_default: true, revision: 1, spec: { image: 'harbor.example.com/commerce/order-api', replicas: 1, container_port: 8080, service: { port: 80 } } }])
      return Promise.resolve([])
    })
    const wrapper = mount(Applications)
    await new Promise(resolve => setTimeout(resolve, 0))
    await wrapper.findAll('button').find(button => button.text() === '发布版本').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 0))
    const modalText = document.body.querySelector('.release-modal').textContent
    expect(modalText).not.toContain('公网域名')
    expect(modalText).not.toContain('受管域名')
    expect(modalText).not.toContain('HTTPS')
    wrapper.unmount()
  })
})

vi.mock('../../api/list-pages.js', async importOriginal => {
  const original = await importOriginal()
  const { api } = await import('../../api/index.js')
  const { listPageFixture } = await import('../../test-support/list-page-fixture.js')
  return { ...original, getListPage: async (path, query, options) => {
    const filters = new URLSearchParams()
    for (const key of ['environment_id', 'unassigned']) if (query[key]) filters.set(key, query[key])
    const url = path + (filters.size ? '?' + filters : '')
    return listPageFixture(await api.get(url, options), query)
  } }
})

it('pages workspace views and fetches templates only for the visible configuration page', async () => {
 const { api } = await import('../../api/index.js')
 const apps = Array.from({ length: 24 }, (_, i) => ({ id: i + 1, name: 'app-' + (i + 1), runtime: { status: 'running' } }))
 api.get.mockImplementation(path => {
  if (path === '/projects') return Promise.resolve([{ id: 1, name: 'project', environments: [{ id: 2, cluster_id: 7, name: 'prod' }] }])
  if (path.startsWith('/workspace/overview?')) return Promise.resolve(workspacePage(path, { applications: apps }))
  return Promise.resolve([])
 })
 const wrapper = mount(Applications)
 await flushPromises()
 expect(wrapper.findAll('.workspace-applications-table tbody tr')).toHaveLength(10)
 expect(wrapper.text()).toContain('组件就绪 24/24')
 await wrapper.get('[aria-label="跳转页码"]').setValue(3)
 await wrapper.get('.pagination-controls-jump').trigger('submit')
 await flushPromises()
 expect(wrapper.findAll('.workspace-applications-table tbody tr')).toHaveLength(4)
 expect(wrapper.get('.workspace-applications-table tbody tr').text()).toContain('app-21')
 await wrapper.get('[data-testid="workspace-tab-config"]').trigger('click')
 await flushPromises()
 expect(api.get.mock.calls.some(([path]) => path === '/applications/10/deployment-templates')).toBe(true)
 expect(api.get.mock.calls.some(([path]) => path === '/applications/11/deployment-templates')).toBe(false)
 wrapper.unmount()
})
