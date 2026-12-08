import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { enableTraefikCutover, getTraefikCutoverStatus } from '../../api/system-components.js'
import TraefikCutoverSettings from './TraefikCutoverSettings.vue'

vi.mock('../../api/system-components.js', () => ({
  enableTraefikCutover: vi.fn(),
  getTraefikCutoverStatus: vi.fn(),
}))

const button = (wrapper, text) => wrapper.findAll('button').find(item => item.text() === text)

describe('TraefikCutoverSettings', () => {
  it('uses the selected cluster, confirms enabling, and waits for the gateway to be ready', async () => {
    getTraefikCutoverStatus
      .mockResolvedValueOnce({ configured: false, ready: false, can_enable: true, revision: 'r1' })
      .mockResolvedValueOnce({ configured: true, ready: true, can_enable: false, revision: 'r2' })
    enableTraefikCutover.mockResolvedValueOnce({ configured: true, ready: false, can_enable: false, revision: 'r2' })
    const wrapper = mount(TraefikCutoverSettings, { props: { clusterId: 7 }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    expect(getTraefikCutoverStatus).toHaveBeenCalledWith(7)
    await button(wrapper, '启用切流能力').trigger('click')
    expect(wrapper.text()).toContain('受信任的管理员')
    expect(enableTraefikCutover).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(enableTraefikCutover).toHaveBeenCalledWith(7, 'r1')
    expect(wrapper.text()).toContain('等待生效')
    expect(wrapper.emitted('ready')).toBeUndefined()
    await button(wrapper, '刷新状态').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('已就绪')
    expect(wrapper.emitted('ready')).toHaveLength(1)
    wrapper.unmount()
  })
})
