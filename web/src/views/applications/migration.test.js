import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { migrationForm, migrationPayload, releasePayload } from './migration.js'
import MigrationConfigurationEditor from './MigrationConfigurationEditor.vue'

describe('migration configuration', () => {
 it('saves configuration without persisting a release target', () => {
  const form = migrationForm({ enabled: true, command: ['migrate', '--up'], target: '123' })
  expect(migrationPayload(form)).toEqual({ enabled: true, command: ['migrate', '--up'], directory: '/app/migrations', database_prefix: 'DATABASE', timeout_seconds: 600 })
  expect(migrationPayload(migrationForm())).toBeUndefined()
 })
 it('leaves the migration target to the selected image and preserves release versions as strings', () => {
  const form = { template_id: 2, version: '1.0' }
  expect(releasePayload(form)).toEqual({ template_id: 2, version: '1.0' })
 })
 it('sends the selected formal product version with the matching tag', () => {
  const form = { template_id: 2, product_version_id: 17, version: 'v1.0.0' }
  expect(releasePayload(form)).toEqual({ template_id: 2, version: 'v1.0.0', product_version_id: 17 })
 })
 it('includes force_image_pull only when selected', () => {
  const form = { template_id: 4, version: '0.0.1', force_image_pull: true }
  expect(releasePayload(form)).toEqual({ template_id: 4, version: '0.0.1', force_image_pull: true })
  form.force_image_pull = false
  expect(releasePayload(form)).toEqual({ template_id: 4, version: '0.0.1' })
 })
 it('reveals editable configuration only when enabled', async () => {
  const form = reactive(migrationForm())
  const wrapper = mount(MigrationConfigurationEditor, { props: { form, databasePrefix: 'APP_DB' } })
  expect(wrapper.find('[aria-label="迁移命令"]').exists()).toBe(false)
  await wrapper.get('input[type="checkbox"]').setValue(true)
  await wrapper.get('[aria-label="迁移命令"]').setValue('migrate\n--up')
  expect(migrationPayload(form).command).toEqual(['migrate', '--up'])
  expect(wrapper.text()).toContain('APP_DB_*')
  expect(wrapper.find('[aria-label="迁移数据库连接"]').exists()).toBe(false)
  expect(wrapper.text()).toContain('应用回滚不会撤销 SQL')
  wrapper.unmount()
 })
})
