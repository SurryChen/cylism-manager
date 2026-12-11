import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SelectMenu from '../../components/SelectMenu.vue'
import ApplicationDatabaseProvisionDialog from './ApplicationDatabaseProvisionDialog.vue'

const api = vi.hoisted(() => ({ createDatabaseOperation: vi.fn(), getDatabaseExecutionNodes: vi.fn(), getLegacyEnvironmentDatabaseDefault: vi.fn(), getDatabases: vi.fn() }))
vi.mock('../../api/databases.js', () => api)

const wrappers = []
function render() {
  const wrapper = mount(ApplicationDatabaseProvisionDialog, {
    props: {
      open: true,
      application: { id: 19, environment_id: 7, name: 'cylism-ai', environment: { name: 'production', cluster_id: 5 } },
      template: { id: 3, name: '生产模板' },
    },
    global: { stubs: { Teleport: true } },
  })
  wrappers.push(wrapper)
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.getLegacyEnvironmentDatabaseDefault.mockResolvedValue({ instance: { id: 1, name: '生产 MySQL', host: 'mysql.database.svc', port: 3306 } })
  api.getDatabases.mockResolvedValue([
    { id: 1, name: '生产 MySQL', mode: 'managed', cluster_id: 5, status: 'ready', host: 'mysql.database.svc', port: 3306 },
    { id: 2, name: '迁移目标 RDS', mode: 'external', status: 'registered', admin_username: 'manager', host: 'rds.internal', port: 3306 },
  ])
  api.getDatabaseExecutionNodes.mockResolvedValue([
    { name: 'worker-b', database_allowed: true },
    { name: 'worker-a', database_allowed: true },
    { name: 'control', database_allowed: false },
  ])
  api.createDatabaseOperation.mockResolvedValue({ id: 42 })
})

afterEach(() => wrappers.splice(0).forEach(wrapper => wrapper.unmount()))

describe('application database provisioning', () => {
  it('uses the MySQL instance bound to the app environment and automatically selects an eligible task node', async () => {
    const wrapper = render()
    await flushPromises()

    expect(api.getLegacyEnvironmentDatabaseDefault).toHaveBeenCalledWith(7)
    expect(api.getDatabaseExecutionNodes).toHaveBeenCalledWith(5)
    expect(wrapper.text()).toContain('生产 MySQL')
    expect(wrapper.text()).toContain('cylism_ai')
    expect(wrapper.text()).toContain('svc_cylism_ai')

    await wrapper.findAll('button').find(button => button.text() === '创建数据库并绑定').trigger('click')
    await flushPromises()

    expect(api.createDatabaseOperation).toHaveBeenCalledWith({
      kind: 'provision', environment_id: 7, node_name: 'worker-a',
      database_instance_id: 1, application_id: 19, template_id: 3, prefix: 'DATABASE', database_user: 'svc_cylism_ai', use_existing_database: false, use_existing_account: false,
    })
    expect(wrapper.emitted('created')).toEqual([[42]])
  })

  it('uses an existing migrated schema without renaming or dropping its data', async () => {
    api.getLegacyEnvironmentDatabaseDefault.mockResolvedValueOnce({ instance: { id: 1, name: '生产 MySQL', host: 'mysql.database.svc', port: 3306 } })
    const wrapper = render()
    await flushPromises()
    const instanceSelect = wrapper.findComponent(SelectMenu)
    expect(instanceSelect.props('options')).toHaveLength(2)
    await instanceSelect.vm.$emit('update:modelValue', 2)
    await wrapper.findAll('input[type="checkbox"]')[0].setValue(true)
    await wrapper.get('[aria-label="现有数据库名"]').setValue('account_service')
    await wrapper.findAll('input[type="checkbox"]')[1].setValue(true)
    await wrapper.get('[aria-label="已有数据库账号"]').setValue('account_app')
    await wrapper.get('[aria-label="已有数据库账号密码"]').setValue('account-password')
    await wrapper.findAll('button').find(button => button.text() === '绑定已有数据库和账号').trigger('click')
    await flushPromises()

    expect(api.createDatabaseOperation).toHaveBeenCalledWith(expect.objectContaining({
      environment_id: 7, database_instance_id: 2, use_existing_database: true, database_name: 'account_service',
      use_existing_account: true, database_user: 'account_app', database_password: 'account-password',
    }))
  })
})
