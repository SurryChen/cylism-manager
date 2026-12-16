package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/repository"
	"github.com/cylism/cylism-manager/internal/security"
	registryservice "github.com/cylism/cylism-manager/internal/service/registry"
)

var (
	ErrReleaseTemplateRead = errors.New("release template read")
	ErrReleaseSecretRead   = errors.New("release secret read")
)

// PreparedRelease is the resolved runtime form of a release. Secrets and
// registry credentials are present only in Spec and are never persisted in
// Release.DesiredSpec.
type PreparedRelease struct {
	Release *model.Release
	Spec    ReleaseSpec
	Service *Service
}

// ReleaseWorkflow owns the application release use cases that used to be
// assembled in HTTP handlers.
type ReleaseWorkflow struct {
	repository repository.ReleaseWorkflowRepository
	encKey     []byte
	applier    ResourceApplier
}

type endpointSynchronizer interface {
	SyncApplicationEndpoints(ctx context.Context, application ApplicationContext, endpoints []model.ApplicationEndpoint, servicePort int32) error
}

func NewReleaseWorkflow(repository repository.ReleaseWorkflowRepository, encKey []byte, applier ResourceApplier) *ReleaseWorkflow {
	return &ReleaseWorkflow{repository: repository, encKey: append([]byte(nil), encKey...), applier: applier}
}

func (w *ReleaseWorkflow) CreateFromTemplate(ctx context.Context, app *model.Application, template *model.ApplicationDeploymentTemplate, version string, userID uint, migration ...*MigrationRequest) (*PreparedRelease, error) {
	return w.CreateFromProductVersion(ctx, app, template, version, userID, 0, migration...)
}

func (w *ReleaseWorkflow) CreateFromProductVersion(ctx context.Context, app *model.Application, template *model.ApplicationDeploymentTemplate, version string, userID, productVersionID uint, migration ...*MigrationRequest) (*PreparedRelease, error) {
	return w.CreateFromProductVersionWithOptions(ctx, app, template, version, userID, productVersionID, firstMigrationRequest(migration), TemplateReleaseOptions{})
}

func (w *ReleaseWorkflow) CreateFromProductVersionWithOptions(ctx context.Context, app *model.Application, template *model.ApplicationDeploymentTemplate, version string, userID, productVersionID uint, migration *MigrationRequest, options TemplateReleaseOptions) (*PreparedRelease, error) {
	spec, err := w.PrepareTemplateSpecWithOptions(app, template, version, migration, options)
	if err != nil {
		return nil, err
	}
	spec.ProductVersionID = productVersionID
	return w.create(ctx, app, template, userID, spec)
}

// PrepareTemplateSpec resolves a template without creating a release. Callers
// must not serialize the returned spec because it contains decrypted secrets.
func (w *ReleaseWorkflow) PrepareTemplateSpec(app *model.Application, template *model.ApplicationDeploymentTemplate, version string, migration ...*MigrationRequest) (ReleaseSpec, error) {
	return w.PrepareTemplateSpecWithOptions(app, template, version, firstMigrationRequest(migration), TemplateReleaseOptions{})
}

func (w *ReleaseWorkflow) PrepareTemplateSpecWithOptions(app *model.Application, template *model.ApplicationDeploymentTemplate, version string, migration *MigrationRequest, options TemplateReleaseOptions) (ReleaseSpec, error) {
	if app == nil || template == nil || !template.Enabled {
		return ReleaseSpec{}, fmt.Errorf("上线模板不存在或已停用")
	}
	var spec ReleaseSpec
	if err := json.Unmarshal([]byte(template.Spec), &spec); err != nil {
		return ReleaseSpec{}, fmt.Errorf("%w: %v", ErrReleaseTemplateRead, err)
	}
	secrets, err := w.activeTemplateSecrets(template, spec, app.Name)
	if err != nil {
		return ReleaseSpec{}, fmt.Errorf("%w: %v", ErrReleaseSecretRead, err)
	}
	setActiveTemplateSecrets(&spec, secrets)
	if err := w.prepareMigrationBinding(template.ID, &spec); err != nil {
		return ReleaseSpec{}, err
	}
	if err := bindMigrationRequest(&spec, migration); err != nil {
		return ReleaseSpec{}, err
	}
	spec.ForceImagePull = options.ForceImagePull
	spec.Version = strings.TrimSpace(version)
	if spec.Version == "" {
		spec.Version = template.DefaultVersion
	}
	spec.Image, err = imageWithVersion(spec.Image, spec.Version)
	if err != nil {
		return ReleaseSpec{}, err
	}
	if err := w.PrepareRuntimeSpec(app, &spec); err != nil {
		return ReleaseSpec{}, err
	}
	if err := validateMigrationConnection(spec); err != nil {
		return ReleaseSpec{}, err
	}
	spec.Endpoint = EndpointSpec{Exposure: ExposureCluster}
	return spec, nil
}

func (w *ReleaseWorkflow) prepareMigrationBinding(templateID uint, spec *ReleaseSpec) error {
	if spec.Migration == nil || !spec.Migration.Enabled {
		return nil
	}
	reader, ok := w.repository.(interface {
		ListDatabaseBindingsForTemplate(uint) ([]model.DatabaseBinding, error)
	})
	if !ok {
		return nil
	}
	bindings, err := reader.ListDatabaseBindingsForTemplate(templateID)
	if err != nil {
		return fmt.Errorf("读取迁移数据库绑定失败: %w", err)
	}
	dedicated, err := DedicatedMigrationBinding(bindings)
	if err != nil {
		return err
	}
	prefix := spec.Migration.DatabasePrefix
	if dedicated != nil && (dedicated.Prefix != prefix || (spec.Migration.DatabaseBindingID != 0 && spec.Migration.DatabaseBindingID != dedicated.ID)) {
		return fmt.Errorf("迁移只能使用结构变更连接 %s，请核对上线模板后重新发布", dedicated.Prefix)
	}
	for _, binding := range bindings {
		if binding.Prefix != prefix || (spec.Migration.DatabaseBindingID != 0 && spec.Migration.DatabaseBindingID != binding.ID) {
			continue
		}
		if binding.EncryptedMigrationPassword == "" {
			if binding.MigrationUsername != "" || binding.AccessMode != "" && binding.AccessMode != "legacy" {
				return fmt.Errorf("迁移连接 %s 缺少独立迁移账号", prefix)
			}
			return nil
		}
		if spec.Config[prefix+"_NAME"] != binding.DatabaseName || spec.Config[prefix+"_USER"] != binding.Username {
			return fmt.Errorf("迁移连接 %s 已变更，请从当前上线模板重新发布", prefix)
		}
		password, err := security.Decrypt(w.encKey, binding.EncryptedMigrationPassword)
		if err != nil || password == "" || binding.MigrationUsername == "" {
			return fmt.Errorf("读取独立迁移账号凭据失败")
		}
		migration := *spec.Migration
		migration.DatabaseBindingID = binding.ID
		spec.Migration = &migration
		spec.MigrationCredentials = &migrationCredentials{username: binding.MigrationUsername, password: password}
		return nil
	}
	if spec.Migration.DatabaseBindingID != 0 {
		return fmt.Errorf("迁移连接 %s 尚未绑定数据库", prefix)
	}
	// Previously saved templates can use manually supplied connection variables.
	return nil
}

func firstMigrationRequest(requests []*MigrationRequest) *MigrationRequest {
	if len(requests) == 0 {
		return nil
	}
	return requests[0]
}

func (w *ReleaseWorkflow) Restart(ctx context.Context, app *model.Application, userID uint) (*PreparedRelease, error) {
	template, err := w.repository.GetDefaultApplicationDeploymentTemplate(app.ID)
	if err != nil || !template.Enabled {
		return nil, fmt.Errorf("应用没有可用的默认上线模板")
	}
	active, err := w.repository.GetLatestSuccessfulRelease(app.ID)
	if err != nil {
		return nil, fmt.Errorf("应用尚无可重启的成功发布")
	}
	spec, err := w.restartSpec(app, template, active)
	if err != nil {
		return nil, err
	}
	return w.create(ctx, app, template, userID, spec)
}

func (w *ReleaseWorkflow) restartSpec(app *model.Application, template *model.ApplicationDeploymentTemplate, active *model.Release) (ReleaseSpec, error) {
	var spec ReleaseSpec
	if err := json.Unmarshal([]byte(template.Spec), &spec); err != nil {
		return ReleaseSpec{}, fmt.Errorf("读取上线模板失败")
	}
	secrets, err := w.activeTemplateSecrets(template, spec, app.Name)
	if err != nil {
		return ReleaseSpec{}, fmt.Errorf("读取模板 Secret 失败")
	}
	setActiveTemplateSecrets(&spec, secrets)
	spec.Image, spec.Version = active.Image, active.Version
	// Restart never runs schema changes.
	spec.Migration = nil
	if err := w.PrepareRuntimeSpec(app, &spec); err != nil {
		return ReleaseSpec{}, err
	}
	spec.Endpoint = EndpointSpec{Exposure: ExposureCluster}
	return spec, nil
}

func (w *ReleaseWorkflow) Retry(ctx context.Context, releaseID, userID uint) (*PreparedRelease, error) {
	source, err := w.repository.GetRelease(releaseID)
	if err != nil {
		return nil, err
	}
	app, err := w.repository.GetApplication(source.ApplicationID)
	if err != nil {
		return nil, err
	}
	spec, err := releaseSpecFromSnapshot(source.DesiredSpec)
	if err != nil {
		return nil, err
	}
	if err = w.restoreSnapshotSecrets(source, &spec); err != nil {
		return nil, err
	}
	if source.TemplateID != nil && spec.Migration != nil && spec.Migration.Enabled {
		reader, ok := w.repository.(interface {
			GetApplicationDeploymentTemplate(uint, uint) (*model.ApplicationDeploymentTemplate, error)
		})
		if ok {
			template, lookupErr := reader.GetApplicationDeploymentTemplate(app.ID, *source.TemplateID)
			if lookupErr != nil {
				return nil, lookupErr
			}
			if spec.Migration.DatabaseBindingID != 0 && template.Revision != source.TemplateRevision {
				return nil, fmt.Errorf("上线模板已更新，请从当前模板重新发布")
			}
		}
		if err := w.prepareMigrationBinding(*source.TemplateID, &spec); err != nil {
			return nil, err
		}
	}
	if err = w.PrepareRuntimeSpec(app, &spec); err != nil {
		return nil, err
	}
	if err = validateMigrationConnection(spec); err != nil {
		return nil, err
	}
	spec.Endpoint = EndpointSpec{Exposure: ExposureCluster}
	service := NewService(w.repository, w.applier)
	if err = service.preflightSubmission(ctx, app.ID, spec); err != nil {
		return nil, err
	}
	release, err := service.CreateRelease(ctx, app.ID, userID, spec)
	if err != nil {
		return nil, err
	}
	release.TemplateID, release.TemplateRevision = source.TemplateID, source.TemplateRevision
	if err = w.repository.UpdateRelease(release); err != nil {
		return nil, err
	}
	return &PreparedRelease{Release: release, Spec: spec, Service: service}, nil
}

func (w *ReleaseWorkflow) activeTemplateSecrets(template *model.ApplicationDeploymentTemplate, spec ReleaseSpec, appName string) (map[string]string, error) {
	values, err := w.decryptTemplateSecrets(template.EncryptedSecrets)
	if err != nil {
		return nil, err
	}
	for key := range values {
		if !TemplateSecretReferenced(spec, appName, key) {
			delete(values, key)
		}
	}
	for key := range spec.Secrets {
		if TemplateSecretReferenced(spec, appName, key) && values[key] == "" {
			return nil, fmt.Errorf("敏感配置 %s 缺少保存的值", key)
		}
	}
	return values, nil
}

func setActiveTemplateSecrets(spec *ReleaseSpec, values map[string]string) {
	for key := range values {
		if _, declared := spec.Secrets[key]; !declared {
			spec.SecretFileKeys = appendUniqueKey(spec.SecretFileKeys, key)
		}
	}
	spec.Secrets = values
	spec.SecretFileKeys = slices.DeleteFunc(slices.Clone(spec.SecretFileKeys), func(key string) bool { _, ok := values[key]; return !ok })
	spec.SecretsDisabled = slices.DeleteFunc(slices.Clone(spec.SecretsDisabled), func(key string) bool { _, ok := values[key]; return !ok })
	spec.SecretManagedKeys = slices.DeleteFunc(slices.Clone(spec.SecretManagedKeys), func(key string) bool { _, ok := values[key]; return !ok })
}

func (w *ReleaseWorkflow) restoreSnapshotSecrets(source *model.Release, spec *ReleaseSpec) error {
	if len(spec.Secrets) == 0 {
		return nil
	}
	// A nondefault template may have supplied different credentials. Never
	// silently substitute the current default template for the original one.
	reader, ok := w.repository.(interface {
		GetApplicationDeploymentTemplate(uint, uint) (*model.ApplicationDeploymentTemplate, error)
	})
	if !ok || source.TemplateID == nil {
		return fmt.Errorf("历史发布缺少可恢复的模板密钥来源")
	}
	template, err := reader.GetApplicationDeploymentTemplate(source.ApplicationID, *source.TemplateID)
	if err != nil {
		return fmt.Errorf("读取历史模板密钥: %w", err)
	}
	app, err := w.repository.GetApplication(source.ApplicationID)
	if err != nil {
		return err
	}
	current, err := releaseSpecFromSnapshot(template.Spec)
	if err != nil {
		return err
	}
	values, err := w.activeTemplateSecrets(template, current, app.Name)
	if err != nil {
		return err
	}
	for key := range spec.Secrets {
		value, ok := values[key]
		if !ok || value == "" {
			return fmt.Errorf("历史发布缺少密钥 %s", key)
		}
		spec.Secrets[key] = value
	}
	return nil
}

func (w *ReleaseWorkflow) Rollback(ctx context.Context, releaseID, userID uint) (*PreparedRelease, error) {
	current, err := w.repository.GetRelease(releaseID)
	if err != nil {
		return nil, err
	}
	history, err := w.repository.ListReleases(current.ApplicationID)
	if err != nil {
		return nil, err
	}
	var source *model.Release
	for i := range history {
		if history[i].Sequence < current.Sequence && history[i].Status == model.ReleaseStatusSucceeded {
			source = &history[i]
			break
		}
	}
	if source == nil {
		return nil, fmt.Errorf("不存在可回滚的成功版本")
	}
	app, err := w.repository.GetApplication(current.ApplicationID)
	if err != nil {
		return nil, err
	}
	spec, err := releaseSpecFromSnapshot(source.DesiredSpec)
	if err != nil {
		return nil, err
	}
	if err = w.restoreSnapshotSecrets(source, &spec); err != nil {
		return nil, err
	}
	// A workload rollback never rolls back the database schema.
	spec.Migration = nil
	spec.Endpoint = EndpointSpec{Exposure: ExposureCluster}
	if err = w.PrepareRuntimeSpec(app, &spec); err != nil {
		return nil, err
	}
	service := NewService(w.repository, w.applier)
	if err = service.preflightSubmission(ctx, app.ID, spec); err != nil {
		return nil, err
	}
	release, err := service.CreateRelease(ctx, app.ID, userID, spec)
	if err != nil {
		return nil, err
	}
	release.SourceReleaseID = &source.ID
	release.TemplateID, release.TemplateRevision = source.TemplateID, source.TemplateRevision
	if err = w.repository.UpdateRelease(release); err != nil {
		return nil, err
	}
	return &PreparedRelease{Release: release, Spec: spec, Service: service}, nil
}

// ExecuteAsync runs the Kubernetes lifecycle after the HTTP request has
// returned. The release record remains the durable source of progress.
func (w *ReleaseWorkflow) ExecuteAsync(parent context.Context, app *model.Application, prepared *PreparedRelease) {
	if app == nil || prepared == nil || prepared.Release == nil || prepared.Service == nil {
		return
	}
	go func() {
		if parent == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), releaseExecutionTimeout(prepared.Spec))
		defer cancel()
		_ = prepared.Service.ExecuteReleaseWithPostApply(ctx, prepared.Release.ID, app, prepared.Spec, func() error {
			return w.syncApplicationEndpoints(ctx, app, prepared.Spec.Service)
		})
	}()
}

// SyncApplicationEndpoints reconciles the current application bindings with a
// rendered Service. It is also used by endpoint CRUD callers after changing a
// binding outside the release lifecycle.
func (w *ReleaseWorkflow) SyncApplicationEndpoints(ctx context.Context, app *model.Application, service ServiceSpec) error {
	return w.syncApplicationEndpoints(ctx, app, service)
}

// SyncManagedFiles persists the ConfigMap and Secret keys that integrations
// may edit. The template remains the source of desired content.
func (w *ReleaseWorkflow) SyncManagedFiles(app *model.Application, spec ReleaseSpec, userID uint) error {
	bindings := make(map[string]struct{})
	for _, file := range TemplateManagedFiles(app, spec, userID) {
		bindings[file.BindingKey()] = struct{}{}
		if err := w.repository.UpsertApplicationManagedFile(&file); err != nil {
			return err
		}
	}
	return w.repository.DisableApplicationManagedFilesNotIn(app.ID, bindings)
}

func TemplateManagedFiles(app *model.Application, spec ReleaseSpec, userID uint) []model.ApplicationManagedFile {
	NormalizeManagedKeys(&spec)
	var files []model.ApplicationManagedFile
	for _, managed := range []struct {
		keys   []string
		kind   string
		name   string
		secret bool
	}{
		{keys: spec.ConfigManagedKeys, kind: FileMountSourceConfigMap, name: app.Name + "-config"},
		{keys: spec.SecretManagedKeys, kind: FileMountSourceSecret, name: app.Name + "-secret", secret: true},
	} {
		for _, key := range managed.keys {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if managed.secret && !TemplateSecretReferenced(spec, app.Name, key) {
				continue
			}
			files = append(files, model.ApplicationManagedFile{
				ApplicationID: app.ID, ResourceKind: managed.kind, ResourceName: managed.name, Key: key,
				MountPath: managedMountPath(spec, managed.secret, key), Format: "text", CreatedBy: userID, Enabled: true,
			})
		}
	}
	return files
}

func (w *ReleaseWorkflow) create(ctx context.Context, app *model.Application, template *model.ApplicationDeploymentTemplate, userID uint, spec ReleaseSpec) (*PreparedRelease, error) {
	service := NewService(w.repository, w.applier)
	if err := service.preflightSubmission(ctx, app.ID, spec); err != nil {
		return nil, err
	}
	release, err := service.CreateRelease(ctx, app.ID, userID, spec)
	if err != nil {
		return nil, err
	}
	templateID := template.ID
	release.TemplateID, release.TemplateRevision = &templateID, template.Revision
	if err := w.repository.UpdateRelease(release); err != nil {
		return nil, err
	}
	return &PreparedRelease{Release: release, Spec: spec, Service: service}, nil
}

func (w *ReleaseWorkflow) PrepareRuntimeSpec(app *model.Application, spec *ReleaseSpec) error {
	if spec == nil {
		return fmt.Errorf("发布定义无效")
	}
	return w.PrepareRegistrySpec(app, spec)
}

// PrepareRegistrySpec applies the selected project registry and resolves its
// runtime-only credential. Template editing uses this to persist a canonical
// image name.
func (w *ReleaseWorkflow) PrepareRegistrySpec(app *model.Application, spec *ReleaseSpec) error {
	if spec == nil {
		return fmt.Errorf("发布定义无效")
	}
	if spec.RegistryID != 0 {
		if app == nil {
			return fmt.Errorf("应用不存在")
		}
		registry, err := w.repository.GetImageRegistryForProject(spec.RegistryID, app.ProjectID)
		if err != nil || !registry.Enabled {
			return fmt.Errorf("镜像仓库不存在、未授权当前项目或已禁用")
		}
		image, err := registryImageReference(registry.Endpoint, spec.Image)
		if err != nil {
			return err
		}
		spec.Image, spec.RegistryEndpoint, spec.RegistryAuthType = image, registry.Endpoint, registry.AuthType
		if registry.AuthType != registryservice.AuthTypeAnonymous {
			credential, err := registryservice.DecryptCredential(w.encKey, registry.Credential)
			if err != nil {
				return fmt.Errorf("读取镜像仓库凭据失败")
			}
			spec.RegistryUsername = registry.Username
			if registry.AuthType == registryservice.AuthTypeToken && spec.RegistryUsername == "" {
				spec.RegistryUsername = "token"
			}
			spec.RegistryCredential = credential
		}
	}
	return nil
}

func (w *ReleaseWorkflow) decryptTemplateSecrets(encrypted string) (map[string]string, error) {
	if strings.TrimSpace(encrypted) == "" {
		return map[string]string{}, nil
	}
	if len(w.encKey) == 0 {
		return nil, fmt.Errorf("平台加密密钥未配置")
	}
	plaintext, err := registryservice.DecryptCredential(w.encKey, encrypted)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string)
	if err := json.Unmarshal([]byte(plaintext), &values); err != nil {
		return nil, err
	}
	return values, nil
}

var releaseImageTagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

func ValidReleaseVersion(version string) bool {
	return releaseImageTagPattern.MatchString(version)
}

func imageWithVersion(repository, version string) (string, error) {
	repository = strings.Trim(strings.TrimSpace(repository), "/")
	if repository == "" || strings.ContainsAny(repository, " \t\r\n") || strings.Contains(repository, "@") {
		return "", fmt.Errorf("镜像路径无效")
	}
	if strings.Contains(repository[strings.LastIndex(repository, "/")+1:], ":") {
		return "", fmt.Errorf("上线模板镜像路径不应包含 Tag，请在发布时填写版本号")
	}
	version = strings.TrimSpace(version)
	if !ValidReleaseVersion(version) {
		return "", fmt.Errorf("版本号必须是合法的镜像 Tag")
	}
	return repository + ":" + version, nil
}

func registryImageReference(endpoint, image string) (string, error) {
	image = strings.Trim(strings.TrimSpace(image), "/")
	if image == "" || strings.ContainsAny(image, " \t\r\n") {
		return "", fmt.Errorf("镜像路径不能为空且不能包含空格")
	}
	prefix := strings.Trim(strings.TrimSpace(endpoint), "/") + "/"
	if strings.HasPrefix(image, prefix) {
		return image, nil
	}
	return prefix + image, nil
}

func (w *ReleaseWorkflow) syncApplicationEndpoints(ctx context.Context, app *model.Application, service ServiceSpec) error {
	unlock := LockEndpointReconciliation()
	defer unlock()
	synchronizer, ok := w.applier.(endpointSynchronizer)
	if !ok {
		return fmt.Errorf("Kubernetes 入口同步器未初始化")
	}
	endpoints, err := w.repository.ListApplicationEndpoints(app.ID)
	if err != nil {
		return fmt.Errorf("读取应用入口: %w", err)
	}
	primaryTCPPort, hasTCPPort := service.PrimaryTCPPort()
	context := releaseApplicationContextFor(app)
	if !hasTCPPort {
		servicePorts := service.PortSpecs()
		if len(servicePorts) == 0 {
			return fmt.Errorf("应用没有可绑定的 Service 端口")
		}
		if err := synchronizer.SyncApplicationEndpoints(ctx, context, nil, servicePorts[0].Port); err != nil {
			return fmt.Errorf("移除 UDP Service 的 HTTP Ingress: %w", err)
		}
		return nil
	}
	for index := range endpoints {
		if endpoints[index].Protocol == ServiceProtocolTCP && !servicePortExists(service, endpoints[index].ServicePort, ServiceProtocolTCP) {
			endpoints[index].ServicePort = primaryTCPPort.Port
			if err := w.repository.UpdateApplicationEndpoint(&endpoints[index]); err != nil {
				return fmt.Errorf("更新应用入口端口: %w", err)
			}
		}
		if endpoints[index].Protocol == "" {
			resolved, err := ResolveEndpointServicePort(service, endpoints[index].ServicePort, "", endpointUsesIngress(endpoints[index]))
			if err != nil {
				return fmt.Errorf("校验应用入口端口: %w", err)
			}
			endpoints[index].ServicePort = resolved.Port
			endpoints[index].Protocol = resolved.Protocol
			if err := w.repository.UpdateApplicationEndpoint(&endpoints[index]); err != nil {
				return fmt.Errorf("更新应用入口协议: %w", err)
			}
		}
		if endpointUsesIngress(endpoints[index]) && strings.ToUpper(endpoints[index].Protocol) != ServiceProtocolTCP {
			return fmt.Errorf("入口 %s 使用 UDP 端口但启用了 HTTP Ingress", endpoints[index].Domain)
		}
	}
	if err := synchronizer.SyncApplicationEndpoints(ctx, context, endpoints, primaryTCPPort.Port); err != nil {
		return fmt.Errorf("同步应用入口: %w", err)
	}
	return nil
}

// ResolveEndpointServicePort verifies an endpoint's requested Service port.
// Empty values retain the historical preference for the primary TCP port.
func ResolveEndpointServicePort(spec ServiceSpec, requestedPort int32, requestedProtocol string, ingress bool) (ServicePortSpec, error) {
	ports := spec.PortSpecs()
	if len(ports) == 0 {
		return ServicePortSpec{}, fmt.Errorf("应用没有可绑定的 Service 端口")
	}
	protocol := strings.ToUpper(strings.TrimSpace(requestedProtocol))
	if protocol != "" && protocol != ServiceProtocolTCP && protocol != ServiceProtocolUDP {
		return ServicePortSpec{}, fmt.Errorf("Service 协议必须为 TCP 或 UDP")
	}
	if requestedPort == 0 {
		if primary, ok := spec.PrimaryTCPPort(); ok {
			requestedPort = primary.Port
			if protocol == "" {
				protocol = ServiceProtocolTCP
			}
		} else {
			requestedPort = ports[0].Port
		}
	}
	for _, port := range ports {
		if port.Port != requestedPort {
			continue
		}
		actualProtocol := strings.ToUpper(strings.TrimSpace(port.Protocol))
		if actualProtocol == "" {
			actualProtocol = ServiceProtocolTCP
		}
		if protocol != "" && protocol != actualProtocol {
			return ServicePortSpec{}, fmt.Errorf("Service 端口 %d 的协议为 %s，不是 %s", requestedPort, actualProtocol, protocol)
		}
		if ingress && actualProtocol != ServiceProtocolTCP {
			return ServicePortSpec{}, fmt.Errorf("UDP Service 不支持 HTTP Ingress 域名绑定")
		}
		port.Protocol = actualProtocol
		return port, nil
	}
	return ServicePortSpec{}, fmt.Errorf("Service 端口 %d 不存在，请选择模板中已声明的端口", requestedPort)
}

func releaseApplicationContextFor(app *model.Application) ApplicationContext {
	return ApplicationContext{
		ProjectID: app.ProjectID, EnvironmentID: app.EnvironmentID,
		ProjectName: app.Project.Name, EnvironmentName: app.Environment.Name,
		ApplicationName: app.Name, Namespace: app.Environment.Namespace, IngressNamespace: app.IngressNamespace, WorkloadKind: app.WorkloadKind,
	}
}

func endpointUsesIngress(endpoint model.ApplicationEndpoint) bool {
	return strings.ToLower(strings.TrimSpace(endpoint.IngressMode)) != "metadata"
}

func servicePortExists(spec ServiceSpec, requestedPort int32, requestedProtocol string) bool {
	for _, port := range spec.PortSpecs() {
		protocol := strings.ToUpper(strings.TrimSpace(port.Protocol))
		if protocol == "" {
			protocol = ServiceProtocolTCP
		}
		if port.Port == requestedPort && protocol == requestedProtocol {
			return true
		}
	}
	return false
}

func managedMountPath(spec ReleaseSpec, secret bool, key string) string {
	wantSource := FileMountSourceApplicationConfig
	if secret {
		wantSource = FileMountSourceApplicationSecret
	}
	for _, mount := range spec.FileMounts {
		if mount.SourceType == wantSource && mount.Key == key {
			return mount.MountPath
		}
	}
	return ""
}
