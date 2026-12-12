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
    const instanceButton = wrapper.get('button[aria-label="目标数据库实例"]')
    expect(instanceButton.text()).toBe('生产 MySQL')
    expect(wrapper.text()).not.toContain('mysql.database.svc:3306')
    expect(wrapper.text()).toContain('cylism_ai')
    expect(wrapper.text()).toContain('svc_cylism_ai')
    await instanceButton.trigger('click')
    expect(wrapper.get('[role="listbox"]').text()).toContain('mysql.database.svc:3306')
    await instanceButton.trigger('click')

    const submit = wrapper.get('.base-modal-actions .btn-primary')
    expect(submit.text()).toBe('创建并绑定')
    await submit.trigger('click')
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
    await wrapper.get('input[name$="-database"][value="true"]').setValue()
    await wrapper.get('input[maxlength="64"]').setValue('account_service')
    await wrapper.get('input[name$="-account"][value="true"]').setValue()
    await wrapper.get('input[maxlength="32"]').setValue('account_app')
    await wrapper.get('input[type="password"]').setValue('account-password')
    const submit = wrapper.get('.base-modal-actions .btn-primary')
    expect(submit.text()).toBe('确认绑定')
    await submit.trigger('click')
    await flushPromises()

    expect(api.createDatabaseOperation).toHaveBeenCalledWith(expect.objectContaining({
      environment_id: 7, database_instance_id: 2, use_existing_database: true, database_name: 'account_service',
      use_existing_account: true, database_user: 'account_app', database_password: 'account-password',
    }))
  })
})
