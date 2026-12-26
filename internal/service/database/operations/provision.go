package operations

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/security"
	application "github.com/cylism/cylism-manager/internal/service/application"
	"gorm.io/gorm"
)

var flowNameSeparators = regexp.MustCompile(`[^a-z0-9]+`)

func databaseNamesForFlow(name string) (string, string, error) {
	flow := strings.Trim(flowNameSeparators.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "_"), "_")
	if flow == "" || flow[0] < 'a' || flow[0] > 'z' {
		flow = "app_" + flow
	}
	if len(flow) > 64 {
		return "", "", fmt.Errorf("应用名称转换后的数据库名超过 64 个字符")
	}
	username := "svc_" + flow
	if len(username) > 32 {
		return "", "", fmt.Errorf("应用名称转换后的账号超过 MySQL 32 个字符限制，请缩短应用标识")
	}
	return flow, username, nil
}

func newApplicationDatabasePassword() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func validProvisionPrefix(prefix string) bool {
	if prefix == "" || len(prefix) > 26 || prefix[0] < 'A' || prefix[0] > 'Z' {
		return false
	}
	for _, char := range prefix {
		if !(char >= 'A' && char <= 'Z') && !(char >= '0' && char <= '9') && char != '_' {
			return false
		}
	}
	return true
}

func migrationUsesProvisionAccount(templateSpec, prefix string) (bool, error) {
	var spec application.ReleaseSpec
	if err := json.Unmarshal([]byte(templateSpec), &spec); err != nil {
		return false, fmt.Errorf("读取上线模板配置失败")
	}
	return spec.Migration != nil && spec.Migration.Enabled && spec.Migration.DatabasePrefix == prefix, nil
}

func resolveBindingRole(tx *gorm.DB, templateID uint, existing model.DatabaseBinding, requested string, needsPrimary bool) (string, error) {
	var otherPrimary int64
	if err := tx.Model(&model.DatabaseBinding{}).Where("template_id = ? AND id <> ? AND role = ?", templateID, existing.ID, model.DatabaseBindingPrimary).Count(&otherPrimary).Error; err != nil {
		return "", err
	}
	role := requested
	if role == "" {
		role = existing.Role
		if role == "" {
			role = model.DatabaseBindingAdditional
			if otherPrimary == 0 {
				role = model.DatabaseBindingPrimary
			}
		}
	}
	if existing.Role != "" && existing.Role != role {
		return "", fmt.Errorf("数据库连接角色已固定，请在对应分区重新绑定")
	}
	if role == model.DatabaseBindingPrimary && otherPrimary != 0 {
		return "", fmt.Errorf("上线模板已有主数据库，请在原绑定上更换")
	}
	if needsPrimary && role != model.DatabaseBindingPrimary {
		return "", fmt.Errorf("只有主数据库可以配置发布前迁移和独立迁移账号")
	}
	return role, nil
}

// Keep the existing migration account and destination usable across edits to the primary binding.
func validateMigrationBindingChange(template model.ApplicationDeploymentTemplate, existing model.DatabaseBinding, prefix, migrationUsername string) error {
	if migrationUsername == "" {
		if existing.MigrationUsername != "" {
			inUse, err := migrationUsesProvisionAccount(template.Spec, prefix)
			if err != nil {
				return err
			}
			if inUse {
				return fmt.Errorf("请先关闭发布前迁移，再移除独立迁移账号")
			}
		}
		return nil
	}
	var spec application.ReleaseSpec
	if err := json.Unmarshal([]byte(template.Spec), &spec); err != nil {
		return fmt.Errorf("读取上线模板配置失败")
	}
	if spec.Migration != nil && spec.Migration.Enabled && spec.Migration.DatabasePrefix != prefix {
		return fmt.Errorf("发布前迁移正在使用 %s，请先关闭该迁移配置", spec.Migration.DatabasePrefix)
	}
	return nil
}

func (s *Service) finalizeProvision(tx *gorm.DB, task *model.DatabaseOperation, input jobInput) error {
	provisions := input.Provisions
	if len(provisions) == 0 && input.Provision != nil {
		provisions = []provisionInput{*input.Provision}
	}
	if len(provisions) == 0 {
		return fmt.Errorf("数据库账号任务缺少应用绑定信息")
	}
	for _, provision := range provisions {
		if err := s.finalizeProvisionTemplate(tx, task, provision); err != nil {
			return err
		}
	}
	message := "数据库连接已写入上线模板"
	if len(provisions) == 1 && provisions[0].CheckOnly {
		message = "已保存连接与权限检查结果"
	}
	return tx.Create(&model.DatabaseOperationLog{TaskID: task.ID, Message: message}).Error
}

func (s *Service) finalizeProvisionTemplate(tx *gorm.DB, task *model.DatabaseOperation, provision provisionInput) error {
	var template model.ApplicationDeploymentTemplate
	if err := tx.Where("id = ? AND application_id = ?", provision.TemplateID, provision.ApplicationID).First(&template).Error; err != nil {
		return fmt.Errorf("读取目标上线模板失败")
	}
	var existing model.DatabaseBinding
	err := tx.Where("template_id = ? AND prefix = ?", template.ID, provision.Prefix).First(&existing).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return err
	}
	now := time.Now()
	if provision.CheckOnly {
		return tx.Model(&model.DatabaseBinding{}).Where("id = ? AND template_id = ?", provision.BindingID, template.ID).
			Updates(map[string]any{"checked_at": now, "check_result": "连接与权限检查通过"}).Error
	}
	role, err := resolveBindingRole(tx, template.ID, existing, provision.BindingRole, provision.MigrationUsername != "")
	if err != nil {
		return err
	}
	if err := validateMigrationBindingChange(template, existing, provision.Prefix, provision.MigrationUsername); err != nil {
		return err
	}
	if err := validateBindingVariables(template.Spec, provision.Prefix, existing, provision.TLS); err != nil {
		return err
	}
	var spec application.ReleaseSpec
	if err = json.Unmarshal([]byte(template.Spec), &spec); err != nil {
		return fmt.Errorf("读取上线模板配置失败")
	}
	secrets := map[string]string{}
	if template.EncryptedSecrets != "" {
		plain, decryptErr := security.Decrypt(s.key, template.EncryptedSecrets)
		if decryptErr != nil {
			return fmt.Errorf("读取模板敏感配置失败")
		}
		if err = json.Unmarshal([]byte(plain), &secrets); err != nil {
			return fmt.Errorf("读取模板敏感配置失败")
		}
	}
	if spec.Config == nil {
		spec.Config = map[string]string{}
	}
	if spec.Secrets == nil {
		spec.Secrets = map[string]string{}
	}
	for suffix, value := range map[string]string{"HOST": provision.AppHost, "PORT": fmt.Sprint(provision.AppPort), "NAME": provision.DatabaseName, "USER": provision.Username} {
		key := provision.Prefix + "_" + suffix
		spec.Config[key] = value
		spec.ConfigDisabled = withoutKey(spec.ConfigDisabled, key)
		spec.ConfigFileKeys = withoutKey(spec.ConfigFileKeys, key)
	}
	passwordKey := provision.Prefix + "_PASSWORD"
	spec.Secrets[passwordKey] = ""
	spec.SecretsDisabled = withoutKey(spec.SecretsDisabled, passwordKey)
	spec.SecretFileKeys = withoutKey(spec.SecretFileKeys, passwordKey)
	secrets[passwordKey] = provision.Password
	tlsKey := provision.Prefix + "_TLS"
	if provision.TLS {
		spec.Config[tlsKey] = "true"
	} else if existing.TLS {
		delete(spec.Config, tlsKey)
	}
	if provision.TLS || existing.TLS {
		spec.ConfigDisabled = withoutKey(spec.ConfigDisabled, tlsKey)
		spec.ConfigFileKeys = withoutKey(spec.ConfigFileKeys, tlsKey)
	}

	encodedSecrets, err := json.Marshal(secrets)
	if err != nil {
		return fmt.Errorf("编码模板敏感配置失败")
	}
	template.EncryptedSecrets, err = security.Encrypt(s.key, string(encodedSecrets))
	if err != nil {
		return fmt.Errorf("加密模板敏感配置失败")
	}
	snapshot, err := json.Marshal(application.SanitizeReleaseSpec(spec))
	if err != nil {
		return fmt.Errorf("编码上线模板失败")
	}
	template.Spec = string(snapshot)
	template.Revision++
	if err = tx.Save(&template).Error; err != nil {
		return err
	}
	privileges := append([]string(nil), provision.Privileges...)
	if len(privileges) == 0 && provision.AccessMode != "" && provision.AccessMode != "legacy" {
		if legacy, legacyErr := model.RuntimePrivilegesFromLegacy(provision.AccessMode, provision.AllowDelete); legacyErr == nil {
			privileges = legacy
		}
	}
	accessMode, allowDelete := provision.AccessMode, provision.AllowDelete
	if len(privileges) > 0 {
		normalized, normalizeErr := model.NormalizeDatabasePrivileges(privileges)
		if normalizeErr != nil {
			return normalizeErr
		}
		privileges = normalized
		accessMode, allowDelete = model.AccessModeForDatabasePrivileges(privileges)
	}
	accessScope := provision.AccessScope
	if accessScope == "" && len(privileges) > 0 {
		if len(provision.Tables) > 0 {
			accessScope = model.DatabaseAccessScopeTables
		} else {
			accessScope = model.DatabaseAccessScopeDatabase
		}
	}
	binding := model.DatabaseBinding{Role: role, ID: existing.ID, InstanceID: taskTargetID(task), TemplateID: template.ID, ApplicationID: provision.ApplicationID, DatabaseName: provision.DatabaseName, Username: provision.Username, Prefix: provision.Prefix, AccessMode: accessMode, AccessScope: accessScope, Privileges: privileges, Tables: provision.Tables, AllowDelete: allowDelete, TLS: provision.TLS, Name: provision.Name, MigrationUsername: provision.MigrationUsername, CheckedAt: &now, CheckResult: "连接与权限检查通过", CreatedAt: existing.CreatedAt}
	if provision.MigrationPassword != "" {
		binding.EncryptedMigrationPassword, err = security.Encrypt(s.key, provision.MigrationPassword)
		if err != nil {
			return fmt.Errorf("加密迁移账号密码失败")
		}
	}
	if err = tx.Save(&binding).Error; err != nil {
		return err
	}
	return nil
}

func validateBindingVariables(raw, prefix string, binding model.DatabaseBinding, tls bool) error {
	var spec application.ReleaseSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return fmt.Errorf("读取上线模板配置失败")
	}
	for _, suffix := range []string{"HOST", "PORT", "NAME", "USER", "PASSWORD", "TLS"} {
		if suffix == "TLS" && !tls && !binding.TLS {
			continue
		}
		key := prefix + "_" + suffix
		_, inConfig := spec.Config[key]
		_, inSecret := spec.Secrets[key]
		conflict := inConfig || inSecret
		if binding.ID != 0 {
			switch suffix {
			case "PASSWORD":
				conflict = inConfig
			case "TLS":
				conflict = inSecret || (!binding.TLS && inConfig)
			default:
				conflict = inSecret
			}
		}
		for _, mount := range spec.FileMounts {
			if mount.Key == key && (mount.SourceType == application.FileMountSourceApplicationConfig || mount.SourceType == application.FileMountSourceApplicationSecret) {
				conflict = true
			}
		}
		if conflict {
			return fmt.Errorf("模板变量 %s 已存在，请先移除冲突配置", key)
		}
	}
	return nil
}

func taskTargetID(task *model.DatabaseOperation) uint {
	_, id, _ := ParseReference(task.Target)
	return id
}

func withoutKey(values []string, key string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != key {
			result = append(result, value)
		}
	}
	return result
}

func RecordBindingAudit(tx *gorm.DB, action string, actorID, environmentID uint, binding model.DatabaseBinding, outcome, summary string) error {
	if actorID == 0 {
		return nil
	}
	details, err := json.Marshal(map[string]any{
		"environment_id": environmentID, "template_id": binding.TemplateID, "binding_id": binding.ID,
		"role": binding.Role, "instance_id": binding.InstanceID, "database_name": binding.DatabaseName, "prefix": binding.Prefix,
		"username": binding.Username, "access_mode": binding.AccessMode, "access_scope": model.DatabaseBindingAccessScope(binding),
		"privileges": model.DatabaseBindingPrivileges(binding), "tables": binding.Tables,
		"allow_delete": binding.AllowDelete, "tls": binding.TLS, "migration_username": binding.MigrationUsername,
	})
	if err != nil {
		return err
	}
	return tx.Create(&model.AuditLog{
		Action: "application.database." + action, ResourceType: "application", ResourceID: binding.ApplicationID,
		TargetName: model.AuditTargetFallback("application", binding.ApplicationID), UserID: actorID, ActorType: model.AuditActorUser,
		Source: model.AuditSourceAPI, Outcome: outcome, Summary: summary, Detail: string(details),
	}).Error
}

func (req Request) recordProvisionAudit(tx *gorm.DB, outcome, summary string) error {
	if req.ActorID == 0 {
		return nil
	}
	binding := model.DatabaseBinding{Role: req.BindingRole, ID: req.BindingID, TemplateID: req.TemplateID, ApplicationID: req.ApplicationID,
		InstanceID: req.DatabaseInstanceID, Prefix: req.Prefix, DatabaseName: req.DatabaseName, Username: req.DatabaseUser,
		AccessMode: req.AccessMode, AccessScope: req.AccessScope, Privileges: req.Privileges, Tables: req.Tables, AllowDelete: req.AllowDelete, TLS: req.TLS, MigrationUsername: req.MigrationUsername}
	action := "bind"
	if req.CheckOnly {
		action = "check"
	} else if req.BindingID != 0 {
		action = "update"
	}
	return RecordBindingAudit(tx, action, req.ActorID, req.EnvironmentID, binding, outcome, summary)
}
