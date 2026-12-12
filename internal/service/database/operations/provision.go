package operations

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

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
	return tx.Create(&model.DatabaseOperationLog{TaskID: task.ID, Message: fmt.Sprintf("已为 %d 个应用创建或检查数据库账号，并写入对应上线模板", len(provisions))}).Error
}

func (s *Service) finalizeProvisionTemplate(tx *gorm.DB, task *model.DatabaseOperation, provision provisionInput) error {
	var template model.ApplicationDeploymentTemplate
	if err := tx.Where("id = ? AND application_id = ?", provision.TemplateID, provision.ApplicationID).First(&template).Error; err != nil {
		return fmt.Errorf("读取目标上线模板失败")
	}
	var existing model.DatabaseBinding
	err := tx.Where("template_id = ?", template.ID).First(&existing).Error
	if err != nil && err != gorm.ErrRecordNotFound {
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
	if existing.ID != 0 && existing.Prefix != provision.Prefix {
		for _, suffix := range []string{"HOST", "PORT", "NAME", "USER"} {
			key := existing.Prefix + "_" + suffix
			delete(spec.Config, key)
			spec.ConfigDisabled = withoutKey(spec.ConfigDisabled, key)
			spec.ConfigFileKeys = withoutKey(spec.ConfigFileKeys, key)
		}
		key := existing.Prefix + "_PASSWORD"
		delete(spec.Secrets, key)
		delete(secrets, key)
		spec.SecretsDisabled = withoutKey(spec.SecretsDisabled, key)
		spec.SecretFileKeys = withoutKey(spec.SecretFileKeys, key)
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
	binding := model.DatabaseBinding{ID: existing.ID, InstanceID: taskTargetID(task), TemplateID: template.ID, ApplicationID: provision.ApplicationID, DatabaseName: provision.DatabaseName, Username: provision.Username, Prefix: provision.Prefix, CreatedAt: existing.CreatedAt}
	if err = tx.Save(&binding).Error; err != nil {
		return err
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
