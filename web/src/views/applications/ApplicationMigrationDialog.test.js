import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ApplicationMigrationDialog from './ApplicationMigrationDialog.vue'

const api = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn(),
}))
vi.mock('../../api/index.js', () => ({ api }))

const options = {
  application: { id: 1, name: 'order-api' },
  source: { project_name: '自用', environment_name: 'testing', namespace: 'self-testing' },
  projects: [{ id: 4, name: '用户中心', environments: [{ id: 9, name: 'production', cluster_id: 7, namespace: 'users-production' }] }],
  release: { id: 3, version: '1.2.3' },
  active_migration: null,
  migrations: [],
}
const preflight = {
  token: 'preflight-token', version: '1.2.3', release_id: 3,
  source: { project_id: 2, environment_id: 3, namespace: 'self-testing' },
  target: { project_id: 4, project_name: '用户中心', environment_id: 9, environment_name: 'production', cluster_id: 7, namespace: 'users-production' },
  modes: { maintenance: { eligible: true }, parallel: { eligible: false, reasons: ['使用本地卷'] } },
  config_maps: ['app-config'], secrets: ['app-secret'], claims: [], routes: ['api.example.com/'], domains: ['api.example.com'],
  preserved: ['应用 ID', '发布历史'], blockers: [], warnings: [], manual_notes: ['数据库连接需人工确认'], manual_validation: false,
}
const activeTask = {
  id: 5, application_id: 1, mode: 'maintenance', phase: 'preparing', status: 'active', revision: 1, running: false,
  source_project_id: 2, source_environment_id: 3, source_namespace: 'self-testing',
  target_project_id: 4, target_environment_id: 9, target_namespace: 'users-production', version: '1.2.3',
  actions: ['prepare', 'cancel'], config_maps: ['app-config'], secrets: ['app-secret'], claims: [], routes: [],
  logs: [{ id: 1, phase: 'preparing', level: 'info', message: '已创建迁移任务', created_at: '2026-12-22T05:00:00Z' }],
  preflight: { target: preflight.target },
}

describe('ApplicationMigrationDialog', () => {
  it('preflights a cross-project target, creates a migration and shows running status with logs', async () => {
    api.get.mockImplementation(path => path === '/applications/1/migration-options' ? Promise.resolve(options) : Promise.resolve(null))
    api.post.mockImplementation(path => {
      if (path === '/applications/1/migrations/preflight') return Promise.resolve(preflight)
      if (path === '/applications/1/migrations') return Promise.resolve(activeTask)
      if (path === '/applications/1/migrations/5/prepare') return Promise.resolve({ ...activeTask, running: true })
      return Promise.reject(new Error(`unexpected post ${path}`))
    })
    const wrapper = mount(ApplicationMigrationDialog, {
      props: { applicationId: '1' },
      global: { stubs: { Teleport: true } },
    })
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('自用 / testing')
      expect(wrapper.text()).toContain('self-testing')
      expect(wrapper.findAll('.migration-step').map(item => item.text())).toEqual(['1选择目标', '2预检确认', '3执行迁移', '4迁移结果'])
      await wrapper.get('button[aria-label="目标环境"]').trigger('click')
      await wrapper.findAll('[role="option"]').find(option => option.text().includes('production')).trigger('click')
      await wrapper.findAll('button').find(button => button.text() === '检查并预览').trigger('click')
      await flushPromises()
      expect(api.post).toHaveBeenCalledWith('/applications/1/migrations/preflight', { target_environment_id: 9 })
      expect(wrapper.text()).toContain('预检摘要')
      expect(wrapper.text()).toContain('app-config')
      expect(wrapper.text()).toContain('使用本地卷')
      const parallelCard = wrapper.findAll('.mode-card').find(card => card.text().includes('并行验证'))
      expect(parallelCard.attributes('disabled')).toBeDefined()
      await wrapper.findAll('button').find(button => button.text() === '确认并开始迁移').trigger('click')
      await flushPromises()
      expect(api.post.mock.calls.some(call => call[0] === '/applications/1/migrations' && call[1].mode === 'maintenance' && call[1].preflight_token === 'preflight-token')).toBe(true)
      expect(api.post.mock.calls.some(call => call[0] === '/applications/1/migrations/5/prepare')).toBe(true)
      expect(wrapper.text()).toContain('正在自动执行：预配目标环境')
      expect(wrapper.text()).toContain('执行日志')
      expect(wrapper.text()).toContain('已创建迁移任务')
      expect(wrapper.text()).toContain('self-testing')
      expect(wrapper.text()).toContain('users-production')
      expect(wrapper.findAll('button').some(button => button.text() === '开始迁移')).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('keeps actions hidden while waiting for the target and only offers retry after failure', async () => {
    const waiting = { ...activeTask, phase: 'starting', revision: 3, running: false, target_ready: false, detail: '', actions: ['start', 'switch', 'restore'] }
    api.get.mockImplementation(path => path === '/applications/1/migration-options' ? Promise.resolve({ ...options, active_migration: waiting }) : Promise.resolve(null))
    const wrapper = mount(ApplicationMigrationDialog, {
      props: { applicationId: '1' },
      global: { stubs: { Teleport: true } },
    })
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('正在等待目标实例就绪')
      const labels = wrapper.findAll('button').map(button => button.text())
      expect(labels).not.toContain('开始迁移')
      expect(labels).not.toContain('切换入口')
      expect(labels).toContain('恢复源实例')
      await wrapper.unmount()
      const failed = { ...waiting, detail: '源端口校验失败', target_ready: false }
      api.get.mockImplementation(path => path === '/applications/1/migration-options' ? Promise.resolve({ ...options, active_migration: failed }) : Promise.resolve(null))
      const failedWrapper = mount(ApplicationMigrationDialog, {
        props: { applicationId: '1' },
        global: { stubs: { Teleport: true } },
      })
      await flushPromises()
      expect(failedWrapper.text()).toContain('最近错误：源端口校验失败')
      expect(failedWrapper.findAll('button').map(button => button.text())).toContain('重试启动目标实例')
      failedWrapper.unmount()
    } finally {
      wrapper.unmount()
    }
  })

  it('requires explicit confirmation before adoption, then shows result and cleanup', async () => {
    const routed = { ...activeTask, phase: 'routed', revision: 4, actions: ['adopt'] }
    const completed = { ...routed, status: 'completed', completed_at: '2026-12-22T05:05:00Z' }
    api.get.mockImplementation(path => {
      if (path === '/applications/1/migration-options') return Promise.resolve({
        ...options,
        active_migration: routed,
        migrations: [
          { ...routed },
          { ...activeTask, id: 4, status: 'completed', phase: 'routed', cleanup_status: '', target_namespace: 'old-target', source_resources: [{ kind: 'Service', namespace: 'old', name: 'order-api', uid: 'svc' }] },
        ],
      })
      return Promise.resolve(null)
    })
    api.post.mockImplementation(path => {
      if (path === '/applications/1/migrations/5/adopt') return Promise.resolve({ project_id: 4, environment_id: 9, migration: completed })
      if (path === '/applications/1/migrations/5/cleanup/preview') return Promise.resolve({
        migration_id: 5, deletable: 1, skipped: 0, items: [{ kind: 'Service', namespace: 'old', name: 'order-api', uid: 'svc', action: 'delete' }],
      })
      if (path === '/applications/1/migrations/4/cleanup/preview') return Promise.resolve({
        migration_id: 4, deletable: 1, skipped: 0, items: [{ kind: 'Service', namespace: 'old', name: 'order-api', uid: 'svc', action: 'delete' }],
      })
      return Promise.reject(new Error(`unexpected post ${path}`))
    })
    const wrapper = mount(ApplicationMigrationDialog, {
      props: { applicationId: '1' },
      global: { stubs: { Teleport: true } },
    })
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('入口已切换，等待接管')
      const adoptButton = () => wrapper.findAll('button').find(button => button.text() === '确认接管')
      expect(adoptButton().attributes('disabled')).toBeDefined()
      await wrapper.get('.adopt-box input[type="checkbox"]').setValue(true)
      await adoptButton().trigger('click')
      await flushPromises()
      expect(api.post.mock.calls.some(call => call[0] === '/applications/1/migrations/5/adopt' && call[1].confirmed === true)).toBe(true)
      expect(wrapper.emitted('adopted')).toBeUndefined()
      expect(wrapper.text()).toContain('迁移已完成')
      expect(wrapper.text()).toContain('用户中心 / production / users-production')
      expect(wrapper.text()).toContain('执行日志')
      await wrapper.findAll('button').find(button => button.text() === '预览旧资源清单').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('可清理 1 项')
      expect(wrapper.text()).toContain('Service / order-api')
      await wrapper.findAll('button').find(button => button.text() === '完成并返回应用').trigger('click')
      expect(wrapper.emitted('adopted')?.[0]?.[0]).toMatchObject({ project_id: 4, environment_id: 9 })

      await wrapper.get('.history-toggle').trigger('click')
      await wrapper.get('.history-row').trigger('click')
      await wrapper.findAll('button').find(button => button.text() === '预览旧资源清单').trigger('click')
      await flushPromises()
      expect(api.post.mock.calls.some(call => call[0] === '/applications/1/migrations/4/cleanup/preview')).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })
})
