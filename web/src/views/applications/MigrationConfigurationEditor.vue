<template>
  <div class="migration-settings">
    <div class="migration-toggle-row">
      <div>
        <h4>发布前迁移</h4>
        <p>使用本次发布镜像执行数据库结构变更，成功后更新应用。</p>
      </div>
      <label class="check-row"><input v-model="form.enabled" type="checkbox" aria-label="发布前执行数据库迁移" />启用</label>
    </div>
    <template v-if="form.enabled">
      <label class="form-group"><span class="form-label">迁移命令</span><textarea v-model="form.command_text" class="form-input migration-command" rows="3" required aria-label="迁移命令" placeholder="/usr/local/bin/cylism-migrate" /><span class="form-hint">每行一个命令或参数，直接执行，不经过 Shell。镜像需包含迁移工具及全部历史 SQL 文件。</span></label>
      <div class="form-row">
        <label class="form-group"><span class="form-label">镜像内脚本目录</span><input v-model.trim="form.directory" class="form-input" required pattern="/.*" aria-label="迁移脚本目录" placeholder="/app/migrations" /></label>
        <label class="form-group"><span class="form-label">数据库变量前缀</span><input v-model.trim="form.database_prefix" class="form-input" required pattern="[A-Za-z_][A-Za-z0-9_]{0,47}" aria-label="迁移数据库变量前缀" placeholder="DATABASE" /></label>
      </div>
      <label class="form-group migration-timeout"><span class="form-label">执行超时（秒）</span><input v-model.number="form.timeout_seconds" class="form-input" type="number" min="30" max="3600" required aria-label="迁移超时秒数" /></label>
      <p class="migration-note">迁移通过 <code>{{ form.database_prefix || 'DATABASE' }}_*</code> 读取连接配置。手动发布从所选镜像读取目标版本，自动发布回调可随请求提交。</p>
      <p class="migration-warning">SQL 失败可能已部分生效，平台会中止发布。修复并核实数据库后才能重试；应用回滚不会撤销 SQL。迁移不挂载 PVC，请将脚本打入镜像。</p>
    </template>
  </div>
</template>

<script setup>
defineProps({ form: { type: Object, required: true } })
</script>

<style scoped>
.migration-settings{display:grid;gap:var(--space-16)}
.migration-toggle-row{display:flex;align-items:center;justify-content:space-between;gap:var(--space-16)}
.migration-toggle-row>div{display:grid;min-width:0;gap:4px}
.migration-toggle-row h4{margin:0;color:var(--text-primary);font-size:13px;line-height:1.5}
.migration-toggle-row p,.migration-note,.migration-warning{margin:0;color:var(--text-secondary);font-size:12px;line-height:1.5}
.migration-toggle-row .check-row{flex:none;margin:0}
.migration-settings .form-group{display:block;margin:0}
.migration-settings .form-hint{display:block;margin:4px 0 0;font-size:12px}
.migration-command{font-family:var(--font-mono);line-height:1.6}
.migration-timeout{max-width:260px}
@media(max-width:640px){.migration-timeout{max-width:none}}
</style>
