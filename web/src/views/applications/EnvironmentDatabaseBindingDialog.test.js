import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SelectMenu from '../../components/SelectMenu.vue'
import EnvironmentDatabaseBindingDialog from './EnvironmentDatabaseBindingDialog.vue'

const databaseAPI = vi.hoisted(() => ({ getDatabases: vi.fn(), getEnvironmentDatabaseBinding: vi.fn(), setEnvironmentDatabaseBinding: vi.fn() }))
const clusterAPI = vi.hoisted(() => ({ getClusters: vi.fn() }))
vi.mock('../../api/databases.js', () => databaseAPI)
vi.mock('../../api/clusters.js', () => clusterAPI)

const wrappers = []
const render = () => {
  const wrapper = mount(EnvironmentDatabaseBindingDialog, {
    props: { open: true, environment: { id: 7, name: 'production', cluster_id: 5, namespace: 'cylism-prod' } },
    global: { stubs: { Teleport: true } },
  })
  wrappers.push(wrapper)
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  databaseAPI.getDatabases.mockResolvedValue([
    { id: 1, name: 'prod-mysql', mode: 'managed', cluster_id: 5, status: 'ready' },
    { id: 2, name: 'test-mysql', mode: 'managed', cluster_id: 8, status: 'ready' },
    { id: 3, name: 'external-rds', mode: 'external', admin_username: 'manager', status: 'registered' },
  ])
  databaseAPI.getEnvironmentDatabaseBinding.mockResolvedValue({ environment_id: 7, instance: null })
  databaseAPI.setEnvironmentDatabaseBinding.mockResolvedValue({ environment_id: 7, instance: { id: 1 }, initialization_tasks: [{ id: 42 }] })
  clusterAPI.getClusters.mockResolvedValue([{ id: 5, name: 'apps' }, { id: 8, name: 'test' }])
})

afterEach(() => wrappers.splice(0).forEach(wrapper => wrapper.unmount()))

describe('environment database binding', () => {
  it('binds one same-cluster MySQL instance to the selected environment', async () => {
    const wrapper = render()
    await flushPromises()
    const select = wrapper.findAllComponents(SelectMenu).find(menu => menu.props('ariaLabel') === '环境 MySQL 实例')
    expect(select.props('options').map(option => option.value)).toEqual([0, 1, 3])
    await select.vm.$emit('update:modelValue', 1)
    await wrapper.findAll('button').find(button => button.text() === '绑定并检查').trigger('click')
    await flushPromises()
    expect(databaseAPI.setEnvironmentDatabaseBinding).toHaveBeenCalledWith(7, 1)
    expect(wrapper.emitted('saved')).toHaveLength(1)
    expect(wrapper.text()).toContain('正在检查并初始化应用数据库')
    await wrapper.findAll('button').find(button => button.text() === '查看初始化任务').trigger('click')
    expect(wrapper.emitted('task')).toEqual([[42]])
  })
})
