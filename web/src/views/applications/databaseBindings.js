export const DATABASE_PRIVILEGE_OPTIONS = [
  { value: 'SELECT', label: '查询' },
  { value: 'INSERT', label: '新增' },
  { value: 'UPDATE', label: '更新' },
  { value: 'DELETE', label: '删除' },
]

const PRIVILEGE_ORDER = DATABASE_PRIVILEGE_OPTIONS.map(option => option.value)
const PRIVILEGE_LABELS = Object.fromEntries(DATABASE_PRIVILEGE_OPTIONS.map(option => [option.value, option.label]))

export function normalizeDatabasePrivileges(values) {
  const selected = new Set((values || []).map(value => String(value).toUpperCase()))
  return PRIVILEGE_ORDER.filter(value => selected.has(value))
}

export function databaseBindingPrivileges(binding) {
  if (!binding) return []
  if (Array.isArray(binding.privileges) && binding.privileges.length) {
    return normalizeDatabasePrivileges(binding.privileges)
  }
  if (binding.access_mode === 'read_only') return ['SELECT']
  if (binding.access_mode === 'read_write') {
    return ['SELECT', 'INSERT', 'UPDATE', ...(binding.allow_delete ? ['DELETE'] : [])]
  }
  return []
}

export function databaseBindingAccessScope(binding) {
  if (!binding) return 'database'
  if (binding.access_scope === 'database' || binding.access_scope === 'tables') return binding.access_scope
  return (binding.tables || []).length ? 'tables' : 'database'
}

export function databasePrivilegeLabels(privileges) {
  return normalizeDatabasePrivileges(privileges).map(value => PRIVILEGE_LABELS[value] || value)
}

export function databaseBindingPermissionSummary(binding) {
  const privileges = databaseBindingPrivileges(binding)
  if (!privileges.length) return '沿用现有权限'
  const operations = databasePrivilegeLabels(privileges).join('、')
  if (databaseBindingAccessScope(binding) === 'tables' && (binding.tables || []).length) {
    return `指定表 ${binding.tables.join('、')} · ${operations}`
  }
  return `整库 · ${operations}`
}

export function databaseBindingKeys(binding) {
  const suffixes = ['HOST', 'PORT', 'NAME', 'USER', 'PASSWORD']
  if (binding.tls) suffixes.push('TLS')
  return suffixes.map(suffix => `${binding.prefix}_${suffix}`)
}
