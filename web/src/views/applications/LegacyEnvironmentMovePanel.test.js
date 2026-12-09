import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { copyProjectEnvironment } from '../../api/applications.js'
import LegacyEnvironmentMovePanel from './LegacyEnvironmentMovePanel.vue'

vi.mock('../../api/applications.js', () => ({ copyProjectEnvironment: vi.fn() }))

const source = { id: 2, project_id: 1, cluster_id: 1, name: 'testing' }
const target = { id: 3, project_id: 1, cluster_id: 1, name: 'production' }
const prepared = { id: 12, phase: 'prepared', ready: true, revision: 'prepared-revision' }
const routed = { id: 12, phase: 'routed', ready: true, route_ready: true, revision: 'routed-revision' }

function mountPanel(checkpoint) {
  return mount(LegacyEnvironmentMovePanel, {
    props: { applicationId: '12', source, target, checkpoint },
    global: { stubs: { Teleport: true } },
  })
}

async function confirmAction(wrapper, label) {
  await wrapper.findAll('button').find(button => button.text() === label).trigger('click')
  await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
  await flushPromises()
}

beforeEach(() => copyProjectEnvironment.mockReset())

describe('LegacyEnvironmentMovePanel', () => {
  it('finishes an already routed application through its existing checkpoint', async () => {
    copyProjectEnvironment.mockResolvedValueOnce([routed]).mockResolvedValueOnce([{ ...routed, phase: 'adopted' }])
    const wrapper = mountPanel(routed)
    await flushPromises()
    expect(wrapper.text()).toContain('待验证公开入口')
    expect(wrapper.text()).toContain('切回')
    await confirmAction(wrapper, '接管')
    expect(copyProjectEnvironment).toHaveBeenNthCalledWith(1, 1, 2, {
      action: 'check', target_environment_id: 3, confirmed: false, applications: [{ id: 12 }],
    })
    expect(copyProjectEnvironment).toHaveBeenNthCalledWith(2, 1, 2, {
      action: 'adopt', target_environment_id: 3, confirmed: true, applications: [{ id: 12, revision: 'routed-revision' }],
    })
    expect(wrapper.emitted('adopted')).toEqual([[{ project_id: 1, environment_id: 3 }]])
    wrapper.unmount()
  })

  it('can switch a routed task back and cancel its prepared target', async () => {
    copyProjectEnvironment.mockResolvedValueOnce([routed]).mockResolvedValueOnce([prepared])
      .mockResolvedValueOnce([{ ...prepared, phase: 'canceling', running: true }])
      .mockResolvedValueOnce([{ id: 12, closed: true, error: '没有可继续的旧迁移任务' }])
    const wrapper = mountPanel(routed)
    await flushPromises()
    await confirmAction(wrapper, '切回')
    await confirmAction(wrapper, '取消预配')
    await wrapper.findAll('button').find(button => button.text() === '刷新状态').trigger('click')
    await flushPromises()
    expect(copyProjectEnvironment.mock.calls.map(([, , request]) => request.action)).toEqual(['check', 'rollback', 'cancel', 'check'])
    expect(wrapper.emitted('closed-task')).toHaveLength(1)
    wrapper.unmount()
  })
})
