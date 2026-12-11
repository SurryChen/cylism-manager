import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SelectMenu from '../../components/SelectMenu.vue'
import ApplicationDatabaseProvisionDialog from './ApplicationDatabaseProvisionDialog.vue'

const api = vi.hoisted(() => ({ createDatabaseOperation: vi.fn(), getDatabaseExecutionNodes: vi.fn(), getDatabases: vi.fn() }))
vi.mock('../../api/databases.js', () => api)

const wrappers = []
const instances = [
  { id: 1, name: '生产 MySQL', mode: 'managed', cluster_id: 5, host: 'mysql.database.svc', port: 3306, status: 'ready' },
  { id: 2, name: 'RDS', mode: 'external', host: 'rds.internal', port: 3306, admin_username: 'manager', status: 'registered' },
  { id: 3, name: '其他集群 MySQL', mode: 'managed', cluster_id: 8, host: 'other.database.svc', port: 3306, status: 'ready' },
]

function render() {
  const wrapper = mount(ApplicationDatabaseProvisionDialog, {
    props: {
      open: true,
      application: { id: 19, name: 'cylism-ai', environment: { name: 'production', cluster_id: 5 } },
      template: { id: 3, name: '生产模板' },
    },
    global: { stubs: { Teleport: true } },
  })
  wrappers.push(wrapper)
  return wrapper
}

const select = (wrapper, label) => wrapper.findAllComponents(SelectMenu).find(item => item.props('ariaLabel') === label)

beforeEach(() => {
  vi.clearAllMocks()
  api.getDatabases.mockResolvedValue(instances)
  api.getDatabaseExecutionNodes.mockResolvedValue([
    { name: 'worker-b', database_allowed: true },
    { name: 'worker-a', database_allowed: true },
    { name: 'control', database_allowed: false },
  ])
  api.createDatabaseOperation.mockResolvedValue({ id: 42 })
})

afterEach(() => wrappers.splice(0).forEach(wrapper => wrapper.unmount()))

describe('application database provisioning', () => {
  it('lets the app choose a database and automatically uses its cluster and an eligible task node', async () => {
    const wrapper = render()
    await flushPromises()

    expect(api.getDatabaseExecutionNodes).toHaveBeenCalledWith(5)
    expect(select(wrapper, 'MySQL 实例').props('options').map(option => option.value)).toEqual([0, 1, 2])
    await select(wrapper, 'MySQL 实例').vm.$emit('update:modelValue', 1)
    await flushPromises()
    expect(wrapper.text()).toContain('cylism_ai')
    expect(wrapper.text()).toContain('svc_cylism_ai')

    await wrapper.findAll('button').find(button => button.text() === '创建并注入模板').trigger('click')
    await flushPromises()

    expect(api.createDatabaseOperation).toHaveBeenCalledWith({
      kind: 'provision', target: 'instance:1', cluster_id: 5, node_name: 'worker-a',
      application_id: 19, template_id: 3, prefix: 'DATABASE', use_existing_database: false,
    })
    expect(wrapper.emitted('created')).toEqual([[42]])
  })

  it('uses an existing migrated schema without renaming or dropping its data', async () => {
    const wrapper = render()
    await flushPromises()
    await select(wrapper, 'MySQL 实例').vm.$emit('update:modelValue', 2)
    await wrapper.get('input[type="checkbox"]').setValue(true)
    await wrapper.get('[aria-label="现有数据库名"]').setValue('account_service')
    await wrapper.findAll('button').find(button => button.text() === '创建并注入模板').trigger('click')
    await flushPromises()

    expect(api.createDatabaseOperation).toHaveBeenCalledWith(expect.objectContaining({
      target: 'instance:2', use_existing_database: true, database_name: 'account_service',
    }))
  })
})
