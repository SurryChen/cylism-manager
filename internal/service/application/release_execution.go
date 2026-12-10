package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/repository"
)

// ResourceApplier is the Kubernetes capability required by release execution.
type ResourceApplier interface {
	ValidateImageReference(ctx context.Context, spec ReleaseSpec) error
	Preflight(ctx context.Context, application ApplicationContext, spec ReleaseSpec) error
	Apply(ctx context.Context, resources *RenderedResources) error
	WaitReady(ctx context.Context, application ApplicationContext, spec ReleaseSpec) error
}

type MigrationTargetResolver interface {
	ResolveMigrationTarget(context.Context, ApplicationContext, ReleaseSpec) (string, error)
}

type Service struct {
	repository repository.ReleaseRepository
	applier    ResourceApplier
}

func NewService(repository repository.ReleaseRepository, applier ResourceApplier) *Service {
	return &Service{repository: repository, applier: applier}
}

func (s *Service) CreateRelease(ctx context.Context, applicationID, userID uint, spec ReleaseSpec) (*model.Release, error) {
	release, err := s.prepareRelease(applicationID, userID, spec)
	if err != nil {
		return nil, err
	}
	release.ProductVersionID = spec.ProductVersionID
	if err := s.repository.CreateRelease(release); err != nil {
		return nil, fmt.Errorf("创建发布记录: %w", err)
	}
	return release, nil
}

func (s *Service) prepareRelease(applicationID, userID uint, spec ReleaseSpec) (*model.Release, error) {
	application, err := s.repository.GetApplication(applicationID)
	if err != nil {
		return nil, fmt.Errorf("读取应用: %w", err)
	}
	if issues := ValidateReleaseSpec(spec); len(issues) > 0 {
		return nil, fmt.Errorf("发布定义无效: %s", issues[0].Message)
	}
	releases, err := s.repository.ListReleases(applicationID)
	if err != nil {
		return nil, fmt.Errorf("读取发布历史: %w", err)
	}
	// The unique application/sequence index closes simultaneous-create races.
	// A workload must never overtake an active migration release.
	for _, active := range releases {
		if active.Status == model.ReleaseStatusSucceeded || active.Status == model.ReleaseStatusFailed || active.Status == model.ReleaseStatusRolledBack {
			continue
		}
		previous, parseErr := releaseSpecFromSnapshot(active.DesiredSpec)
		if (spec.Migration != nil && spec.Migration.Enabled) || (parseErr == nil && previous.Migration != nil && previous.Migration.Enabled) {
			return nil, fmt.Errorf("应用存在未完成的发布 #%d，请等待完成后再发布", active.Sequence)
		}
	}
	sequence := uint(1)
	if len(releases) > 0 {
		sequence = releases[0].Sequence + 1
	}
	resources, err := RenderResources(applicationContext(application, sequence), spec)
	if err != nil {
		return nil, err
	}
	snapshot, err := json.Marshal(resources.SanitizedSpec)
	if err != nil {
		return nil, fmt.Errorf("编码发布快照: %w", err)
	}
	var registryID *uint
	if spec.RegistryID != 0 {
		registryID = &spec.RegistryID
	}
	release := &model.Release{
		ExpectedEnvironmentID: application.EnvironmentID,
		ApplicationID:         applicationID,
		Sequence:              sequence,
		Image:                 spec.Image,
		Version:               spec.Version,
		ImageRegistryID:       registryID,
		PodTrackingEnabled:    true,
		DesiredSpec:           string(snapshot),
		Status:                model.ReleaseStatusDraft,
		CreatedBy:             userID,
	}
	return release, nil
}

func (s *Service) ExecuteRelease(ctx context.Context, releaseID uint, application *model.Application, spec ReleaseSpec) error {
	return s.executeRelease(ctx, releaseID, application, spec, nil)
}

// ExecuteReleaseWithPostApply runs application-owned reconciliation after the
// workload Service is updated and before readiness is reported.
func (s *Service) ExecuteReleaseWithPostApply(ctx context.Context, releaseID uint, application *model.Application, spec ReleaseSpec, postApply func() error) error {
	return s.executeRelease(ctx, releaseID, application, spec, postApply)
}

func (s *Service) executeRelease(ctx context.Context, releaseID uint, application *model.Application, spec ReleaseSpec, postApply func() error) error {
	if s.applier == nil {
		return s.failRelease(releaseID, "preflight", fmt.Errorf("Kubernetes 发布器未初始化"))
	}
	current, err := s.repository.GetApplication(application.ID)
	if err != nil {
		return s.failRelease(releaseID, "preflight", err)
	}
	if current.EnvironmentID != application.EnvironmentID {
		return s.failRelease(releaseID, "preflight", model.ErrApplicationNamespaceMoveChanged)
	}
	release, err := s.repository.GetRelease(releaseID)
	if err != nil {
		return err
	}
	if release.AIOperationKey != nil &&
		(current.ProjectID != application.ProjectID || current.OwningProjectID() != application.OwningProjectID() ||
			current.Name != application.Name || current.WorkloadKind != application.WorkloadKind ||
			current.Environment.ClusterID != application.Environment.ClusterID ||
			current.Environment.Namespace != application.Environment.Namespace) {
		return s.failRelease(releaseID, "preflight", model.ErrApprovedRestartStale)
	}
	applicationContext := applicationContext(application, release.Sequence)
	resources, err := RenderResources(applicationContext, spec)
	if err != nil {
		return s.failRelease(releaseID, "preflight", err)
	}
	if err := s.transition(release, model.ReleaseStatusValidating); err != nil {
		return err
	}
	if err := s.runStep(releaseID, "validate_image", func() error { return s.applier.ValidateImageReference(ctx, spec) }); err != nil {
		return s.failRelease(releaseID, "validate_image", err)
	}
	if err := s.runStep(releaseID, "preflight", func() error { return s.applier.Preflight(ctx, applicationContext, spec) }); err != nil {
		return s.failRelease(releaseID, "preflight", err)
	}
	if spec.Migration != nil && spec.Migration.Enabled {
		if err := s.transition(release, model.ReleaseStatusMigrating); err != nil {
			return err
		}
		if err := s.runStepWithDetail(releaseID, "database_migration", func() (string, error) {
			if spec.Migration.Target == "" {
				resolver, ok := s.applier.(MigrationTargetResolver)
				if !ok {
					return "", fmt.Errorf("发布器不支持从镜像解析数据库迁移目标")
				}
				target, err := resolver.ResolveMigrationTarget(ctx, applicationContext, spec)
				if err != nil {
					return "", fmt.Errorf("从发布镜像解析数据库迁移目标失败: %w", err)
				}
				if !migrationTargetPattern.MatchString(target) || strings.Trim(target, "0") == "" {
					return "", fmt.Errorf("镜像返回的数据库迁移目标无效")
				}
				spec.Migration.Target = target
				if err := s.persistMigrationTarget(release, spec); err != nil {
					return "", fmt.Errorf("保存数据库迁移目标失败: %w", err)
				}
			}
			executor, ok := s.applier.(MigrationExecutor)
			if !ok {
				return "", fmt.Errorf("Kubernetes 发布器不支持数据库迁移")
			}
			return executor.RunMigration(ctx, applicationContext, spec)
		}); err != nil {
			return s.failRelease(releaseID, "database_migration", err)
		}
	}
	if err := s.transition(release, model.ReleaseStatusApplying); err != nil {
		return err
	}
	if err := s.runStep(releaseID, "apply_resources", func() error { return s.applier.Apply(ctx, resources) }); err != nil {
		return s.failRelease(releaseID, "apply_resources", err)
	}
	if postApply != nil {
		if err := s.runStep(releaseID, "sync_endpoints", postApply); err != nil {
			return s.failRelease(releaseID, "sync_endpoints", err)
		}
	}
	if err := s.transition(release, model.ReleaseStatusWaitingReady); err != nil {
		return err
	}
	if err := s.runStep(releaseID, "wait_ready", func() error { return s.applier.WaitReady(ctx, applicationContext, spec) }); err != nil {
		return s.failRelease(releaseID, "wait_ready", err)
	}
	return s.transition(release, model.ReleaseStatusSucceeded)
}

func (s *Service) persistMigrationTarget(release *model.Release, spec ReleaseSpec) error {
	snapshot, err := json.Marshal(SanitizeReleaseSpec(spec))
	if err != nil {
		return err
	}
	release.DesiredSpec = string(snapshot)
	return s.repository.UpdateRelease(release)
}

// RetryRelease 从既有 Release 的脱敏快照生成一个新的发布版本。
func (s *Service) RetryRelease(ctx context.Context, releaseID, userID uint) (*model.Release, ReleaseSpec, error) {
	release, err := s.repository.GetRelease(releaseID)
	if err != nil {
		return nil, ReleaseSpec{}, err
	}
	spec, err := releaseSpecFromSnapshot(release.DesiredSpec)
	if err != nil {
		return nil, ReleaseSpec{}, err
	}
	// Endpoints are current application state, not historical release state.
	spec.Endpoint = EndpointSpec{Exposure: ExposureCluster}
	if err := s.preflightSubmission(ctx, release.ApplicationID, spec); err != nil {
		return nil, ReleaseSpec{}, err
	}
	retry, err := s.CreateRelease(ctx, release.ApplicationID, userID, spec)
	if err == nil {
		retry.TemplateID = release.TemplateID
		retry.TemplateRevision = release.TemplateRevision
		err = s.repository.UpdateRelease(retry)
	}
	return retry, spec, err
}

// RollbackRelease 创建一个引用上一成功 Release 的新版本。
func (s *Service) RollbackRelease(ctx context.Context, releaseID, userID uint) (*model.Release, ReleaseSpec, error) {
	current, err := s.repository.GetRelease(releaseID)
	if err != nil {
		return nil, ReleaseSpec{}, err
	}
	releases, err := s.repository.ListReleases(current.ApplicationID)
	if err != nil {
		return nil, ReleaseSpec{}, err
	}
	var source *model.Release
	for _, candidate := range releases {
		if candidate.Sequence < current.Sequence && candidate.Status == model.ReleaseStatusSucceeded {
			source = &candidate
			break
		}
	}
	if source == nil {
		return nil, ReleaseSpec{}, fmt.Errorf("不存在可回滚的成功版本")
	}
	spec, err := releaseSpecFromSnapshot(source.DesiredSpec)
	if err != nil {
		return nil, ReleaseSpec{}, err
	}
	// Rolling back a workload must preserve domain bindings created later.
	// Database schema is never rolled backwards or replayed here.
	spec.Migration = nil
	spec.Endpoint = EndpointSpec{Exposure: ExposureCluster}
	if err := s.preflightSubmission(ctx, current.ApplicationID, spec); err != nil {
		return nil, ReleaseSpec{}, err
	}
	rollback, err := s.CreateRelease(ctx, current.ApplicationID, userID, spec)
	if err != nil {
		return nil, ReleaseSpec{}, err
	}
	rollback.SourceReleaseID = &source.ID
	rollback.TemplateID = source.TemplateID
	rollback.TemplateRevision = source.TemplateRevision
	if err := s.repository.UpdateRelease(rollback); err != nil {
		return nil, ReleaseSpec{}, err
	}
	return rollback, spec, nil
}

func (s *Service) preflightSubmission(ctx context.Context, applicationID uint, spec ReleaseSpec) error {
	if s.applier == nil {
		return fmt.Errorf("Kubernetes 发布器未初始化")
	}
	app, err := s.repository.GetApplication(applicationID)
	if err != nil {
		return fmt.Errorf("读取应用: %w", err)
	}
	if err := s.applier.ValidateImageReference(ctx, spec); err != nil {
		return err
	}
	if err := s.applier.Preflight(ctx, applicationContext(app, 0), spec); err != nil {
		return fmt.Errorf("发布前检查失败: %w", err)
	}
	return nil
}

func (s *Service) runStep(releaseID uint, step string, run func() error) error {
	return s.runStepWithDetail(releaseID, step, func() (string, error) { return "", run() })
}

func (s *Service) runStepWithDetail(releaseID uint, step string, run func() (string, error)) error {
	now := time.Now()
	operation := &model.ReleaseOperation{ReleaseID: releaseID, Step: step, Status: model.ReleaseOperationRunning, StartedAt: &now}
	if err := s.repository.CreateReleaseOperation(operation); err != nil {
		return err
	}
	operationLog := &model.OperationLog{ResourceType: "release", ResourceID: releaseID, Step: step, Status: model.ReleaseOperationRunning, CreatedAt: now}
	if err := s.repository.CreateOperationLog(operationLog); err != nil {
		return err
	}
	detail, err := run()
	operation.Detail = detail
	completedAt := time.Now()
	operation.CompletedAt = &completedAt
	if err != nil {
		operation.Status = model.ReleaseOperationFailed
		operation.Detail = err.Error()
	} else {
		operation.Status = model.ReleaseOperationSuccess
	}
	operationLog.Status = operation.Status
	operationLog.Detail = operation.Detail
	if updateErr := s.repository.UpdateReleaseOperation(operation); updateErr != nil {
		return updateErr
	}
	if updateErr := s.repository.UpdateOperationLog(operationLog); updateErr != nil {
		return updateErr
	}
	return err
}

func (s *Service) transition(release *model.Release, status string) error {
	if !model.IsReleaseStatusValid(status) {
		return fmt.Errorf("无效发布状态: %s", status)
	}
	now := time.Now()
	if status == model.ReleaseStatusValidating && release.StartedAt == nil {
		release.StartedAt = &now
	}
	if status == model.ReleaseStatusSucceeded || status == model.ReleaseStatusFailed {
		release.CompletedAt = &now
	}
	release.Status = status
	return s.repository.UpdateRelease(release)
}

func (s *Service) failRelease(releaseID uint, step string, cause error) error {
	release, err := s.repository.GetRelease(releaseID)
	if err != nil {
		return cause
	}
	if release.Status != model.ReleaseStatusFailed {
		_ = s.transition(release, model.ReleaseStatusFailed)
	}
	return fmt.Errorf("%s: %w", step, cause)
}

func applicationContext(application *model.Application, sequence uint) ApplicationContext {
	return ApplicationContext{
		ProjectID: application.Project.ID, EnvironmentID: application.Environment.ID,
		ProjectName: application.Project.Name, EnvironmentName: application.Environment.Name,
		ApplicationName: application.Name, Namespace: application.Environment.Namespace, IngressNamespace: application.IngressNamespace, ReleaseSequence: sequence, WorkloadKind: application.WorkloadKind,
	}
}

func releaseSpecFromSnapshot(snapshot string) (ReleaseSpec, error) {
	var spec ReleaseSpec
	if err := json.Unmarshal([]byte(snapshot), &spec); err != nil {
		return ReleaseSpec{}, fmt.Errorf("读取发布快照: %w", err)
	}
	return spec, nil
}
