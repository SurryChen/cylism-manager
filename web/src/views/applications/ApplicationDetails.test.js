import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import ApplicationDetails from './ApplicationDetails.vue'

const routerPush = vi.hoisted(() => vi.fn())
const route = vi.hoisted(() => ({ query: {} }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: routerPush }), useRoute: () => route }))

vi.mock('../../api/index.js', () => ({
  api: {
    get: vi.fn(path => {
      if (path === '/applications/1?releases=false') return Promise.resolve({ application: { id: 1, project_id: 2, environment_id: 3, name: 'order-api', workload_kind: 'deployment', capabilities: ['hysteria2'], project: { name: 'commerce' }, environment: { name: 'production', cluster_id: 2, namespace: 'commerce-prod' } }, releases: [{ id: 3, sequence: 2, image: 'registry.example.com/order-api:2.0.0', status: 'succeeded' }] })
      if (path.startsWith('/applications/1/releases?')) return Promise.resolve({ items: [{ id: 3, sequence: 2, image: 'registry.example.com/order-api:2.0.0', status: 'succeeded' }], total: 1 })
      if (path === '/applications/1/deployment-templates') return Promise.resolve([{ id: 4, name: '标准生产配置', enabled: true, is_default: true, revision: 2, spec: { image: 'registry.example.com/order-api', replicas: 2, container_port: 8080, service: { port: 80 } } }])
      if (path === '/applications/1/deploy-webhook') return Promise.resolve({ enabled: true, configured: false })
      if (path === '/applications/1/endpoints') return Promise.resolve([{ id: 7, domain_id: 4, domain: 'api.example.com', path: '/', service_port: 80, tls_enabled: true, access_mode: 'protected_console' }, { id: 8, domain_id: 5, domain: 'admin.example.com', path: '/console', service_port: 80, tls_enabled: false, access_mode: 'public' }])
      if (path === '/domains?environment_id=3') return Promise.resolve([{ id: 4, hostname: 'api.example.com', enabled: true, certificate: { status: 'Ready' } }, { id: 5, hostname: 'admin.example.com', enabled: true, certificate: { status: 'Ready' } }])
      if (path === '/clusters/2/k8s/configmaps?namespace=commerce-prod&usage=false') return Promise.resolve([])
      if (path === '/k8s/configmaps/commerce-prod/app-config') return Promise.resolve({ data: { 'config.yaml': 'port: 8080' } })
      if (path === '/clusters/2/k8s/secrets?namespace=commerce-prod&usage=false') return Promise.resolve([{ name: 'edge-tls', keys: ['tls.crt', 'tls.key'], type: 'kubernetes.io/tls' }])
      return Promise.resolve([])
    }),
    post: vi.fn(), put: vi.fn(), delete: vi.fn(),
  },
}))

describe('ApplicationDetails view', () => {
  it.each([
    ['/projects/4?tab=overview', '返回项目', '/projects/4?tab=overview'],
    ['/applications?project_id=4&environment_id=3&tab=config', '返回工作台', '/applications?project_id=4&environment_id=3&tab=config'],
    ['//example.com', '返回工作台', '/applications'],
  ])('returns to the navigation source %s', async (returnTo, label, target) => {
    route.query = { return_to: returnTo }
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' }, Teleport: true } },
    })
    try {
      await flushPromises()
      const backLink = wrapper.get('a.back-link')
      expect(backLink.text()).toBe(label)
      expect(backLink.attributes('href')).toBe(target)
    } finally {
      wrapper.unmount()
      route.query = {}
    }
  })

  it('shows the runtime location and opens the unified migration dialog', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation(async (path, options) => {
      if (path === '/applications/1/migration-options') return {
        application: { id: 1, name: 'order-api' }, source: { project_name: 'commerce', environment_name: 'production', namespace: 'commerce-prod' },
        projects: [{ id: 4, name: '用户中心', environments: [{ id: 9, name: 'testing', cluster_id: 2, namespace: 'users-testing' }] }],
        release: { id: 3, version: '2.0.0' }, active_migration: null, migrations: [],
      }
      const result = await originalGet(path, options)
      return path === '/applications/1?releases=false' ? { ...result, active_release: { id: 3, version: '2.0.0' } } : result
    })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('运行位置：commerce / production / commerce-prod')
      expect(wrapper.findAll('button').some(button => button.text() === '迁移到其他项目')).toBe(false)
      expect(wrapper.findAll('button').filter(button => button.text() === '迁移应用')).toHaveLength(1)
      await wrapper.findAll('button').find(button => button.text() === '迁移应用').trigger('click')
      await flushPromises()
      expect(api.get.mock.calls.some(call => call[0] === '/applications/1/migration-options')).toBe(true)
      expect(wrapper.text()).toContain('迁移应用')
      expect(wrapper.text()).toContain('当前运行位置')
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
    }
  })

  it('opens domain management for the current application environment', async () => {
    routerPush.mockClear()
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '访问入口').trigger('click')
    await wrapper.find('.detail-access-card .detail-heading-actions .btn:not(.btn-primary)').trigger('click')
    expect(routerPush).toHaveBeenCalledWith({ path: '/applications/domains', query: {
      project_id: 2, environment_id: 3, application_id: '1', return_tab: 'access',
    } })

    await wrapper.find('.detail-access-card .btn-primary').trigger('click')
    await wrapper.find('.domain-management-link').trigger('click')
    expect(routerPush).toHaveBeenCalledTimes(2)
  })

  it('shows release history on a dedicated application drill-down page', async () => {
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    expect(wrapper.find('.back-link').text()).toContain('返回工作台')
    expect(wrapper.find('.page-title').text()).toBe('order-api')
    expect(wrapper.text()).toContain('Release #2')
    expect(wrapper.text()).toContain('registry.example.com/order-api:2.0.0')
    expect(wrapper.text()).toContain('标准生产配置')
    expect(wrapper.text()).toContain('api.example.com')
    expect(wrapper.text()).toContain('admin.example.com')
    expect(wrapper.find('.application-settings-section').exists()).toBe(false)
    expect(wrapper.find('.section-tabs-actions [aria-label="应用设置"]').exists()).toBe(true)
    expect(wrapper.find('.capability-list').exists()).toBe(false)
    expect(wrapper.find('.detail-config-card > :first-child').classes()).toContain('template-section')
    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    await flushPromises()
    expect(wrapper.find('.deploy-webhook-modal').exists()).toBe(false)
    expect(wrapper.get('.template-table').classes()).toContain('data-table--nowrap')
    await wrapper.find('[aria-label="应用设置"]').trigger('click')
    expect(wrapper.find('[aria-label="工作负载类型"].select-menu-native').element.value).toBe('deployment')
  })

  it('manages a per-application deploy webhook from deployment configuration', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation((path, options) => path === '/applications/1/deploy-webhook'
      ? Promise.resolve({ enabled: true, configured: false }) : originalGet(path, options))
    api.post.mockReset()
    api.post.mockResolvedValue({ secret: 'generated-secret', enabled: true, configured: true })
    api.delete.mockReset()
    api.delete.mockResolvedValue({ enabled: false, configured: false })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
      const settingsButton = wrapper.findAll('.template-section button').find(button => button.text() === '自动发布设置')
      await settingsButton.trigger('click')
      await flushPromises()
      const dialog = () => wrapper.get('.deploy-webhook-modal')
      expect(dialog().get('.badge').text()).toBe('待配置密钥')
      expect(dialog().get('[aria-label="自动发布回调地址"]').element.value).toContain('/api/applications/1/deployments')

      await dialog().get('.base-modal-actions .btn').trigger('click')
      await dialog().get('.base-modal-actions .btn-primary').trigger('click')
      await flushPromises()
      expect(api.post).toHaveBeenCalledWith('/applications/1/deploy-webhook/secret')
      expect(dialog().text()).toContain('generated-secret')

      await dialog().get('.base-modal-actions .btn-primary').trigger('click')
      expect(dialog().get('.badge').text()).toBe('已启用')
      expect(dialog().text()).not.toContain('generated-secret')
      await dialog().get('.base-modal-actions .btn-danger').trigger('click')
      await dialog().get('.base-modal-actions .btn-danger').trigger('click')
      await flushPromises()
      expect(api.delete).toHaveBeenCalledWith('/applications/1/deploy-webhook')
      expect(dialog().get('.badge').text()).toBe('已关闭')
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
    }
  })

  it('lets an administrator opt into callbacks when production defaults to off', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation((path, options) => path === '/applications/1/deploy-webhook'
      ? Promise.resolve({ enabled: false, configured: true }) : originalGet(path, options))
    api.post.mockReset().mockResolvedValueOnce({ secret: 'new-production-secret', enabled: true, configured: true })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await flushPromises()
      await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
      await wrapper.findAll('.template-section button').find(button => button.text() === '自动发布设置').trigger('click')
      await flushPromises()
      const dialog = () => wrapper.get('.deploy-webhook-modal')
      expect(dialog().get('.badge').text()).toBe('已关闭')
      expect(dialog().find('.deploy-webhook-example').exists()).toBe(false)
      expect(dialog().get('.base-modal-actions .btn').text()).toBe('开启并生成密钥')
      await dialog().get('.base-modal-actions .btn').trigger('click')
      expect(dialog().text()).toContain('原有回调密钥将立即失效')
      await dialog().get('.base-modal-actions .btn-primary').trigger('click')
      await flushPromises()
      expect(api.post).toHaveBeenCalledWith('/applications/1/deploy-webhook/secret')
      await dialog().get('.base-modal-actions .btn-primary').trigger('click')
      expect(dialog().get('.badge').text()).toBe('已启用')
      expect(dialog().find('.deploy-webhook-example').exists()).toBe(true)
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
    }
  })

  it('allows retrying when deploy webhook status cannot be loaded', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    const getWebhookStatus = vi.fn()
      .mockRejectedValueOnce(new Error('API 路径不存在'))
      .mockResolvedValueOnce({ enabled: false, configured: false })
    api.get.mockImplementation((path, options) => path === '/applications/1/deploy-webhook'
      ? getWebhookStatus() : originalGet(path, options))
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
      await wrapper.findAll('.template-section button').find(button => button.text() === '自动发布设置').trigger('click')
      await flushPromises()
      const dialog = () => wrapper.get('.deploy-webhook-modal')
      expect(dialog().get('.badge').text()).toBe('读取失败')
      await wrapper.get('[data-testid="dismiss-error-notice"]').trigger('click')
      const retry = dialog().get('.base-modal-actions .btn')
      expect(retry.text()).toBe('重试读取')
      await retry.trigger('click')
      await flushPromises()
      expect(dialog().get('.badge').text()).toBe('已关闭')
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
    }
  })

  it('refreshes release status while the history tab is open and stops after leaving it', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    let status = 'draft'
    api.get.mockImplementation((path, options) => path.startsWith('/applications/1/releases?')
      ? Promise.resolve({ items: [{ id: 3, sequence: 2, status }], total: 1 })
      : originalGet(path, options))
    vi.useFakeTimers()
    let wrapper
    try {
      wrapper = mount(ApplicationDetails, {
        props: { applicationID: '1' },
        global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
      })
      await vi.advanceTimersByTimeAsync(0)
      await wrapper.findAll('.section-tab').find(tab => tab.text() === '发布记录').trigger('click')
      await vi.advanceTimersByTimeAsync(0)
      expect(wrapper.find('.detail-releases-card .badge').text()).toBe('draft')

      status = 'succeeded'
      await vi.advanceTimersByTimeAsync(5000)
      expect(wrapper.find('.detail-releases-card .badge').text()).toBe('succeeded')

      await wrapper.findAll('.section-tab').find(tab => tab.text() === '运行概览').trigger('click')
      const requestCount = api.get.mock.calls.filter(([path]) => path.startsWith('/applications/1/releases?')).length
      await vi.advanceTimersByTimeAsync(5000)
      expect(api.get.mock.calls.filter(([path]) => path.startsWith('/applications/1/releases?'))).toHaveLength(requestCount)
    } finally {
      wrapper?.unmount()
      vi.useRealTimers()
      api.get.mockImplementation(originalGet)
    }
  })

  it('restarts the application from its latest successful release', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockReset()
    api.post.mockResolvedValue({ id: 9, sequence: 3, status: 'pending' })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.find('.runtime-toolbar .btn').trigger('click')
    await nextTick()
    expect(wrapper.find('.restart-modal').exists()).toBe(true)
    expect(api.post).not.toHaveBeenCalled()
    await wrapper.find('.restart-modal .btn-primary').trigger('click')
    await nextTick()
    expect(api.post).toHaveBeenCalledWith('/applications/1/restarts')
  })

  it('edits generic application capability labels without modifying templates', async () => {
    const { api } = await import('../../api/index.js')
    api.put.mockReset()
    api.put.mockResolvedValue({ id: 1, name: 'order-api', capabilities: ['hysteria2', 'metrics'] })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.find('[aria-label="应用设置"]').trigger('click')
    expect(wrapper.find('.capability-list input').element.value).toBe('hysteria2')
    await wrapper.find('.capability-section .section-heading .btn').trigger('click')
    await wrapper.findAll('[aria-label="能力标签"]')[1].setValue('metrics')
    await wrapper.find('.capability-section .base-modal-actions .btn-primary').trigger('click')

    expect(api.put).toHaveBeenCalledWith('/applications/1/capabilities', { capabilities: ['hysteria2', 'metrics'] })
    expect(api.put).not.toHaveBeenCalledWith(expect.stringContaining('deployment-templates'), expect.anything())
    expect(wrapper.find('.capability-section').exists()).toBe(false)
    await wrapper.find('[aria-label="应用设置"]').trigger('click')
    expect(wrapper.findAll('[aria-label="能力标签"]').map(input => input.element.value)).toEqual(['hysteria2', 'metrics'])
    wrapper.unmount()
  })

  it('allows an empty capability list and shows capability API errors', async () => {
    const { api } = await import('../../api/index.js')
    api.put.mockReset()
    api.put.mockRejectedValue(new Error('能力标签格式无效'))
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.find('[aria-label="应用设置"]').trigger('click')
    await wrapper.find('.capability-row .icon-button').trigger('click')
    await wrapper.find('.capability-section .base-modal-actions .btn-primary').trigger('click')

    expect(api.put).toHaveBeenCalledWith('/applications/1/capabilities', { capabilities: [] })
    expect(document.body.querySelector('.error-notice')?.textContent).toContain('能力标签格式无效')
    wrapper.unmount()
  })

  it('opens a bound application endpoint through a handoff', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockReset()
    api.post.mockResolvedValue({ handoff_url: 'https://api.example.com/?handoff_code=one-time-code' })
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.endpoint-url')[0].trigger('click')
    expect(api.post).toHaveBeenCalledWith('/applications/1/integration-handoffs', { endpoint_id: 7 })
    expect(open).toHaveBeenCalledWith('https://api.example.com/?handoff_code=one-time-code', '_blank', 'noopener,noreferrer')
    open.mockRestore()
  })

  it('opens a public endpoint directly without requesting a handoff', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockReset()
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.endpoint-url')[1].trigger('click')
    expect(api.post).not.toHaveBeenCalled()
    expect(open).toHaveBeenCalledWith('http://admin.example.com/console', '_blank', 'noopener,noreferrer')
    open.mockRestore()
  })

  it('uses a browser-local address when opening a protected console for local debugging', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockReset()
    api.post.mockResolvedValue({ handoff_url: 'http://localhost:5178/?handoff_code=one-time-code' })
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.find('.endpoint-row .btn').trigger('click')
    await wrapper.find('input[placeholder="http://localhost:5178"]').setValue('http://localhost:5178/console')
    await wrapper.find('.modal form').trigger('submit.prevent')
    expect(api.post).toHaveBeenCalledWith('/applications/1/integration-handoffs', { endpoint_id: 7, redirect_url: 'http://localhost:5178/console' })
    expect(window.localStorage.getItem('cylism.protected-console.local-url:7')).toBe('http://localhost:5178/console')
    open.mockRestore()
  })

  it('serializes row-based startup and environment values into the template spec', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockClear()
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    await wrapper.find('.detail-config-card .btn-primary').trigger('click')
    await wrapper.get('input[placeholder="1.4.2"]').setValue('2.3.4')
    await wrapper.findAll('.editor-nav button').find(button => button.text().includes('服务部署')).trigger('click')
    expect(wrapper.get('#template-deployment').text()).toContain('使用镜像默认配置')
    expect(wrapper.find('#template-deployment .value-list').exists()).toBe(false)
    await wrapper.findAll('#template-deployment button').find(button => button.text() === '编辑启动方式').trigger('click')
    await wrapper.findAll('button').find(button => button.text().includes('添加命令')).trigger('click')
    const addArgument = wrapper.findAll('button').find(button => button.text().includes('添加参数'))
    await addArgument.trigger('click')
    await addArgument.trigger('click')
    const valueLists = wrapper.findAll('.value-list')
    await valueLists[0].find('input').setValue('/usr/bin/chromium-browser')
    await valueLists[1].findAll('input')[0].setValue('--no-sandbox')
    await valueLists[1].findAll('input')[1].setValue('--remote-debugging-port=9222')
    await wrapper.findAll('#template-deployment button').find(button => button.text() === '完成').trigger('click')
    expect(wrapper.get('#template-deployment').text()).toContain('1 项命令 · 2 项参数')
    await wrapper.findAll('.editor-nav button').find(button => button.text().includes('配置与存储')).trigger('click')
    const addVariable = wrapper.findAll('button').find(button => button.text() === '添加变量')
    await addVariable.trigger('click')
    const rows = wrapper.findAll('.environment-entry')
    await rows[0].find('[aria-label="环境变量名称"]').setValue('LOG_LEVEL')
    await rows[0].find('textarea').setValue('debug')
    await wrapper.find('.modal form').trigger('submit.prevent')

    expect(api.post).toHaveBeenCalledWith('/applications/1/deployment-templates', expect.objectContaining({
      default_version: '2.3.4',
      spec: expect.objectContaining({
        command: ['/usr/bin/chromium-browser'],
        args: ['--no-sandbox', '--remote-debugging-port=9222'],
        config: { LOG_LEVEL: 'debug' },
      }),
    }))
  })

  it('groups template fields into deployment sections with a fixed action bar', async () => {
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    const templateRow = wrapper.find('.template-section tbody tr')
    expect(templateRow.text()).not.toContain('绑定数据库')
    expect(templateRow.text()).not.toContain('修改数据库')
    await wrapper.find('.detail-config-card .btn-primary').trigger('click')
    expect(wrapper.findAll('.editor-section-heading h3').map(heading => heading.text())).toEqual(['基础信息', '服务部署', '配置与存储', '资源与健康', '数据库连接与迁移', '服务网络'])
    expect(wrapper.find('#template-editor-form details').exists()).toBe(false)
    await wrapper.findAll('.editor-nav button').find(button => button.text().includes('数据库连接与迁移')).trigger('click')
    expect(wrapper.text()).toContain('尚未绑定主数据库')
    expect(wrapper.text()).toContain('尚未绑定附加数据库')
    expect(wrapper.findAll('.editor-section button').some(button => button.text() === '修改数据库绑定')).toBe(false)
    expect(wrapper.findAll('.editor-section button').some(button => button.text() === '绑定主数据库')).toBe(true)
    expect(wrapper.find('.editor-actions .btn-primary').text()).toBe('保存模板')
    expect(wrapper.find('.editor-actions .btn-primary').attributes('form')).toBe('template-editor-form')
    expect(wrapper.text()).toContain('仅集群内访问；HTTP 服务可通过域名入口暴露。')
    const serviceType = wrapper.findAll('.editor-modal select').find(select => select.findAll('option').some(option => option.element.value === 'LoadBalancer'))
    await serviceType.setValue('LoadBalancer')
    expect(wrapper.text()).toContain('由集群负载均衡器分配外部地址，适用于 TCP 或 UDP 直出。')
  })

  it('opens database binding above the template editor and returns to it on cancel', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation((path, options) => {
      if (path === '/cloud/databases') return Promise.resolve([{ id: 8, name: 'app-mysql', host: 'mysql', port: 3306, status: 'registered' }])
      if (path === '/cloud/databases/execution-nodes?cluster_id=2') return Promise.resolve([{ name: 'worker', database_allowed: true }])
      return originalGet(path, options)
    })
    api.put.mockResolvedValueOnce({ id: 4 })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1', workspaceTab: 'config' },
      attachTo: document.body,
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    try {
      await flushPromises()
      await wrapper.findAll('.template-section button').find(button => button.text() === '编辑').trigger('click')
      const editor = document.body.querySelector('.editor-modal')
      const databaseSection = [...editor.querySelectorAll('.editor-nav button')].find(button => button.textContent.includes('数据库连接与迁移'))
      databaseSection.click()
      await nextTick()
      editor.querySelector('#template-migration .template-group-heading button').click()
      await flushPromises()

      const bindingDialog = [...document.body.querySelectorAll('.base-modal')].find(dialog => dialog.querySelector('.modal-title')?.textContent === '绑定主数据库')
      const editorOverlay = editor.closest('.overlay')
      const bindingOverlay = bindingDialog.closest('.overlay')
      expect(editorOverlay.compareDocumentPosition(bindingOverlay)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
      expect(editorOverlay.hasAttribute('inert')).toBe(true)
      expect(bindingDialog.querySelector('.btn-primary').disabled).toBe(false)

      bindingDialog.querySelector('.base-modal-actions button').click()
      await nextTick()
      expect(bindingDialog.isConnected).toBe(false)
      expect(editor.isConnected).toBe(true)
      expect(editorOverlay.hasAttribute('inert')).toBe(false)
      expect(databaseSection.getAttribute('aria-pressed')).toBe('true')
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
    }
  })

  it('keeps the binding dialog as the return destination of a submitted task', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation((path, options) => {
      if (path === '/cloud/databases') return Promise.resolve([{ id: 8, name: 'app-mysql', host: 'mysql', port: 3306, status: 'registered' }])
      if (path === '/cloud/databases/execution-nodes?cluster_id=2') return Promise.resolve([{ name: 'worker', database_allowed: true }])
      if (path === '/cloud/databases/operations/42') return Promise.resolve({ task: { id: 42, kind: 'provision', status: 'running' }, phases: [], logs: [] })
      return originalGet(path, options)
    })
    api.put.mockResolvedValueOnce({ id: 4 })
    api.post.mockResolvedValueOnce({ id: 42 })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1', workspaceTab: 'config' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await flushPromises()
      await wrapper.findAll('.template-section button').find(button => button.text() === '编辑').trigger('click')
      await wrapper.get('[aria-controls="template-migration"]').trigger('click')
      await wrapper.findAll('#template-migration .template-group-heading button').find(button => button.text() === '新增附加数据库').trigger('click')
      await flushPromises()
      const dialog = () => wrapper.findAll('.base-modal').find(modal => modal.find('.modal-title').text() === '新增附加数据库')
      expect(dialog().get('[placeholder="例如 GAME_DB_READ"]').element.value).toBe('')
      await dialog().get('[placeholder="例如 游戏数据查询"]').setValue('游戏库')
      await dialog().get('[placeholder="例如 GAME_DB_READ"]').setValue('GAME_DB_READ')
      await dialog().get('.btn-primary').trigger('click')
      await flushPromises()
      expect(api.post).toHaveBeenCalledWith('/cloud/databases/operations', expect.objectContaining({ prefix: 'GAME_DB_READ', name: '游戏库', binding_role: 'additional' }))
      const back = wrapper.findAll('button').find(button => button.text() === '返回数据库绑定')
      await back.trigger('click')
      await flushPromises()
      expect(dialog().text()).toContain('#42')
      expect(wrapper.get('[aria-controls="template-migration"]').attributes('aria-pressed')).toBe('true')
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
      api.post.mockReset()
    }
  })

  it('shows database binding details and reveals the password through the audited secret endpoint', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation(async (path, options) => {
      const result = await originalGet(path, options)
      if (path === '/applications/1/deployment-templates') {
        return [{ ...result[0], database_binding: { instance_id: 8, template_id: 4, database_name: 'account_db', username: 'account_app', prefix: 'DATABASE' }, database_instance_name: 'production-mysql' }]
      }
      return result
    })
    api.post.mockResolvedValueOnce({ key: 'DATABASE_PASSWORD', revision: 2, value: 'account-password' })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await flushPromises()
      await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
      await wrapper.find('.template-section tbody tr').findAll('button').find(button => button.text() === '编辑').trigger('click')
      await wrapper.findAll('.editor-nav button').find(button => button.text().includes('数据库连接与迁移')).trigger('click')
      expect(wrapper.get('#template-migration').text()).toContain('更换主数据库')
      expect(wrapper.find('.template-database-facts').text()).not.toContain('旧授权')
      expect(wrapper.find('.template-database-facts').text()).toContain('production-mysql')
      expect(wrapper.find('.template-database-facts').text()).toContain('account_db')
      expect(wrapper.find('.template-database-facts').text()).toContain('account_app')
      expect(wrapper.find('.template-database-facts').text()).not.toContain('account-password')
      await wrapper.get('[aria-label="发布前执行数据库迁移"]').setValue(true)
      expect(wrapper.find('.template-database-facts').text()).not.toContain('沿用原账号')
      await wrapper.get('[aria-label="查看数据库账号密码"]').trigger('click')
      await flushPromises()
      expect(api.post).toHaveBeenCalledWith('/applications/1/deployment-templates/4/secrets/inspect', { key: 'DATABASE_PASSWORD', revision: 2 }, { cache: 'no-store' })
      expect(wrapper.find('.template-database-password-value').text()).toContain('account-password')
      const writeText = vi.fn().mockResolvedValue(undefined)
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
      await wrapper.get('[aria-label="复制数据库账号密码"]').trigger('click')
      expect(writeText).toHaveBeenCalledWith('account-password')
      await wrapper.get('[aria-label="隐藏数据库账号密码"]').trigger('click')
      expect(wrapper.find('.template-database-password-value').text()).not.toContain('account-password')
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
      api.post.mockReset()
    }
  })

  it('saves selected orphan keys with the template revision', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation((path, options) => {
      if (path === '/applications/1/deployment-templates/4?include_unused_secret_keys=true') {
        return Promise.resolve({ revision: 2, unused_secret_keys: ['old-secret'] })
      }
      return originalGet(path, options)
    })
    api.put.mockClear()
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    const clickButton = label => wrapper.findAll('button').find(button => button.text() === label).trigger('click')
    try {
      await flushPromises()
      await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
      await clickButton('编辑')
      await wrapper.get('[aria-controls="template-storage"]').trigger('click')
      await clickButton('清理无引用的敏感配置')
      await flushPromises()
      expect(api.get).toHaveBeenCalledWith('/applications/1/deployment-templates/4?include_unused_secret_keys=true', undefined)
      await wrapper.get('input[value="old-secret"]').setValue(true)
      await clickButton('确认清理选项')
      expect(api.put).not.toHaveBeenCalled()
      await wrapper.get('#template-editor-form').trigger('submit.prevent')
      expect(api.put).toHaveBeenCalledWith('/applications/1/deployment-templates/4', expect.objectContaining({
        revision: 2,
        delete_secret_keys: ['old-secret'],
      }))
    } finally {
      wrapper.unmount()
      api.get.mockImplementation(originalGet)
      api.put.mockClear()
    }
  })

  it('shows one template section at a time and preserves edits across sections', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockReset()
    api.post.mockResolvedValue({})
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.find('.detail-config-card .btn-primary').trigger('click')
      const visibleSections = () => wrapper.findAll('.editor-section').filter(section => section.isVisible()).map(section => section.attributes('id'))
      const selectSection = label => wrapper.findAll('.editor-nav button').find(button => button.text().includes(label)).trigger('click')
      expect(visibleSections()).toEqual(['template-basic'])
      await wrapper.find('[placeholder="标准生产配置"]').setValue('test-template')
      await selectSection('配置与存储')
      expect(visibleSections()).toEqual(['template-storage'])
      expect(wrapper.findAll('#template-storage h4').map(heading => heading.text())).toEqual(['环境变量', '配置文件', '数据卷挂载'])
      expect(wrapper.find('#template-storage details').exists()).toBe(false)
      await wrapper.findAll('#template-storage button').find(button => button.text() === '添加变量').trigger('click')
      await wrapper.find('#template-storage [aria-label="环境变量名称"]').setValue('LOG_LEVEL')
      await wrapper.find('#template-storage textarea').setValue('debug')
      await selectSection('服务网络')
      expect(visibleSections()).toEqual(['template-network'])
      await wrapper.find('[aria-label="DNS 解析策略"].select-menu-native').setValue('1')
      await selectSection('基础信息')
      expect(wrapper.find('[placeholder="标准生产配置"]').element.value).toBe('test-template')
      await wrapper.find('#template-editor-form').trigger('submit.prevent')
      expect(api.post).toHaveBeenCalledWith('/applications/1/deployment-templates', expect.objectContaining({ name: 'test-template', spec: expect.objectContaining({ dns_ndots: 1, config: { LOG_LEVEL: 'debug' } }) }))
    } finally { wrapper.unmount() }
  })

  it('reveals the storage section containing an invalid file mount field', async () => {
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' }, attachTo: document.body,
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.find('.detail-config-card .btn-primary').trigger('click')
      const storage = wrapper.findAll('.editor-nav button').find(button => button.text().includes('配置与存储'))
      await storage.trigger('click')
      const addFile = wrapper.findAll('#template-storage button').find(button => button.text() === '添加文件')
      await addFile.trigger('click')
      const field = wrapper.find('[placeholder="/etc/app/config.yaml"]')
      await wrapper.findAll('.editor-nav button').find(button => button.text().includes('基础信息')).trigger('click')
      expect(wrapper.find('#template-storage').isVisible()).toBe(false)
      await field.trigger('invalid')
      await nextTick()
      expect(wrapper.find('#template-storage').isVisible()).toBe(true)
      expect(field.isVisible()).toBe(true)
      expect(wrapper.find('#template-storage details').exists()).toBe(false)
    } finally { wrapper.unmount() }
  })

  it('keeps an automatic NodePort empty and explains HTTP Ingress setup for TCP ports', async () => {
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    await wrapper.find('.detail-config-card .btn-primary').trigger('click')
    const serviceType = wrapper.findAll('.editor-modal select').find(select => select.findAll('option').some(option => option.element.value === 'NodePort'))
    await serviceType.setValue('NodePort')

    expect(wrapper.find('[aria-label="NodePort"]').element.value).toBe('')
    expect(wrapper.text()).toContain('留空由 Kubernetes 自动分配')
    expect(wrapper.text()).toContain('HTTP 服务发布后，可在「对外域名」绑定已就绪域名')
    expect(wrapper.text()).toContain('Ingress 只转发 HTTP/HTTPS')
  })

  it('serializes multi-protocol Service ports and Secret file projection settings', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockClear()
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    await wrapper.find('.detail-config-card .btn-primary').trigger('click')
    const serviceType = wrapper.findAll('.editor-modal select').find(select => select.findAll('option').some(option => option.element.value === 'LoadBalancer'))
    await serviceType.setValue('LoadBalancer')
    const addPortButton = wrapper.findAll('button').find(button => button.text().includes('添加端口'))
    await addPortButton.trigger('click')
    const servicePorts = wrapper.findAll('.service-port-row')
    await servicePorts[0].find('[aria-label="Service 端口名称"]').setValue('proxy')
    wrapper.vm.templateForm.service.ports[0].protocol = 'UDP'
    await servicePorts[0].find('[aria-label="Service 端口"]').setValue(443)
    await servicePorts[0].find('[aria-label="Target Port"]').setValue(443)
    await servicePorts[1].find('[aria-label="Service 端口名称"]').setValue('api')
    await servicePorts[1].find('[aria-label="Service 端口"]').setValue(8080)
    await wrapper.findAll('button').find(button => button.text() === '添加文件').trigger('click')
    const fileRow = wrapper.find('.file-mount-row')
    const fileSelects = fileRow.findAll('select')
    await fileSelects[0].setValue('secret')
    await nextTick()
    wrapper.vm.templateForm.file_mounts[0].source_name = 'edge-tls'
    wrapper.vm.templateForm.file_mounts[0].key = 'tls.crt'
    await nextTick()
    await wrapper.find('.file-mount-row [placeholder="/etc/app/config.yaml"]').setValue('/run/app/tls/tls.crt')
    await wrapper.find('.modal form').trigger('submit.prevent')

    expect(api.post).toHaveBeenCalledWith('/applications/1/deployment-templates', expect.objectContaining({
      spec: expect.objectContaining({
        health: expect.objectContaining({ readiness_enabled: true, liveness_enabled: false }),
        service: expect.objectContaining({ type: 'LoadBalancer', ports: [
          { name: 'proxy', port: 443, target_port: 443, protocol: 'UDP', node_port: 0 },
          { name: 'api', port: 8080, target_port: 8080, protocol: 'TCP', node_port: 0 },
        ] }),
        file_mounts: [{ source_type: 'secret', source_name: 'edge-tls', key: 'tls.crt', mount_path: '/run/app/tls/tls.crt' }],
      }),
    }))
  })

  it('discards canceled capability edits and migrates workloads only on confirmation', async () => {
    const { api } = await import('../../api/index.js')
    api.put.mockReset()
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.find('[aria-label="应用设置"]').trigger('click')
      await wrapper.find('[aria-label="能力标签"]').setValue('discard-me')
      await wrapper.find('.capability-section .base-modal-actions .btn').trigger('click')
      expect(api.put).not.toHaveBeenCalled()
      await wrapper.find('[aria-label="应用设置"]').trigger('click')
      expect(wrapper.find('[aria-label="能力标签"]').element.value).toBe('hysteria2')
      await wrapper.find('.capability-section .base-modal-actions .btn').trigger('click')
      await wrapper.find('[aria-label="应用设置"]').trigger('click')
      expect(wrapper.find('[aria-label="修改工作负载类型"]').element.disabled).toBe(true)
      await wrapper.find('[aria-label="工作负载类型"].select-menu-native').setValue('statefulset')
      expect(api.put).not.toHaveBeenCalled()
      await wrapper.find('[aria-label="修改工作负载类型"]').trigger('click')
      expect(wrapper.find('.application-settings-modal').exists()).toBe(false)
      expect(wrapper.find('.workload-migration-summary').text()).toBe('Deployment → StatefulSet')
      expect(api.put).not.toHaveBeenCalled()
      await wrapper.find('.workload-editor .base-modal-actions .btn').trigger('click')
      expect(wrapper.find('.application-settings-modal').exists()).toBe(true)
      expect(wrapper.find('[aria-label="工作负载类型"].select-menu-native').element.value).toBe('statefulset')
      await wrapper.find('[aria-label="修改工作负载类型"]').trigger('click')
      api.put.mockResolvedValue({ id: 1, name: 'order-api', workload_kind: 'statefulset' })
      await wrapper.find('.workload-editor .btn-primary').trigger('click')
      await nextTick()
      expect(api.put).toHaveBeenCalledWith('/applications/1/workload-kind', { workload_kind: 'statefulset' })
      expect(wrapper.find('.workload-editor').exists()).toBe(false)
      expect(wrapper.find('.application-settings-modal').exists()).toBe(true)
      expect(wrapper.find('[aria-label="工作负载类型"].select-menu-native').element.value).toBe('statefulset')
      expect(wrapper.find('[aria-label="修改工作负载类型"]').element.disabled).toBe(true)
    } finally { wrapper.unmount() }
  })

  it.each([['', undefined], ['1', 1]])('saves the selected DNS strategy %s on a new template', async (choice, expected) => {
    const { api } = await import('../../api/index.js')
    api.post.mockReset()
    api.post.mockResolvedValue({})
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.find('.detail-config-card .btn-primary').trigger('click')
      const strategy = wrapper.find('[aria-label="DNS 解析策略"].select-menu-native')
      expect(strategy.element.value).toBe('')
      await strategy.setValue(choice)
      await wrapper.find('#template-editor-form').trigger('submit.prevent')
      const payload = api.post.mock.calls.find(([path]) => path === '/applications/1/deployment-templates')[1]
      expect(payload.spec.dns_ndots).toBe(expected)
      expect(Object.hasOwn(payload.spec, 'dns_ndots')).toBe(expected !== undefined)
    } finally { wrapper.unmount() }
  })

  it.each([0, 1, 5])('preserves existing ndots=%s and allows returning to cluster defaults', async value => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation(async (path, options) => {
      const result = await originalGet(path, options)
      return path === '/applications/1/deployment-templates' ? result.map(item => ({ ...item, spec: { ...item.spec, dns_ndots: value } })) : result
    })
    api.put.mockReset()
    api.put.mockResolvedValue({})
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      const edit = () => wrapper.findAll('.template-section .btn').find(button => button.text() === '编辑').trigger('click')
      await edit()
      expect(wrapper.find('[aria-label="DNS 解析策略"].select-menu-native').element.value).toBe(String(value))
      await wrapper.find('#template-editor-form').trigger('submit.prevent')
      await new Promise(resolve => setTimeout(resolve, 0))
      expect(api.put).toHaveBeenLastCalledWith('/applications/1/deployment-templates/4', expect.objectContaining({ spec: expect.objectContaining({ dns_ndots: value }) }))
      await edit()
      await wrapper.find('[aria-label="DNS 解析策略"].select-menu-native').setValue('')
      await wrapper.find('#template-editor-form').trigger('submit.prevent')
      const payload = api.put.mock.calls.at(-1)[1]
      expect(Object.hasOwn(payload.spec, 'dns_ndots')).toBe(false)
    } finally { wrapper.unmount(); api.get.mockImplementation(originalGet) }
  })

  it('serializes host networking from the deployment template', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockClear()
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    await wrapper.find('.detail-config-card .btn-primary').trigger('click')
    await wrapper.find('[aria-label="使用宿主机网络"]').setValue(true)
    await wrapper.find('.modal form').trigger('submit.prevent')

    expect(api.post).toHaveBeenCalledWith('/applications/1/deployment-templates', expect.objectContaining({
      spec: expect.objectContaining({ host_network: true }),
    }))
  })

  it('mounts a template ConfigMap key as a file without creating a separate resource', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockClear()
    api.post.mockResolvedValue({})
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    await wrapper.find('.detail-config-card .btn-primary').trigger('click')
    await wrapper.findAll('button').find(button => button.text() === '添加文件').trigger('click')
    const fileRow = wrapper.find('.file-mount-row')
    await fileRow.find('[aria-label="文件名称"]').setValue('config.yaml')
    await fileRow.find('[aria-label="文件内容"]').setValue('listen: :8080\n')
    await fileRow.find('[aria-label="文件挂载路径"]').setValue('/etc/app/config.yaml')
    await wrapper.find('.modal form').trigger('submit.prevent')
    expect(api.post).toHaveBeenCalledWith('/applications/1/deployment-templates', expect.objectContaining({
      spec: expect.objectContaining({
        config: { 'config.yaml': 'listen: :8080\n' },
        config_file_keys: ['config.yaml'],
        file_mounts: [{ source_type: 'application_config', source_name: '', key: 'config.yaml', mount_path: '/etc/app/config.yaml' }],
      }),
    }))
    expect(api.post).not.toHaveBeenCalledWith('/k8s/configmaps', expect.anything())
  })

  it('marks a current application Secret key for external management', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockClear()
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '部署配置').trigger('click')
    await wrapper.find('.detail-config-card .btn-primary').trigger('click')
    await wrapper.findAll('button').find(button => button.text() === '添加文件').trigger('click')
    const fileRow = wrapper.find('.file-mount-row')
    await fileRow.find('[aria-label="文件来源类型"].select-menu-native').setValue('application_secret')
    await fileRow.find('[aria-label="文件名称"]').setValue('config.yaml')
    await fileRow.find('[aria-label="文件内容"]').setValue('listen: :8443\n')
    wrapper.vm.templateForm.secret_items[0].externally_managed = true
    await fileRow.find('[aria-label="文件挂载路径"]').setValue('/etc/app/config.yaml')
    await wrapper.find('.modal form').trigger('submit.prevent')

    expect(api.post).toHaveBeenCalledWith('/applications/1/deployment-templates', expect.objectContaining({
      spec: expect.objectContaining({
        secrets: { 'config.yaml': 'listen: :8443\n' },
        secret_file_keys: ['config.yaml'],
        secret_managed_keys: ['config.yaml'],
        file_mounts: [{ source_type: 'application_secret', source_name: '', key: 'config.yaml', mount_path: '/etc/app/config.yaml' }],
      }),
    }))
  })

  it('preserves file-only settings, hidden sensitive contents and external references on edit', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    const fileMounts = [
      { source_type: 'application_secret', source_name: '', key: 'env', mount_path: '/app/secrets/env' },
      { source_type: 'secret', source_name: 'edge-tls', key: 'tls.key', mount_path: '/etc/tls/tls.key' },
    ]
    api.get.mockImplementation((path, options) => path === '/applications/1/deployment-templates' ? Promise.resolve([{ id: 4, name: 'default', enabled: true, revision: 2, spec: { image: 'app', replicas: 1, container_port: 8080, config: { LOG_LEVEL: 'info' }, secrets: { env: '' }, secret_file_keys: ['env'], file_mounts: fileMounts } }]) : originalGet(path, options))
    api.put.mockReset()
    api.put.mockResolvedValue({})
    const wrapper = mount(ApplicationDetails, { props: { applicationID: '1' }, global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } } })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.find('.detail-config-card').findAll('button').find(button => button.text() === '编辑').trigger('click')
      await wrapper.find('.modal form').trigger('submit.prevent')
      expect(api.put).toHaveBeenLastCalledWith('/applications/1/deployment-templates/4', expect.objectContaining({ spec: expect.objectContaining({ config: { LOG_LEVEL: 'info' }, secrets: { env: '' }, secret_file_keys: ['env'], file_mounts: fileMounts }) }))
    } finally { api.get.mockImplementation(originalGet); wrapper.unmount() }
  })

  it('submits only changed env settings and clears revealed content when the editor closes', async () => {
    const { api } = await import('../../api/index.js')
    const originalGet = api.get.getMockImplementation()
    api.get.mockImplementation((path, options) => path === '/applications/1/deployment-templates' ? Promise.resolve([{
      id: 4, name: 'default', enabled: true, revision: 2,
      spec: { image: 'app', replicas: 1, container_port: 8080, secrets: { env: '', 'signing.pem': '' }, secret_file_keys: ['env', 'signing.pem'], file_mounts: [
        { source_type: 'application_secret', key: 'env', mount_path: '/app/secrets/env' },
        { source_type: 'application_secret', key: 'signing.pem', mount_path: '/app/secrets/signing.pem' },
      ] },
    }]) : originalGet(path, options))
    api.post.mockReset().mockImplementation((path, body) => Promise.resolve(body.mode === 'content'
      ? { revision: 2, content: 'EXAMPLE PRIVATE CONTENT' }
      : { revision: 2, supported: true, fields: [{ line: 0, name: 'MYSQL_HOST' }, { line: 1, name: 'MYSQL_PASSWORD' }] }))
    api.put.mockReset().mockResolvedValue({})
    const wrapper = mount(ApplicationDetails, { props: { applicationID: '1' }, global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } } })
    const edit = async () => {
      await wrapper.find('.detail-config-card').findAll('button').find(button => button.text() === '编辑').trigger('click')
      await flushPromises()
    }
    try {
      await flushPromises()
      await edit()
      await wrapper.get('[aria-label="编辑文件 env"]').trigger('click')
      await flushPromises()
      await wrapper.find('[aria-label="配置项 MYSQL_HOST 的值"]').setValue('new.svc')
      await wrapper.find('#template-editor-form').trigger('submit.prevent')
      await flushPromises()
      expect(api.put).toHaveBeenLastCalledWith('/applications/1/deployment-templates/4', expect.objectContaining({
        revision: 2,
        secret_file_edits: [{ key: 'env', changes: [{ line: 0, name: 'MYSQL_HOST', value: 'new.svc' }] }],
        spec: expect.objectContaining({ secrets: { env: '', 'signing.pem': '' } }),
      }))
      await edit()
      const privateFile = wrapper.findAll('.file-mount-row')[1]
      await privateFile.get('[aria-label="编辑文件 signing.pem"]').trigger('click')
      await flushPromises()
      await privateFile.findAll('button').find(button => button.text() === '查看并编辑全文').trigger('click')
      await wrapper.findAll('button').find(button => button.text() === '查看并编辑').trigger('click')
      await flushPromises()
      expect(wrapper.find('[aria-label="文件内容"]').element.value).toBe('EXAMPLE PRIVATE CONTENT')
      await wrapper.find('.editor-actions').findAll('button').find(button => button.text() === '取消').trigger('click')
      expect(wrapper.vm.templateForm.secret_items).toEqual([])
      await edit()
      expect(wrapper.find('[aria-label="文件内容"]').exists()).toBe(false)
      expect(wrapper.vm.templateForm.secret_items.every(item => item.value === '' && !item.file_edit)).toBe(true)
    } finally { api.get.mockImplementation(originalGet); wrapper.unmount() }
  })

  it('rejects duplicate configuration names and renaming a saved blank Secret', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockClear()
    const wrapper = mount(ApplicationDetails, { props: { applicationID: '1' }, global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } } })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      await wrapper.find('.detail-config-card .btn-primary').trigger('click')
      wrapper.vm.templateForm.config_items = [{ key: 'HOST', value: 'one' }, { key: 'HOST', value: 'two' }]
      await wrapper.find('.modal form').trigger('submit.prevent')
      expect(wrapper.text()).toContain('配置名称 HOST 重复')
      expect(api.post).not.toHaveBeenCalled()
      wrapper.vm.templateForm.config_items = []
      wrapper.vm.templateForm.secret_items = [{ key: 'renamed', value: '', original_key: 'env' }]
      await wrapper.find('.modal form').trigger('submit.prevent')
      expect(wrapper.text()).toContain('请重新填写内容')
      expect(api.post).not.toHaveBeenCalled()
    } finally { wrapper.unmount() }
  })

  it('creates, edits, and unbinds individual endpoints', async () => {
    const { api } = await import('../../api/index.js')
    api.post.mockReset()
    api.put.mockReset()
    api.delete.mockReset()
    api.post.mockResolvedValue({ id: 9, domain_id: 4, domain: 'api.example.com', path: '/v2', service_port: 80, tls_enabled: true, access_mode: 'public' })
    api.put.mockResolvedValue({ id: 7, domain_id: 4, domain: 'api.example.com', path: '/v3', service_port: 80, tls_enabled: false, access_mode: 'protected_console' })
    api.delete.mockResolvedValue({ id: 7 })
    const wrapper = mount(ApplicationDetails, {
      props: { applicationID: '1' },
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Teleport: true } },
    })
    await new Promise(resolve => setTimeout(resolve, 0))

    await wrapper.findAll('.section-tab').find(tab => tab.text() === '访问入口').trigger('click')
    await wrapper.find('.detail-access-card .btn-primary').trigger('click')
    expect(wrapper.find('[aria-label="访问入口"].select-menu-native').element.value).toBe('record')
    await wrapper.find('.modal .form-select').setValue('4')
    await wrapper.find('.modal .form-input').setValue('/v2')
    await wrapper.find('[aria-label="访问入口"].select-menu-native').setValue('ingress')
    await wrapper.find('.modal .check-row input').setValue(true)
    await wrapper.find('.modal form').trigger('submit.prevent')
    expect(api.post).toHaveBeenCalledWith('/applications/1/endpoints', { domain_id: 4, path: '/v2', service_port: 80, protocol: 'TCP', tls_enabled: true, ingress_enabled: true, access_mode: 'public' })

    await wrapper.findAll('.endpoint-row .btn').find(button => button.text().includes('编辑')).trigger('click')
    await wrapper.find('.modal .form-input').setValue('/v3')
    await wrapper.find('.modal .check-row input').setValue(false)
    await wrapper.find('.modal form').trigger('submit.prevent')
    expect(api.put).toHaveBeenCalledWith('/applications/1/endpoints/7', { domain_id: 4, path: '/v3', service_port: 80, protocol: 'TCP', tls_enabled: false, ingress_enabled: true, access_mode: 'protected_console' })

    await wrapper.find('.endpoint-row .btn-danger').trigger('click')
    expect(api.delete).toHaveBeenCalledWith('/applications/1/endpoints/7')
  })
})
