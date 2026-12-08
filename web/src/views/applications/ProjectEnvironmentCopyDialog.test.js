import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { copyProjectEnvironment, createProjectEnvironment } from '../../api/applications.js'
import ProjectEnvironmentCopyDialog from './ProjectEnvironmentCopyDialog.vue'

vi.mock('../../api/applications.js', () => ({
  copyProjectEnvironment: vi.fn(),
  createProjectEnvironment: vi.fn(),
}))

const testing = { id: 2, cluster_id: 1, name: 'testing', kind: 'testing', namespace: 'project-account-testing' }
const production = { id: 3, cluster_id: 1, name: 'production', kind: 'production', namespace: 'project-account-production' }

function mountDialog(environments) {
  return mount(ProjectEnvironmentCopyDialog, {
    props: { project: { id: 1, slug: 'account' }, environments },
    global: { stubs: { Teleport: true } },
  })
}

const click = (wrapper, label) => wrapper.findAll('button').find(button => button.text().startsWith(label)).trigger('click')
const confirm = wrapper => wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')

describe('ProjectEnvironmentCopyDialog', () => {
  it('retries an interrupted preparation and clears its previous error', async () => {
    const app = { id: 12, name: 'account', revision: 'rev-1' }
    copyProjectEnvironment
      .mockResolvedValueOnce([{ ...app, phase: 'preparing', error: 'the object has been modified' }])
      .mockResolvedValueOnce([{ ...app, phase: 'prepared', ready: true }])
    const wrapper = mountDialog([testing, production])
    await click(wrapper, '预检')
    await flushPromises()
    expect(wrapper.text()).toContain('the object has been modified')
    await click(wrapper, '重试预配')
    await confirm(wrapper)
    await flushPromises()
    expect(copyProjectEnvironment).toHaveBeenLastCalledWith(1, 2, {
      action: 'prepare', target_environment_id: 3, confirmed: true,
      applications: [{ id: 12, revision: 'rev-1' }],
    })
    expect(wrapper.text()).not.toContain('the object has been modified')
    expect(wrapper.text()).toContain('目标已就绪')
    wrapper.unmount()
  })

  it('allows preparing replicas while the gateway is rolling out', async () => {
    const app = { id: 12, name: 'account', revision: 'rev-1', cutover_error: 'Traefik 正在更新' }
    const prepared = { ...app, phase: 'prepared', ready: true }
    copyProjectEnvironment
      .mockResolvedValueOnce([app])
      .mockResolvedValueOnce([prepared])
      .mockResolvedValueOnce([{ ...prepared, cutover_error: '' }])
      .mockResolvedValueOnce([{ ...prepared, cutover_error: '', route_ready: true }])
    const wrapper = mountDialog([testing, production])
    await click(wrapper, '预检')
    await flushPromises()
    expect(wrapper.text()).toContain('暂不可切流')
    await wrapper.get('input[type="checkbox"]').setValue(true)
    await click(wrapper, '预配所选')
    await confirm(wrapper)
    await flushPromises()
    expect(copyProjectEnvironment).toHaveBeenLastCalledWith(1, 2, expect.objectContaining({ action: 'prepare' }))
    const switchButton = () => wrapper.findAll('button').find(button => button.text() === '切流')
    expect(switchButton().element.disabled).toBe(true)
    await click(wrapper, '刷新状态')
    await flushPromises()
    expect(switchButton().element.disabled).toBe(true)
    expect(wrapper.text()).not.toContain('配置切流网关')
    await click(wrapper, '准备目标入口')
    await confirm(wrapper)
    await flushPromises()
    expect(copyProjectEnvironment).toHaveBeenLastCalledWith(1, 2, expect.objectContaining({ action: 'prepare_route', confirmed: true }))
    expect(switchButton().element.disabled).toBe(false)
    wrapper.unmount()
  })

  it('creates production in the source cluster and submits a precheck for it', async () => {
    createProjectEnvironment.mockResolvedValueOnce(production)
    copyProjectEnvironment.mockResolvedValueOnce([])
    const wrapper = mountDialog([testing])
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(createProjectEnvironment).toHaveBeenCalledWith(1, { name: 'production', kind: 'production', cluster_id: 1 })
    await click(wrapper, '预检')
    await flushPromises()
    expect(copyProjectEnvironment).toHaveBeenLastCalledWith(1, 2, { action: 'check', target_environment_id: 3 })
    wrapper.unmount()
  })

  it('prepares only selected applications and separates switch, rollback and adoption', async () => {
    const app = { id: 12, name: 'account', version: 'v1', routes: ['account.example.com/'], revision: 'rev-1', secrets: ['account-secret'] }
    const prepared = { ...app, phase: 'prepared', ready: true, route_ready: true }
    const routed = { ...prepared, phase: 'routed' }
    copyProjectEnvironment
      .mockResolvedValueOnce([app, { id: 13, name: 'database', error: '使用数据卷' }])
      .mockResolvedValueOnce([{ ...app, phase: 'prepared', ready: false }])
      .mockResolvedValueOnce([prepared])
      .mockResolvedValueOnce([routed])
      .mockResolvedValueOnce([prepared])
      .mockResolvedValueOnce([routed])
      .mockResolvedValueOnce([{ ...app, phase: 'adopted' }])
    const wrapper = mountDialog([testing, production])
    await click(wrapper, '预检')
    await flushPromises()
    expect(wrapper.findAll('input[type="checkbox"]')).toHaveLength(1)
    await wrapper.get('input[type="checkbox"]').setValue(true)
    await click(wrapper, '预配所选')
    expect(wrapper.text()).toContain('后台任务允许两个环境同时运行')
    await confirm(wrapper)
    await flushPromises()
    expect(copyProjectEnvironment).toHaveBeenLastCalledWith(1, 2, {
      action: 'prepare', target_environment_id: 3, confirmed: true,
      applications: [{ id: 12, revision: 'rev-1' }],
    })
    expect(wrapper.findAll('button').find(button => button.text() === '切流').element.disabled).toBe(true)
    await click(wrapper, '刷新状态')
    await flushPromises()
    for (const [label, action] of [['切流', 'switch'], ['切回', 'rollback'], ['切流', 'switch'], ['接管', 'adopt']]) {
      await click(wrapper, label)
      await confirm(wrapper)
      await flushPromises()
      expect(copyProjectEnvironment).toHaveBeenLastCalledWith(1, 2, expect.objectContaining({ action, confirmed: true }))
    }
    expect(wrapper.text()).toContain('目标环境已接管')
    expect(wrapper.emitted('changed')).toHaveLength(1)
    wrapper.unmount()
  })
})
