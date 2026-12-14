import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import DatabaseTaskDialog from './DatabaseTaskDialog.vue'

const api = vi.hoisted(() => ({ controlDatabaseOperation: vi.fn(), getDatabaseOperation: vi.fn(), getDatabaseOperations: vi.fn() }))
vi.mock('../../api/databases.js', () => api)
const wrappers = []
const button = (wrapper, text) => wrapper.findAll('button').find(item => item.text() === text)
beforeEach(() => {
  vi.clearAllMocks()
  api.getDatabaseOperations.mockResolvedValue({ items: [{ id: 7, kind: 'migrate', status: 'running', phase_name: '导入数据库' }], total: 1 })
  api.getDatabaseOperation.mockResolvedValue({ task: { id: 7, kind: 'migrate', status: 'running', phase: 2, progress: '执行中', phase_name: '导入数据库' }, phases: ['检查', '导出', '导入', '核验'], logs: [] })
  api.controlDatabaseOperation.mockResolvedValue({})
})
afterEach(() => wrappers.splice(0).forEach(wrapper => wrapper.unmount()))

describe('durable database task controls', () => {
  it('replaces stale provisioning progress when the task succeeds and retains the logs', async () => {
    const progress = '业务数据库和账号已就绪，正在写入上线模板'
    const task = { id: 16, kind: 'provision', status: 'running', phase: 1, result: progress }
    const phases = ['检查或创建数据库和账号', '注入应用模板配置']
    api.getDatabaseOperation.mockResolvedValue({ task, phases, logs: [] })
    const wrapper = mount(DatabaseTaskDialog, { props: { open: true, taskID: 16 }, global: { stubs: { Teleport: true } } })
    wrappers.push(wrapper)
    await flushPromises()
    expect(wrapper.text()).toContain(progress)

    api.getDatabaseOperation.mockResolvedValue({
      task: { ...task, status: 'succeeded', phase: 2, progress },
      phases,
      logs: [{ created_at: '2026-12-13T06:41:27Z', message: '注入应用模板配置：完成' }],
    })
    await wrapper.get('[aria-label="刷新任务详情"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('上线模板已更新')
    expect(wrapper.text()).not.toContain(progress)
    expect(wrapper.get('.task-logs').text()).toContain('注入应用模板配置：完成')
  })

  it.each([{ schemas: 'app,bill' }, { schemas: ['app', 'bill'] }])('renders discovered schemas $schemas and each replication thread accurately', async ({ schemas }) => {
    api.getDatabaseOperation.mockResolvedValue({ task: { id: 7, kind: 'replication_discover', status: 'succeeded', phase: 1, result: JSON.stringify({ schemas, io_running: true, sql_running: false, lag_seconds: null }) }, phases: [], logs: [] })
    const wrapper = mount(DatabaseTaskDialog, { props: { open: true, taskID: 7 }, global: { stubs: { Teleport: true } } }); wrappers.push(wrapper)
    await flushPromises()
    expect(wrapper.text()).toContain('业务数据库：app、bill')
    expect(wrapper.text()).toContain('复制接收线程：运行中；执行线程：未运行；延迟：未知')
  })

  it('loads the selected task and requests checkpoint pause', async () => {
    const wrapper = mount(DatabaseTaskDialog, { props: { open: true, taskID: 7 }, global: { stubs: { Teleport: true } } }); wrappers.push(wrapper)
    await flushPromises()
    expect(api.getDatabaseOperation).toHaveBeenCalledWith(7)
    expect(wrapper.text()).toContain('核验')
    api.getDatabaseOperation.mockResolvedValue({ task: { id: 7, kind: 'migrate', status: 'running', pause_requested: true, phase: 2 }, phases: [], logs: [] })
    await button(wrapper, '暂停').trigger('click'); await flushPromises()
    expect(api.controlDatabaseOperation).toHaveBeenCalledWith(7, 'pause')
    expect(button(wrapper, '等待检查点暂停').attributes('disabled')).toBeDefined()
  })

  it('returns to the originating database binding dialog when opened from provisioning', async () => {
    const wrapper = mount(DatabaseTaskDialog, { props: { open: true, taskID: 42, returnToProvision: true }, global: { stubs: { Teleport: true } } })
    wrappers.push(wrapper)
    await flushPromises()

    await button(wrapper, '返回数据库绑定').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(api.getDatabaseOperations).not.toHaveBeenCalled()
  })

  it('requires confirmation before cancellation and disables repeat actions while submitting', async () => {
    const wrapper = mount(DatabaseTaskDialog, { props: { open: true, taskID: 7 }, global: { stubs: { Teleport: true } } }); wrappers.push(wrapper)
    await flushPromises()
    await button(wrapper, '终止').trigger('click')
    expect(api.controlDatabaseOperation).not.toHaveBeenCalled()
    let finish
    api.controlDatabaseOperation.mockImplementation(() => new Promise(resolve => { finish = resolve }))
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    expect(wrapper.get('[data-testid="confirm-dialog-confirm"]').attributes('disabled')).toBeDefined()
    expect(api.controlDatabaseOperation).toHaveBeenCalledWith(7, 'cancel')
    finish({}); await flushPromises()
  })
})

it('paginates tasks and replaces the list with a separate detail view', async () => {
  api.getDatabaseOperations.mockResolvedValue({ items: [{ id: 7, kind: 'migrate', status: 'running' }], total: 24 })
  const wrapper = mount(DatabaseTaskDialog, { props: { open: true }, global: { stubs: { Teleport: true } } }); wrappers.push(wrapper)
  await flushPromises()
  expect(api.getDatabaseOperations).toHaveBeenLastCalledWith({ resource: '', status: '', limit: 10, offset: 0 })
  await wrapper.get('[aria-label="下一页"]').trigger('click'); await flushPromises()
  expect(api.getDatabaseOperations).toHaveBeenLastCalledWith({ resource: '', status: '', limit: 10, offset: 10 })
  await button(wrapper, '查看').trigger('click'); await flushPromises()
  expect(wrapper.find('.task-table').exists()).toBe(false)
  expect(wrapper.text()).toContain('返回任务列表')
  await button(wrapper, '返回任务列表').trigger('click'); await flushPromises()
  expect(wrapper.find('.task-table').exists()).toBe(true)
  expect(api.getDatabaseOperations).toHaveBeenLastCalledWith({ resource: '', status: '', limit: 10, offset: 10 })
})
