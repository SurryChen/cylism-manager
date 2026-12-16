package applicationapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/model"
	crypto "github.com/cylism/cylism-manager/internal/security"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	auditservice "github.com/cylism/cylism-manager/internal/service/audit"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

func (h *ApplicationHandler) CopyApplication(c *gin.Context) {
	source, ok := h.ownedApplication(c)
	if !ok {
		return
	}
	var request struct {
		SourceEnvironmentID uint `json:"source_environment_id" binding:"required"`
		TargetEnvironmentID uint `json:"target_environment_id" binding:"required"`
		IncludeSecrets      bool `json:"include_secrets"`
		Confirmed           bool `json:"confirmed"`
	}
	if c.ShouldBindJSON(&request) != nil || !request.Confirmed || source.OwningProjectID() != source.ProjectID {
		apiShared.BadRequest(c, "请选择目标环境并确认复制应用配置")
		return
	}
	if request.SourceEnvironmentID != source.EnvironmentID {
		apiShared.Conflict(c, "来源应用环境已变更，请重新选择应用")
		return
	}
	target, err := h.queries.ResolveEnvironment(source.ProjectID, request.TargetEnvironmentID)
	if err != nil || target.ID == source.EnvironmentID || target.ClusterID == 0 || (target.ClusterID == source.Environment.ClusterID && target.Namespace == source.Environment.Namespace) {
		apiShared.BadRequest(c, "请选择同项目下已绑定集群的其他独立环境")
		return
	}
	if request.IncludeSecrets && !canManageTemplateSecrets(c) {
		apiShared.Unauthorized(c, "请使用平台管理账号复制敏感配置")
		return
	}
	if err := h.checkApplicationCopyRuntime(c.Request.Context(), target, source.Name); err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	templates, err := h.applications.ListApplicationDeploymentTemplates(source.ID)
	if err != nil {
		apiShared.DBError(c, "读取来源模板失败")
		return
	}
	input := model.ApplicationCopy{Source: *source, Target: *target, Templates: templates, OwnerID: apiShared.UserID(c)}
	for _, template := range templates {
		bindings, err := h.applications.ListDatabaseBindingsForTemplate(template.ID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			apiShared.DBError(c, "读取来源模板数据库绑定失败")
			return
		}
		copy, spec, err := h.copyDeploymentTemplate(source.Name, template, bindings, request.IncludeSecrets, input.OwnerID)
		if err != nil {
			apiShared.ValidationError(c, err.Error())
			return
		}
		input.TemplateCopies = append(input.TemplateCopies, copy)
		if source.DefaultDeploymentTemplateID != nil && template.ID == *source.DefaultDeploymentTemplateID {
			input.ManagedFiles = applicationservice.TemplateManagedFiles(source, spec, input.OwnerID)
		}
	}
	app, err := h.applications.CopyApplication(input, auditservice.AuditEventInput{
		Action: "application.copy", ResourceType: "application", Actor: apiShared.ActorFromContext(c),
		Source: model.AuditSourceAPI, Outcome: model.AuditOutcomeSucceeded, Summary: "从其他环境复制应用配置", RequestID: apiShared.RequestID(c),
		Metadata: map[string]any{"source_application_id": source.ID, "source_environment_id": source.EnvironmentID, "target_environment_id": target.ID, "include_sensitive_values": request.IncludeSecrets},
	})
	if err != nil {
		switch {
		case errors.Is(err, model.ErrApplicationCopyConflict):
			apiShared.Conflict(c, err.Error())
		case errors.Is(err, gorm.ErrRecordNotFound):
			apiShared.NotFound(c, "来源应用或目标环境已不存在")
		default:
			apiShared.DBError(c, "保存复制的应用及上线模板失败，请重试")
		}
		return
	}
	apiShared.Success(c, apiShared.ApplicationDTO(app))
}

func (h *ApplicationHandler) checkApplicationCopyRuntime(ctx context.Context, target *model.Environment, name string) error {
	scoped, err := h.forCluster(ctx, target.ClusterID)
	if err != nil {
		return fmt.Errorf("目标集群未连接，无法检查同名运行资源")
	}
	if scoped.kubernetes == nil {
		return nil
	}
	deployments, err := scoped.kubernetes.ListRuntimeDeployments(ctx, target.Namespace)
	if err != nil {
		return fmt.Errorf("无法读取目标环境的 Deployment")
	}
	statefulSets, err := scoped.kubernetes.ListRuntimeStatefulSets(ctx, target.Namespace)
	if err != nil {
		return fmt.Errorf("无法读取目标环境的 StatefulSet")
	}
	services, err := scoped.kubernetes.ListRuntimeServices(ctx, target.Namespace)
	if err != nil {
		return fmt.Errorf("无法读取目标环境的 Service")
	}
	if slices.ContainsFunc(deployments, func(item appsv1.Deployment) bool { return item.Name == name }) ||
		slices.ContainsFunc(statefulSets, func(item appsv1.StatefulSet) bool { return item.Name == name }) ||
		slices.ContainsFunc(services, func(item corev1.Service) bool { return item.Name == name }) {
		return fmt.Errorf("目标环境已存在同名运行资源，请先检查已有部署或未完成的迁移任务")
	}
	return nil
}

func (h *ApplicationHandler) copyDeploymentTemplate(appName string, source model.ApplicationDeploymentTemplate, bindings []model.DatabaseBinding, includeSecrets bool, owner uint) (model.ApplicationDeploymentTemplate, applicationservice.ReleaseSpec, error) {
	var spec applicationservice.ReleaseSpec
	if err := json.Unmarshal([]byte(source.Spec), &spec); err != nil {
		return model.ApplicationDeploymentTemplate{}, spec, fmt.Errorf("无法读取上线模板 %s", source.Name)
	}
	values := map[string]string{}
	if includeSecrets {
		stored, err := h.decryptTemplateSecrets(&source)
		if err != nil {
			return model.ApplicationDeploymentTemplate{}, spec, fmt.Errorf("无法读取模板敏感配置 %s", source.Name)
		}
		for key, value := range stored {
			if applicationservice.TemplateSecretReferenced(spec, appName, key) {
				values[key] = value
			}
		}
	}
	// Keep placeholders even when values are omitted so release validation asks
	// for missing credentials instead of silently dropping environment variables.
	spec = applicationservice.SanitizeReleaseSpec(spec)
	for _, mount := range spec.FileMounts {
		if mount.SourceType == applicationservice.FileMountSourceApplicationSecret || (mount.SourceType == applicationservice.FileMountSourceSecret && mount.SourceName == appName+"-secret" && values[mount.Key] != "") {
			if _, declared := spec.Secrets[mount.Key]; !declared {
				spec.Secrets[mount.Key] = ""
				spec.SecretFileKeys = append(spec.SecretFileKeys, mount.Key)
			}
		}
	}
	for _, binding := range bindings {
		removeCopiedDatabaseBinding(&spec, values, binding.Prefix)
		if spec.Migration != nil && spec.Migration.DatabasePrefix == binding.Prefix {
			spec.Migration.Enabled = false
			spec.Migration.DatabaseBindingID = 0
		}
	}
	spec.Version = ""
	spec.Endpoint = applicationservice.EndpointSpec{Exposure: applicationservice.ExposureCluster}
	if spec.Migration != nil {
		spec.Migration.Target = ""
	}
	// NodePorts are cluster-wide allocations and cannot be reused by a copy.
	spec.Service.NodePort = 0
	for index := range spec.Service.Ports {
		spec.Service.Ports[index].NodePort = 0
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return model.ApplicationDeploymentTemplate{}, spec, err
	}
	copy := model.ApplicationDeploymentTemplate{Name: source.Name, Description: source.Description, Enabled: source.Enabled,
		DefaultVersion: source.DefaultVersion, Spec: string(raw), UpdatedBy: owner}
	if len(values) > 0 {
		payload, err := json.Marshal(values)
		if err != nil {
			return copy, spec, err
		}
		copy.EncryptedSecrets, err = crypto.Encrypt(h.encKey, string(payload))
		if err != nil {
			return copy, spec, fmt.Errorf("无法加密目标模板敏感配置")
		}
	}
	return copy, spec, nil
}

func removeCopiedDatabaseBinding(spec *applicationservice.ReleaseSpec, values map[string]string, prefix string) {
	configKeys := []string{prefix + "_HOST", prefix + "_PORT", prefix + "_NAME", prefix + "_USER", prefix + "_TLS"}
	for _, key := range configKeys {
		delete(spec.Config, key)
	}
	isBindingConfig := func(key string) bool { return slices.Contains(configKeys, key) }
	spec.ConfigDisabled = slices.DeleteFunc(spec.ConfigDisabled, isBindingConfig)
	spec.ConfigFileKeys = slices.DeleteFunc(spec.ConfigFileKeys, isBindingConfig)
	spec.ConfigManagedKeys = slices.DeleteFunc(spec.ConfigManagedKeys, isBindingConfig)
	password := prefix + "_PASSWORD"
	delete(spec.Secrets, password)
	delete(values, password)
	isBindingPassword := func(key string) bool { return key == password }
	spec.SecretsDisabled = slices.DeleteFunc(spec.SecretsDisabled, isBindingPassword)
	spec.SecretFileKeys = slices.DeleteFunc(spec.SecretFileKeys, isBindingPassword)
	spec.SecretManagedKeys = slices.DeleteFunc(spec.SecretManagedKeys, isBindingPassword)
}
