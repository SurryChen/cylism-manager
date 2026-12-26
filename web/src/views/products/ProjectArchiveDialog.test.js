import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ProjectArchiveDialog from './ProjectArchiveDialog.vue'

const mocks = vi.hoisted(() => ({ preview: vi.fn(), archive: vi.fn() }))
vi.mock('../../api/applications.js', () => ({
  getProjectArchivePreview: mocks.preview,
  archiveProject: mocks.archive,
}))

function mountDialog() {
  return mount(ProjectArchiveDialog, {
    props: { open: true, projectId: 12, projectName: 'grafana' },
    global: { stubs: { Teleport: true } },
  })
}

const preview = {
  project_id: 12, project_name: 'grafana', already_archived: false, can_archive: true, cleanup_available: true,
  blockers: [], warnings: [],
  applications: [{ id: 3, name: 'grafana', environment_name: 'production', namespace: 'project-grafana-production', status: 'uninstalled' }],
  persistent_volume_claims: [{ name: 'grafana-data', namespace: 'project-grafana-production', storage: '1Gi', phase: 'Bound' }],
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.preview.mockResolvedValue(preview)
  mocks.archive.mockResolvedValue({ product: { id: 7, stage: 'archived' } })
})

describe('ProjectArchiveDialog', () => {
  it('archives with retained data by default', async () => {
    const wrapper = mountDialog()
    await flushPromises()
    expect(mocks.preview).toHaveBeenCalledWith(12)
    expect(wrapper.text()).toContain('已卸载')
    await wrapper.get('.archive-check input').setValue(true)
    expect(wrapper.text()).toContain('grafana-data')
    await wrapper.get('.archive-check input').setValue(false)
    await wrapper.get('.base-modal-actions .btn-danger').trigger('click')
    await flushPromises()
    expect(mocks.archive).toHaveBeenCalledWith(12, { cleanup_data: false, confirm_cleanup_data: false })
    expect(wrapper.emitted('archived')).toHaveLength(1)
  })

  it('requires explicit confirmation before deleting archived project volumes', async () => {
    const wrapper = mountDialog()
    await flushPromises()
    const action = () => wrapper.get('.base-modal-actions .btn-danger')
    await wrapper.get('.archive-check input').setValue(true)
    expect(action().text()).toBe('清理数据并归档')
    expect(action().attributes('disabled')).toBeDefined()
    await wrapper.findAll('.archive-check input')[1].setValue(true)
    await action().trigger('click')
    await flushPromises()
    expect(mocks.archive).toHaveBeenCalledWith(12, { cleanup_data: true, confirm_cleanup_data: true })
  })

  it('blocks archive while applications are still deployed', async () => {
    mocks.preview.mockResolvedValue({
      ...preview,
      can_archive: false,
      blockers: ['应用 grafana 尚未卸载'],
      applications: [{ ...preview.applications[0], status: 'active' }],
    })
    const wrapper = mountDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('应用 grafana 尚未卸载')
    expect(wrapper.text()).toContain('待卸载')
    expect(wrapper.get('.base-modal-actions .btn-danger').attributes('disabled')).toBeDefined()
    expect(mocks.archive).not.toHaveBeenCalled()
  })
})
