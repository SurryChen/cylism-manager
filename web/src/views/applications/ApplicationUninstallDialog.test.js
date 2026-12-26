import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ApplicationUninstallDialog from './ApplicationUninstallDialog.vue'

const mocks = vi.hoisted(() => ({ preview: vi.fn(), uninstall: vi.fn() }))
vi.mock('../../api/applications.js', () => ({
  getApplicationUninstallPreview: mocks.preview,
  uninstallApplication: mocks.uninstall,
}))

function mountDialog(props = {}) {
  return mount(ApplicationUninstallDialog, {
    props: { open: true, applicationId: '3', ...props },
    global: { stubs: { Teleport: true } },
  })
}

const preview = {
  application_id: 3, application_name: 'grafana', already_uninstalled: false, can_uninstall: true,
  blockers: [],
  resources: [{ kind: 'Deployment', namespace: 'project-grafana-production', name: 'grafana' }],
  persistent_volume_claims: [
    { name: 'grafana-data', namespace: 'project-grafana-production', storage: '1Gi', phase: 'Bound' },
  ],
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.preview.mockResolvedValue(preview)
  mocks.uninstall.mockResolvedValue({ application: { id: 3, uninstalled_at: '2026-12-26T00:00:00Z' } })
})

describe('ApplicationUninstallDialog', () => {
  it('keeps data by default and requires explicit confirmation before cleanup', async () => {
    const wrapper = mountDialog()
    await flushPromises()
    expect(mocks.preview).toHaveBeenCalledWith('3')
    expect(wrapper.text()).toContain('Deployment')
    const action = () => wrapper.get('.base-modal-actions .btn-danger')
    expect(action().text()).toBe('确认卸载')

    await wrapper.get('.uninstall-check input').setValue(true)
    expect(wrapper.text()).toContain('grafana-data')
    expect(action().text()).toBe('卸载并清理数据')
    expect(action().attributes('disabled')).toBeDefined()
    await wrapper.findAll('.uninstall-check input')[1].setValue(true)
    expect(action().attributes('disabled')).toBeUndefined()
    await action().trigger('click')
    await flushPromises()
    expect(mocks.uninstall).toHaveBeenCalledWith('3', { cleanup_data: true, confirm_cleanup_data: true })
    expect(wrapper.emitted('uninstalled')).toHaveLength(1)
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('sends keep-data uninstall without cleanup confirmation', async () => {
    const wrapper = mountDialog()
    await flushPromises()
    await wrapper.get('.base-modal-actions .btn-danger').trigger('click')
    await flushPromises()
    expect(mocks.uninstall).toHaveBeenCalledWith('3', { cleanup_data: false, confirm_cleanup_data: false })
  })

  it('blocks uninstall when releases or migrations are active', async () => {
    mocks.preview.mockResolvedValue({ ...preview, can_uninstall: false, blockers: ['发布 #1 尚未结束'] })
    const wrapper = mountDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('发布 #1 尚未结束')
    expect(wrapper.get('.base-modal-actions .btn-danger').attributes('disabled')).toBeDefined()
    await wrapper.get('.base-modal-actions .btn-danger').trigger('click')
    expect(mocks.uninstall).not.toHaveBeenCalled()
  })

  it('lets an already uninstalled application close when no resources remain', async () => {
    mocks.preview.mockResolvedValue({ ...preview, already_uninstalled: true, resources: [], persistent_volume_claims: [] })
    const wrapper = mountDialog()
    await flushPromises()
    const action = wrapper.get('.base-modal-actions .btn-danger')
    expect(action.text()).toBe('关闭')
    await action.trigger('click')
    expect(mocks.uninstall).not.toHaveBeenCalled()
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
})
