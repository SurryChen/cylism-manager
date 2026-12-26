import { describe, expect, it } from 'vitest'
import { databaseBindingAccessScope, databaseBindingPermissionSummary, databaseBindingPrivileges } from './databaseBindings.js'

describe('database binding permission helpers', () => {
  it('reads explicit privileges and scope ahead of legacy fields', () => {
    const binding = {
      privileges: ['DELETE', 'SELECT'],
      access_scope: 'tables',
      tables: ['players'],
      access_mode: 'read_only',
    }
    expect(databaseBindingPrivileges(binding)).toEqual(['SELECT', 'DELETE'])
    expect(databaseBindingAccessScope(binding)).toBe('tables')
    expect(databaseBindingPermissionSummary(binding)).toBe('指定表 players · 查询、删除')
  })

  it('keeps older bindings readable through legacy permission fields', () => {
    expect(databaseBindingPrivileges({ access_mode: 'read_write', allow_delete: true })).toEqual(['SELECT', 'INSERT', 'UPDATE', 'DELETE'])
    expect(databaseBindingAccessScope({ access_mode: 'read_write' })).toBe('database')
    expect(databaseBindingPermissionSummary({ access_mode: 'read_only' })).toBe('整库 · 查询')
    expect(databaseBindingPermissionSummary({ access_mode: 'legacy' })).toBe('沿用现有权限')
  })
})
