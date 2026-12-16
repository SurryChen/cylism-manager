export function migrationForm(migration) {
  return {
    enabled: !!migration?.enabled,
    command_text: (migration?.command || ['/usr/local/bin/cylism-migrate']).join('\n'),
    directory: migration?.directory || '/app/migrations',
    database_prefix: migration?.database_prefix || 'DATABASE',
    timeout_seconds: migration?.timeout_seconds || 600,
  }
}

export function migrationPayload(form, databasePrefix = form.database_prefix) {
  if (!form.enabled) return undefined
  return {
    enabled: true,
    command: form.command_text.split('\n').map(value => value.trim()).filter(Boolean),
    directory: form.directory.trim(),
    database_prefix: databasePrefix.trim(),
    timeout_seconds: Number(form.timeout_seconds),
  }
}

export function releasePayload(form) {
  return {
    template_id: form.template_id,
    version: form.version,
    ...(form.force_image_pull ? { force_image_pull: true } : {}),
    ...(form.product_version_id ? { product_version_id: Number(form.product_version_id) } : {}),
  }
}
export const releaseStepLabels = {
  validate_image: '检查镜像', preflight: '发布前检查', database_migration: '数据库迁移',
  apply_resources: '更新应用', sync_endpoints: '同步访问入口', wait_ready: '等待应用就绪',
  interrupted: '发布中断',
}
