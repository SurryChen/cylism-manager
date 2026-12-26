package operations

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/security"
	application "github.com/cylism/cylism-manager/internal/service/application"
	"gorm.io/gorm"
)

func validateProvisionRequest(req *Request) error {
	if req.ApplicationID == 0 || req.TemplateID == 0 {
		return fmt.Errorf("请选择应用和上线模板")
	}
	if req.CheckOnly {
		if req.BindingID == 0 {
			return fmt.Errorf("请选择要检查的数据库连接")
		}
		return nil
	}
	if req.BindingRole != "" && req.BindingRole != model.DatabaseBindingPrimary && req.BindingRole != model.DatabaseBindingAdditional {
		return fmt.Errorf("请选择主数据库或附加数据库")
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.BindingRole != "" && (req.Name == "" || len([]rune(req.Name)) > 128) {
		return fmt.Errorf("请填写连接名称，最多 128 个字符")
	}
	if req.BindingRole == model.DatabaseBindingAdditional && req.MigrationUsername != "" {
		return fmt.Errorf("附加数据库不配置独立迁移账号")
	}
	if err := normalizeProvisionPermissions(req); err != nil {
		return err
	}
	req.Prefix = strings.ToUpper(strings.TrimSpace(req.Prefix))
	if len(req.Privileges) > 0 {
		if req.Name == "" || len([]rune(req.Name)) > 128 {
			return fmt.Errorf("请填写连接名称，最多 128 个字符")
		}
	} else if req.Prefix == "" && req.BindingRole != model.DatabaseBindingAdditional {
		req.Prefix = "DATABASE"
	}
	if !validProvisionPrefix(req.Prefix) {
		return fmt.Errorf("变量前缀必须以大写字母开头，最多 26 个字符，可包含大写字母、数字和下划线")
	}
	if req.DatabaseName != "" && (!identifier.MatchString(req.DatabaseName) || systemSchemas[strings.ToLower(req.DatabaseName)]) {
		return fmt.Errorf("数据库名称无效或属于系统库")
	}
	if req.UseExistingDatabase && req.DatabaseName == "" {
		return fmt.Errorf("请填写要绑定的现有数据库名")
	}
	if (req.UseExistingAccount && (!req.UseExistingDatabase || req.DatabaseUser == "")) || (!req.UseExistingAccount && req.DatabasePassword != "") {
		return fmt.Errorf("使用已有账号时，请填写已存在的数据库及账号")
	}
	if (req.SyncPermissions || req.GrantMissingPrivileges) && (!req.UseExistingAccount || len(req.Privileges) == 0) {
		return fmt.Errorf("仅支持为已指定权限范围的已有运行账号同步或补授权限")
	}
	if len(req.Tables) > 100 || len(req.Tables) > 0 && !req.UseExistingDatabase {
		return fmt.Errorf("可为已有数据库指定最多 100 张表")
	}
	seen := map[string]bool{}
	for _, table := range req.Tables {
		if !identifier.MatchString(table) || seen[table] {
			return fmt.Errorf("数据表名称无效或重复")
		}
		seen[table] = true
	}
	slices.Sort(req.Tables)
	for _, name := range []string{req.DatabaseUser, req.MigrationUsername} {
		if name != "" && (!identifier.MatchString(name) || len(name) > 32 || strings.EqualFold(name, "root")) {
			return fmt.Errorf("数据库账号名无效，最多 32 个字符，且不能使用 root")
		}
	}
	if len(req.DatabasePassword) > 256 || len(req.MigrationPassword) > 256 {
		return fmt.Errorf("数据库账号密码不能超过 256 字节")
	}
	if (req.UseExistingMigrationAccount || req.MigrationPassword != "") && (req.MigrationUsername == "" || !req.UseExistingMigrationAccount || !req.UseExistingDatabase) {
		return fmt.Errorf("使用已有迁移账号时，请填写目标库上的独立迁移账号")
	}
	return nil
}

func normalizeProvisionPermissions(req *Request) error {
	hasNewPermissions := len(req.Privileges) > 0 || req.AccessScope != ""
	hasLegacyPermissions := req.AccessMode != "" || req.AllowDelete
	if req.BindingRole == model.DatabaseBindingPrimary && (hasNewPermissions || hasLegacyPermissions) {
		return fmt.Errorf("主数据库权限由已有账号或新建主库账号决定")
	}
	if !hasNewPermissions && !hasLegacyPermissions {
		if req.BindingRole == model.DatabaseBindingAdditional {
			return fmt.Errorf("请至少选择一项附加数据库操作权限")
		}
		if len(req.Tables) > 0 || req.AccessScope != "" {
			return fmt.Errorf("请明确定义数据库操作权限")
		}
		return nil
	}
	var privileges []string
	if len(req.Privileges) > 0 {
		normalized, err := model.NormalizeDatabasePrivileges(req.Privileges)
		if err != nil {
			return err
		}
		privileges = normalized
		if req.AccessMode != "" || req.AllowDelete {
			legacy, err := model.RuntimePrivilegesFromLegacy(req.AccessMode, req.AllowDelete)
			if err != nil {
				return err
			}
			if !slices.Equal(privileges, legacy) {
				return fmt.Errorf("数据库权限参数不一致，请刷新后重试")
			}
		}
	} else {
		legacy, err := model.RuntimePrivilegesFromLegacy(req.AccessMode, req.AllowDelete)
		if err != nil {
			return err
		}
		privileges = legacy
	}
	if len(privileges) == 0 {
		return fmt.Errorf("请至少选择一项数据库操作权限")
	}
	req.Privileges = privileges
	req.AccessMode, req.AllowDelete = model.AccessModeForDatabasePrivileges(privileges)
	scope := req.AccessScope
	if scope == "" {
		if len(req.Tables) > 0 {
			scope = model.DatabaseAccessScopeTables
		} else {
			scope = model.DatabaseAccessScopeDatabase
		}
	}
	switch scope {
	case model.DatabaseAccessScopeDatabase:
		if len(req.Tables) > 0 {
			return fmt.Errorf("整库授权不能同时指定数据表")
		}
	case model.DatabaseAccessScopeTables:
		if len(req.Tables) == 0 {
			return fmt.Errorf("指定表授权至少需要填写一张数据表")
		}
	default:
		return fmt.Errorf("数据库授权范围无效")
	}
	req.AccessScope = scope
	return nil
}

func (s *Service) prepareProvision(ctx context.Context, tx *gorm.DB, req *Request, target *model.DatabaseInstance) (*provisionInput, *endpoint, uint, uint, error) {
	var app model.Application
	if err := tx.Preload("Environment").First(&app, req.ApplicationID).Error; err != nil || app.EnvironmentID != req.EnvironmentID || app.Environment.ClusterID != req.ClusterID {
		return nil, nil, 0, 0, fmt.Errorf("应用目标环境与数据库任务环境不一致")
	}
	var template model.ApplicationDeploymentTemplate
	if err := tx.Where("id = ? AND application_id = ?", req.TemplateID, app.ID).First(&template).Error; err != nil {
		return nil, nil, 0, 0, fmt.Errorf("上线模板不存在")
	}
	var existing model.DatabaseBinding
	query := tx.Where("template_id = ?", template.ID)
	if req.BindingID != 0 {
		if err := query.Where("id = ?", req.BindingID).First(&existing).Error; err != nil {
			return nil, nil, 0, 0, fmt.Errorf("数据库连接已变化，请重新打开模板")
		}
		if !req.CheckOnly && req.Prefix != existing.Prefix {
			return nil, nil, 0, 0, fmt.Errorf("连接的变量前缀已固定，请使用新增绑定")
		}
	} else if err := query.Where("prefix = ?", req.Prefix).First(&existing).Error; err == nil {
		if req.BindingRole != "" || req.AccessMode != "" || len(req.Privileges) > 0 {
			return nil, nil, 0, 0, fmt.Errorf("变量前缀 %s 已绑定", req.Prefix)
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, 0, 0, err
	}
	if req.CheckOnly && existing.InstanceID != target.ID {
		return nil, nil, 0, 0, fmt.Errorf("连接的数据库实例已变化，请刷新后重试")
	}
	if req.CheckOnly {
		req.Prefix = existing.Prefix
	}
	var spec application.ReleaseSpec
	if err := json.Unmarshal([]byte(template.Spec), &spec); err != nil {
		return nil, nil, 0, 0, fmt.Errorf("读取上线模板配置失败")
	}
	migrationEnabled := spec.Migration != nil && spec.Migration.Enabled
	useForMigration := migrationEnabled && spec.Migration.DatabasePrefix == req.Prefix
	if !req.CheckOnly && req.TemplateRevision != 0 && template.Revision != req.TemplateRevision {
		return nil, nil, 0, 0, fmt.Errorf("上线模板已更新，请重新打开后再保存数据库连接")
	}
	role, err := resolveBindingRole(tx, template.ID, existing, req.BindingRole, req.MigrationUsername != "" || useForMigration)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	req.BindingRole = role
	if !req.CheckOnly {
		if role == model.DatabaseBindingPrimary && migrationEnabled && !useForMigration {
			return nil, nil, 0, 0, fmt.Errorf("当前发布前迁移使用 %s，请使用同一前缀绑定主数据库，或先关闭这项迁移", spec.Migration.DatabasePrefix)
		}
		if role == model.DatabaseBindingPrimary && req.AccessMode == "" && existing.ID != 0 &&
			existing.AccessMode != "" && existing.AccessMode != "legacy" && req.UseExistingAccount &&
			req.DatabaseName == existing.DatabaseName && req.DatabaseUser == existing.Username && target.ID == existing.InstanceID {
			req.AccessMode, req.Tables, req.AllowDelete = existing.AccessMode, existing.Tables, existing.AllowDelete
			req.Privileges = model.DatabaseBindingPrivileges(existing)
			req.AccessScope = model.DatabaseBindingAccessScope(existing)
		}
		if role == model.DatabaseBindingPrimary && req.AccessMode == "" && req.MigrationUsername != "" &&
			!(existing.ID != 0 && req.UseExistingAccount && req.DatabaseName == existing.DatabaseName &&
				req.DatabaseUser == existing.Username && target.ID == existing.InstanceID) {
			req.AccessMode, req.AllowDelete = "read_write", true
			req.Privileges = []string{model.DatabasePrivilegeSelect, model.DatabasePrivilegeInsert, model.DatabasePrivilegeUpdate, model.DatabasePrivilegeDelete}
			req.AccessScope = model.DatabaseAccessScopeDatabase
		}
		if role == model.DatabaseBindingAdditional && req.AccessMode == "" && len(req.Privileges) == 0 {
			if req.Name != "" {
				return nil, nil, 0, 0, fmt.Errorf("请选择附加数据库的操作权限")
			}
			req.Privileges = []string{model.DatabasePrivilegeSelect, model.DatabasePrivilegeInsert, model.DatabasePrivilegeUpdate}
			req.AccessMode, req.AllowDelete = model.AccessModeForDatabasePrivileges(req.Privileges)
			req.AccessScope = model.DatabaseAccessScopeDatabase
		}
		if len(req.Privileges) > 0 && req.AccessScope == "" {
			req.AccessScope = model.DatabaseAccessScopeDatabase
		}
		if err := validateMigrationBindingChange(template, existing, req.Prefix, req.MigrationUsername); err != nil {
			return nil, nil, 0, 0, err
		}
		if err := validateBindingVariables(template.Spec, req.Prefix, existing, req.TLS); err != nil {
			return nil, nil, 0, 0, err
		}
	}
	host, port, err := s.endpointAddress(tx, target, req.ClusterID)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	provision, err := s.provisionCredentials(tx, req, app.Name, template, existing, target.ID)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	provision.AppHost, provision.AppPort = host, port
	provision.CheckMigrationPrivileges = role == model.DatabaseBindingPrimary && provision.AccessMode == "" && provision.MigrationUsername == "" && (useForMigration || existing.ID == 0 || existing.InstanceID != target.ID || existing.DatabaseName != provision.DatabaseName || existing.Username != provision.Username)
	if useForMigration && role != model.DatabaseBindingPrimary {
		return nil, nil, 0, 0, fmt.Errorf("发布前迁移只能使用主数据库")
	}
	if useForMigration && provision.AccessMode != "" && provision.MigrationUsername == "" {
		return nil, nil, 0, 0, fmt.Errorf("此连接用于发布迁移，请配置独立迁移账号")
	}
	ep := &endpoint{Host: host, Port: port}
	if !req.CheckOnly {
		needsAdmin := !req.UseExistingAccount || provision.MigrationUsername != "" && !provision.UseExistingMigrationAccount
		hasAdmin := target.EncryptedRoot != "" || target.AdminUsername != "" && target.EncryptedAdmin != ""
		if needsAdmin || (provision.GrantMissingPrivileges || provision.SyncPermissions) && hasAdmin {
			ep, err = s.resolve(ctx, tx, req.Target, req.ClusterID)
		}
	}
	return provision, ep, template.Revision, existing.InstanceID, err
}

func (s *Service) provisionCredentials(tx *gorm.DB, req *Request, appName string, template model.ApplicationDeploymentTemplate, existing model.DatabaseBinding, instanceID uint) (*provisionInput, error) {
	p := &provisionInput{BindingRole: req.BindingRole, BindingID: existing.ID, ApplicationID: req.ApplicationID, TemplateID: template.ID, Prefix: req.Prefix, Name: req.Name, AccessMode: req.AccessMode,
		AccessScope: req.AccessScope, Privileges: append([]string(nil), req.Privileges...), Tables: req.Tables, AllowDelete: req.AllowDelete, TLS: req.TLS, DatabaseName: req.DatabaseName, Username: req.DatabaseUser, Password: req.DatabasePassword,
		UseExistingDatabase: req.UseExistingDatabase, RequireExistingDatabase: req.UseExistingDatabase, UseExistingAccount: req.UseExistingAccount, GrantMissingPrivileges: req.GrantMissingPrivileges, SyncPermissions: req.SyncPermissions,
		MigrationUsername: req.MigrationUsername, MigrationPassword: req.MigrationPassword, UseExistingMigrationAccount: req.UseExistingMigrationAccount, CheckOnly: req.CheckOnly}
	if req.CheckOnly {
		p.Prefix, p.AccessMode, p.Tables, p.AllowDelete, p.TLS = existing.Prefix, existing.AccessMode, existing.Tables, existing.AllowDelete, existing.TLS
		p.AccessScope = model.DatabaseBindingAccessScope(existing)
		p.Privileges = model.DatabaseBindingPrivileges(existing)
		if p.AccessMode == "legacy" {
			p.AccessMode = ""
		}
		if len(p.Privileges) > 0 {
			p.AccessMode, p.AllowDelete = model.AccessModeForDatabasePrivileges(p.Privileges)
		}
		p.GrantMissingPrivileges = false
		p.SyncPermissions = false
		p.DatabaseName, p.Username, p.Password, p.UseExistingAccount = existing.DatabaseName, existing.Username, "", true
		if p.BindingRole == model.DatabaseBindingPrimary {
			p.MigrationUsername, p.MigrationPassword, p.UseExistingMigrationAccount = existing.MigrationUsername, "", true
		}
	}
	if p.DatabaseName == "" || p.Username == "" {
		name, username, err := databaseNamesForFlow(appName)
		if p.DatabaseName == "" && name == "" {
			return nil, err
		}
		if p.DatabaseName == "" {
			p.DatabaseName = name
		}
		if p.Username == "" {
			if p.AccessMode == "" {
				if err != nil {
					return nil, err
				}
				p.Username = username
			} else {
				sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s", req.ApplicationID, template.ID, p.Prefix)))
				stem := name[:min(len(name), 14)]
				p.Username = fmt.Sprintf("svc_%s_%x", stem, sum[:6])
			}
		}
	}
	if !identifier.MatchString(p.DatabaseName) || systemSchemas[strings.ToLower(p.DatabaseName)] || !identifier.MatchString(p.Username) || len(p.Username) > 32 {
		return nil, fmt.Errorf("请输入有效的业务数据库名")
	}
	sameRuntime := existing.InstanceID == instanceID && existing.DatabaseName == p.DatabaseName && existing.Username == p.Username
	if !req.CheckOnly {
		var count int64
		otherBindings := tx.Model(&model.DatabaseBinding{}).Where("instance_id = ? AND id <> ?", instanceID, existing.ID)
		err := otherBindings.Session(&gorm.Session{}).
			Where("(username = ? OR migration_username = ?)", p.Username, p.Username).Count(&count).Error
		if err != nil {
			return nil, err
		}
		if count != 0 {
			return nil, fmt.Errorf("该账号已用于同一实例上的其他连接，请使用独立账号")
		}
		if !p.UseExistingDatabase || p.BindingRole == model.DatabaseBindingPrimary {
			databaseBindings := otherBindings.Where("application_id <> ? AND database_name = ?", req.ApplicationID, p.DatabaseName)
			if p.UseExistingDatabase {
				databaseBindings = databaseBindings.Where("role <> ?", model.DatabaseBindingAdditional)
			}
			if err := databaseBindings.Count(&count).Error; err != nil {
				return nil, err
			}
			if count != 0 {
				if !p.UseExistingDatabase {
					return nil, fmt.Errorf("该库已绑定其他应用，请选择使用已有库或填写其他库名")
				}
				return nil, fmt.Errorf("该库已用作其他应用的主数据库，可作为附加数据库接入")
			}
		}
		if !req.UseExistingAccount && sameRuntime && p.AccessMode != "" &&
			(!slices.Equal(model.DatabaseBindingPrivileges(existing), p.Privileges) ||
				model.DatabaseBindingAccessScope(existing) != p.AccessScope ||
				!slices.Equal(existing.Tables, p.Tables)) {
			return nil, fmt.Errorf("变更权限范围时，请指定新的应用账号，现有服务可在下次发布时切换")
		}
	}
	if p.Password == "" && sameRuntime {
		raw, err := security.Decrypt(s.key, template.EncryptedSecrets)
		var secrets map[string]string
		if err != nil || json.Unmarshal([]byte(raw), &secrets) != nil || secrets[existing.Prefix+"_PASSWORD"] == "" {
			return nil, fmt.Errorf("无法读取已绑定账号的密码")
		}
		p.Password = secrets[existing.Prefix+"_PASSWORD"]
	}
	if p.Password == "" {
		if p.UseExistingAccount {
			return nil, fmt.Errorf("请填写已有数据库账号的密码")
		}
		var err error
		p.Password, err = newApplicationDatabasePassword()
		if err != nil {
			return nil, fmt.Errorf("生成应用账号密码失败")
		}
	}
	if p.MigrationUsername != "" {
		if strings.EqualFold(p.MigrationUsername, p.Username) {
			return nil, fmt.Errorf("迁移账号必须与运行账号不同")
		}
		if !req.CheckOnly {
			var count int64
			if err := tx.Model(&model.DatabaseBinding{}).Where("instance_id = ? AND id <> ? AND (username = ? OR migration_username = ?)", instanceID, existing.ID, p.MigrationUsername, p.MigrationUsername).Count(&count).Error; err != nil {
				return nil, err
			}
			if count != 0 {
				return nil, fmt.Errorf("该迁移账号已用于其他连接，请选择独立账号")
			}
		}
		if p.MigrationPassword == "" && existing.InstanceID == instanceID && existing.DatabaseName == p.DatabaseName && existing.MigrationUsername == p.MigrationUsername && existing.EncryptedMigrationPassword != "" {
			var err error
			p.MigrationPassword, err = security.Decrypt(s.key, existing.EncryptedMigrationPassword)
			if err != nil {
				return nil, fmt.Errorf("读取迁移账号密码失败")
			}
		}
		if p.MigrationPassword == "" {
			if p.UseExistingMigrationAccount {
				return nil, fmt.Errorf("请填写已有迁移账号的密码")
			}
			var err error
			p.MigrationPassword, err = newApplicationDatabasePassword()
			if err != nil {
				return nil, fmt.Errorf("生成迁移账号密码失败")
			}
		}
	}
	return p, nil
}
