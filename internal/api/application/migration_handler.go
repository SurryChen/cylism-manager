package applicationapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/transport"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
)

type migrationMover interface {
	PlanApplicationNamespaceMaintenance(context.Context, k8s.ApplicationNamespaceMove, string) (*k8s.ApplicationNamespaceMaintenancePlan, error)
	CheckApplicationNamespaceMaintenance(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) error
	PrepareApplicationNamespaceMaintenance(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string, k8s.NamespaceMoveCopy) error
	CopyApplicationNamespaceMaintenance(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string, []model.ApplicationEndpoint, k8s.NamespaceMoveCopy) error
	RunApplicationNamespaceMaintenanceTarget(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string, bool) (bool, error)
	RestoreApplicationNamespaceMaintenanceSource(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) error
	CleanupApplicationNamespaceMaintenance(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) error
	SwitchApplicationNamespaceMaintenanceRoutes(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string, []model.ApplicationEndpoint, bool) error
	PrepareApplicationNamespaceCertificates(context.Context, k8s.ApplicationNamespaceMove, string, map[string]string, string) error
	CheckApplicationNamespaceParallel(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan) error
	StartApplicationNamespaceParallel(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) error
	CheckApplicationNamespaceTargetReady(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) (bool, error)
	StopApplicationNamespaceSource(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) error
	CollectApplicationNamespaceLegacyResources(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, []string) ([]model.MigrationResourceIdentity, error)
	PlanNamespaceLegacyCleanup(context.Context, k8s.ApplicationNamespaceMove, []model.MigrationResourceIdentity) ([]model.MigrationCleanupItem, error)
	ApplyNamespaceLegacyCleanup(context.Context, k8s.ApplicationNamespaceMove, []model.MigrationCleanupItem) []model.MigrationCleanupItem
}

var migrationWorkers sync.Map

type migrationView struct {
	ID                  uint                              `json:"id"`
	ApplicationID       uint                              `json:"application_id"`
	Mode                string                            `json:"mode"`
	Phase               string                            `json:"phase"`
	Status              string                            `json:"status"`
	Revision            uint                              `json:"revision"`
	Running             bool                              `json:"running"`
	SourceProjectID     uint                              `json:"source_project_id"`
	SourceEnvironmentID uint                              `json:"source_environment_id"`
	SourceClusterID     uint                              `json:"source_cluster_id"`
	SourceNamespace     string                            `json:"source_namespace"`
	TargetProjectID     uint                              `json:"target_project_id"`
	TargetEnvironmentID uint                              `json:"target_environment_id"`
	TargetClusterID     uint                              `json:"target_cluster_id"`
	TargetNamespace     string                            `json:"target_namespace"`
	ReleaseID           uint                              `json:"release_id"`
	Version             string                            `json:"version,omitempty"`
	Image               string                            `json:"image,omitempty"`
	Detail              string                            `json:"detail,omitempty"`
	OwnerID             uint                              `json:"owner_id"`
	StartedAt           *time.Time                        `json:"started_at,omitempty"`
	CompletedAt         *time.Time                        `json:"completed_at,omitempty"`
	CreatedAt           time.Time                         `json:"created_at"`
	UpdatedAt           time.Time                         `json:"updated_at"`
	CleanupStatus       string                            `json:"cleanup_status,omitempty"`
	CleanupDetail       string                            `json:"cleanup_detail,omitempty"`
	ConfigMaps          []string                          `json:"config_maps"`
	Secrets             []string                          `json:"secrets"`
	Claims              []string                          `json:"claims"`
	Routes              []string                          `json:"routes"`
	Node                string                            `json:"node,omitempty"`
	ManualValidation    bool                              `json:"manual_validation"`
	Preflight           *model.MigrationPreflight         `json:"preflight,omitempty"`
	SourceResources     []model.MigrationResourceIdentity `json:"source_resources"`
	Actions             []string                          `json:"actions"`
	Logs                []model.ApplicationMigrationEvent `json:"logs"`
	TargetReady         bool                              `json:"target_ready"`
}

type migrationPlanContext struct {
	preflight       *model.MigrationPreflight
	plan            *k8s.ApplicationNamespaceMaintenancePlan
	runtime         k8s.ApplicationNamespaceMove
	certificates    map[string]string
	sourceResources []model.MigrationResourceIdentity
}

type migrationTargetProject struct {
	ID           uint                        `json:"id"`
	Name         string                      `json:"name"`
	Slug         string                      `json:"slug"`
	Environments []apiShared.EnvironmentView `json:"environments"`
}

func migrationMoverFrom(adapter KubernetesAdapter) (migrationMover, bool) {
	if adapter == nil {
		return nil, false
	}
	provider, ok := adapter.(interface{ migrationMover() migrationMover })
	if !ok {
		return nil, false
	}
	mover := provider.migrationMover()
	return mover, mover != nil
}

func (h *ApplicationHandler) ownedApplication(c *gin.Context) (*model.Application, bool) {
	id, err := apiShared.ParsePositiveID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "应用 ID 无效")
		return nil, false
	}
	app, err := h.queries.GetApplication(id)
	owner := apiShared.UserID(c)
	if err != nil || owner == 0 || app.Project.OwnerID != owner {
		apiShared.NotFound(c, "应用不存在")
		return nil, false
	}
	return app, true
}

func (h *ApplicationHandler) ApplicationMigrationOptions(c *gin.Context) {
	app, ok := h.ownedApplication(c)
	if !ok {
		return
	}
	ownerID := apiShared.UserID(c)
	projects, err := h.applications.ListProjects()
	if err != nil {
		apiShared.DBError(c, "读取目标项目失败")
		return
	}
	groups := make([]migrationTargetProject, 0)
	for _, project := range projects {
		if project.OwnerID != ownerID {
			continue
		}
		environments := make([]apiShared.EnvironmentView, 0, len(project.Environments))
		for _, environment := range project.Environments {
			if environment.ID == app.EnvironmentID || environment.ClusterID == 0 || environment.ClusterID != app.Environment.ClusterID ||
				environment.Namespace == "" || environment.Namespace == app.Environment.Namespace {
				continue
			}
			environments = append(environments, *apiShared.EnvironmentDTO(&environment))
		}
		if len(environments) > 0 {
			groups = append(groups, migrationTargetProject{ID: project.ID, Name: project.Name, Slug: project.Slug, Environments: environments})
		}
	}
	release, err := h.applications.GetLatestSuccessfulRelease(app.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		apiShared.DBError(c, "读取当前发布版本失败")
		return
	}
	if err != nil {
		release = nil
	}
	active, err := h.applications.GetActiveApplicationMigration(app.ID)
	if err != nil {
		apiShared.DBError(c, "读取迁移状态失败")
		return
	}
	history, err := h.applications.ListApplicationMigrations(app.ID)
	if err != nil {
		apiShared.DBError(c, "读取迁移历史失败")
		return
	}
	views := make([]migrationView, 0, len(history))
	for i := range history {
		views = append(views, h.loadMigrationView(&history[i]))
	}
	source := gin.H{
		"application_id": app.ID, "application_name": app.Name, "workload_kind": app.WorkloadKind,
		"project_id": app.ProjectID, "project_name": app.Project.Name,
		"environment_id": app.EnvironmentID, "environment_name": app.Environment.Name,
		"cluster_id": app.Environment.ClusterID, "namespace": app.Environment.Namespace,
	}
	var releaseView interface{}
	if release != nil {
		releaseView = apiShared.ReleaseDTO(release)
	}
	var activeView interface{}
	if active != nil {
		view := h.loadMigrationView(active)
		if active.Status == model.MigrationStatusActive && active.Phase == model.NamespaceMoveStarting {
			view.TargetReady, _ = h.probeMigrationTargetReady(c.Request.Context(), active)
		}
		activeView = &view
	}
	apiShared.Success(c, gin.H{
		"application": source, "source": source, "release": releaseView,
		"projects": groups, "active_migration": activeView, "migrations": views,
	})
}

func (h *ApplicationHandler) PreflightApplicationMigration(c *gin.Context) {
	app, ok := h.ownedApplication(c)
	if !ok {
		return
	}
	var input struct {
		TargetEnvironmentID uint `json:"target_environment_id"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.TargetEnvironmentID == 0 {
		apiShared.BadRequest(c, "请选择目标环境")
		return
	}
	ctx := h.buildMigrationPreflight(c, app, input.TargetEnvironmentID)
	apiShared.Success(c, ctx.preflight)
}

func (h *ApplicationHandler) CreateApplicationMigration(c *gin.Context) {
	app, ok := h.ownedApplication(c)
	if !ok {
		return
	}
	var input struct {
		TargetEnvironmentID uint   `json:"target_environment_id"`
		Mode                string `json:"mode"`
		PreflightToken      string `json:"preflight_token"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.TargetEnvironmentID == 0 {
		apiShared.BadRequest(c, "请选择目标环境和迁移方式")
		return
	}
	planned := h.buildMigrationPreflight(c, app, input.TargetEnvironmentID)
	if len(planned.preflight.Blockers) > 0 {
		apiShared.Conflict(c, "迁移预检未通过："+planned.preflight.Blockers[0].Message)
		return
	}
	if input.PreflightToken == "" || input.PreflightToken != planned.preflight.Token {
		apiShared.Conflict(c, "预检结果已过期，请重新预检后确认")
		return
	}
	mode := input.Mode
	if mode == "" {
		mode = model.MigrationModeMaintenance
	}
	if mode != model.MigrationModeMaintenance && mode != model.MigrationModeParallel {
		apiShared.BadRequest(c, "迁移方式无效")
		return
	}
	option := planned.preflight.Modes[mode]
	if !option.Eligible {
		message := "当前应用不支持所选迁移方式"
		if len(option.Reasons) > 0 {
			message = option.Reasons[0]
		}
		apiShared.Conflict(c, message)
		return
	}
	if planned.plan == nil {
		apiShared.Conflict(c, "无法生成迁移计划")
		return
	}
	planJSON, err := json.Marshal(planned.plan)
	if err != nil {
		apiShared.InternalError(c, "无法保存迁移计划")
		return
	}
	preflightJSON, err := json.Marshal(planned.preflight)
	if err != nil {
		apiShared.InternalError(c, "无法保存预检结果")
		return
	}
	resourcesJSON, _ := json.Marshal(planned.sourceResources)
	task, err := h.applications.CreateApplicationMigration(model.ApplicationMigrationCreate{
		ApplicationID: app.ID, OwnerID: apiShared.UserID(c), TargetEnvironmentID: input.TargetEnvironmentID,
		ReleaseID: planned.preflight.ReleaseID, Mode: mode, Plan: string(planJSON), Preflight: string(preflightJSON),
		SourceResources: string(resourcesJSON), Image: planned.plan.PinnedImage, Version: planned.preflight.Version,
	})
	if err != nil {
		h.writeMigrationError(c, err)
		return
	}
	view := h.loadMigrationView(task)
	apiShared.Success(c, view)
}

func (h *ApplicationHandler) ListApplicationMigrations(c *gin.Context) {
	app, ok := h.ownedApplication(c)
	if !ok {
		return
	}
	migrations, err := h.applications.ListApplicationMigrations(app.ID)
	if err != nil {
		apiShared.DBError(c, "读取迁移历史失败")
		return
	}
	views := make([]migrationView, 0, len(migrations))
	for i := range migrations {
		views = append(views, h.loadMigrationView(&migrations[i]))
	}
	apiShared.Success(c, views)
}

func (h *ApplicationHandler) GetApplicationMigration(c *gin.Context) {
	app, ok := h.ownedApplication(c)
	if !ok {
		return
	}
	task, ok := h.ownedMigration(c, app)
	if !ok {
		return
	}
	view := h.loadMigrationView(task)
	if task.Status == model.MigrationStatusActive && task.Phase == model.NamespaceMoveStarting && !view.Running {
		view.TargetReady, _ = h.probeMigrationTargetReady(c.Request.Context(), task)
	}
	apiShared.Success(c, view)
}

func (h *ApplicationHandler) PrepareApplicationMigration(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	if task.Status != model.MigrationStatusActive {
		apiShared.Conflict(c, "迁移任务已结束")
		return
	}
	if task.Phase == model.NamespaceMovePrepared {
		apiShared.Success(c, h.loadMigrationView(task))
		return
	}
	if task.Phase != model.NamespaceMovePreparing {
		apiShared.Conflict(c, model.ErrApplicationMigrationInvalid.Error())
		return
	}
	plan, runtime, certificates, err := h.loadMigrationRuntime(app, task)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	copyVolume, err := h.namespaceMoveVolumeCopier(task.TargetClusterID, plan)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), task.TargetClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	workerTask := *task
	ctx := context.WithoutCancel(c.Request.Context())
	_ = h.applications.AddApplicationMigrationEvent(task.ID, model.NamespaceMovePreparing, "info", "开始预配目标环境：复制配置与密钥、准备证书并创建目标工作负载")
	if !launchMigrationWorker(app.ID, func() {
		runCtx, cancel := context.WithTimeout(ctx, 35*time.Minute)
		defer cancel()
		marker := strconv.FormatUint(uint64(workerTask.ID), 10)
		if err := mover.PrepareApplicationNamespaceMaintenance(runCtx, runtime, plan, marker, copyVolume); err != nil {
			_ = h.applications.UpdateApplicationMigration(&workerTask, workerTask.Phase, err.Error())
			return
		}
		if err := mover.PrepareApplicationNamespaceCertificates(runCtx, runtime, marker, certificates, "prepare"); err != nil {
			_ = h.applications.UpdateApplicationMigration(&workerTask, workerTask.Phase, err.Error())
			return
		}
		_ = h.applications.UpdateApplicationMigration(&workerTask, model.NamespaceMovePrepared, "")
	}) {
		apiShared.Conflict(c, "迁移操作正在执行")
		return
	}
	view := h.loadMigrationView(task)
	view.Running = true
	apiShared.Success(c, view)
}

func (h *ApplicationHandler) StartApplicationMigration(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	if task.Status != model.MigrationStatusActive {
		apiShared.Conflict(c, "迁移任务已结束")
		return
	}
	if task.Phase != model.NamespaceMovePrepared && task.Phase != model.NamespaceMoveStopping && task.Phase != model.NamespaceMoveStarting {
		apiShared.Conflict(c, model.ErrApplicationMigrationInvalid.Error())
		return
	}
	plan, runtime, certificates, err := h.loadMigrationRuntime(app, task)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	var copyVolume k8s.NamespaceMoveCopy
	if task.Mode == model.MigrationModeMaintenance && (task.Phase != model.NamespaceMoveStarting) {
		copyVolume, err = h.namespaceMoveVolumeCopier(task.SourceClusterID, plan)
		if err != nil {
			apiShared.Conflict(c, err.Error())
			return
		}
	}
	scoped, err := h.forCluster(c.Request.Context(), task.TargetClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	workerTask := *task
	ctx := context.WithoutCancel(c.Request.Context())
	endpoints := append([]model.ApplicationEndpoint(nil), app.Endpoints...)
	if !launchMigrationWorker(app.ID, func() {
		runCtx, cancel := context.WithTimeout(ctx, 35*time.Minute)
		defer cancel()
		h.runMigrationStart(runCtx, mover, &workerTask, runtime, plan, endpoints, certificates, copyVolume)
	}) {
		apiShared.Conflict(c, "迁移操作正在执行")
		return
	}
	view := h.loadMigrationView(task)
	view.Running = true
	apiShared.Success(c, view)
}

func (h *ApplicationHandler) runMigrationStart(ctx context.Context, mover migrationMover, task *model.ApplicationMigration, runtime k8s.ApplicationNamespaceMove, plan *k8s.ApplicationNamespaceMaintenancePlan, endpoints []model.ApplicationEndpoint, certificates map[string]string, copyVolume k8s.NamespaceMoveCopy) {
	marker := strconv.FormatUint(uint64(task.ID), 10)
	save := func(phase, detail string) error {
		return h.applications.UpdateApplicationMigration(task, phase, detail)
	}
	recordFailure := func(err error) { _ = save(task.Phase, err.Error()) }
	if task.Mode == model.MigrationModeMaintenance {
		if task.Phase != model.NamespaceMoveStarting {
			if err := mover.PrepareApplicationNamespaceCertificates(ctx, runtime, marker, certificates, "verify"); err != nil {
				recordFailure(err)
				return
			}
			if err := save(model.NamespaceMoveStopping, ""); err != nil {
				return
			}
			if err := mover.CopyApplicationNamespaceMaintenance(ctx, runtime, plan, marker, endpoints, copyVolume); err != nil {
				if save(model.NamespaceMoveRestoring, err.Error()) == nil {
					restoreCtx, stop := context.WithTimeout(ctx, 3*time.Minute)
					defer stop()
					if restoreErr := mover.RestoreApplicationNamespaceMaintenanceSource(restoreCtx, runtime, plan, marker); restoreErr != nil {
						recordFailure(fmt.Errorf("%v；恢复源副本失败: %w", err, restoreErr))
					} else {
						_ = save(model.NamespaceMovePrepared, fmt.Sprintf("%v；已恢复源副本", err))
					}
				}
				return
			}
			if err := save(model.NamespaceMoveStarting, ""); err != nil {
				return
			}
		}
		if _, err := mover.RunApplicationNamespaceMaintenanceTarget(ctx, runtime, plan, marker, true); err != nil {
			recordFailure(err)
			return
		}
		_ = save(model.NamespaceMoveStarting, "")
		return
	}
	if err := mover.PrepareApplicationNamespaceCertificates(ctx, runtime, marker, certificates, "verify"); err != nil {
		recordFailure(err)
		return
	}
	if task.Phase != model.NamespaceMoveStarting {
		if err := save(model.NamespaceMoveStarting, ""); err != nil {
			return
		}
	}
	if err := mover.StartApplicationNamespaceParallel(ctx, runtime, plan, marker); err != nil {
		recordFailure(err)
		return
	}
	_ = save(model.NamespaceMoveStarting, "")
}

func (h *ApplicationHandler) SwitchApplicationMigration(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	if task.Status != model.MigrationStatusActive {
		apiShared.Conflict(c, "迁移任务已结束")
		return
	}
	if task.Phase != model.NamespaceMoveStarting && task.Phase != model.NamespaceMoveSwitching {
		apiShared.Conflict(c, model.ErrApplicationMigrationInvalid.Error())
		return
	}
	plan, runtime, certificates, err := h.loadMigrationRuntime(app, task)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), task.TargetClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	workerTask := *task
	ctx := context.WithoutCancel(c.Request.Context())
	endpoints := append([]model.ApplicationEndpoint(nil), app.Endpoints...)
	if !launchMigrationWorker(app.ID, func() {
		runCtx, cancel := context.WithTimeout(ctx, 35*time.Minute)
		defer cancel()
		marker := strconv.FormatUint(uint64(workerTask.ID), 10)
		save := func(phase, detail string) error {
			return h.applications.UpdateApplicationMigration(&workerTask, phase, detail)
		}
		ready, err := mover.CheckApplicationNamespaceTargetReady(runCtx, runtime, plan, marker)
		if err != nil {
			_ = save(workerTask.Phase, err.Error())
			return
		}
		if !ready {
			_ = save(workerTask.Phase, "目标工作负载或 Service 还未就绪")
			return
		}
		if err := mover.PrepareApplicationNamespaceCertificates(runCtx, runtime, marker, certificates, "verify"); err != nil {
			_ = save(workerTask.Phase, err.Error())
			return
		}
		if err := save(model.NamespaceMoveSwitching, ""); err != nil {
			return
		}
		if err := mover.SwitchApplicationNamespaceMaintenanceRoutes(runCtx, runtime, plan, marker, endpoints, true); err != nil {
			_ = save(model.NamespaceMoveSwitching, err.Error())
			return
		}
		_ = save(model.NamespaceMoveRouted, "")
	}) {
		apiShared.Conflict(c, "迁移操作正在执行")
		return
	}
	view := h.loadMigrationView(task)
	view.Running = true
	apiShared.Success(c, view)
}

func (h *ApplicationHandler) AdoptApplicationMigration(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	var input struct {
		Confirmed bool `json:"confirmed"`
		Revision  uint `json:"revision"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirmed {
		apiShared.BadRequest(c, "请确认已验证目标入口并接管")
		return
	}
	if task.Status != model.MigrationStatusActive || task.Phase != model.NamespaceMoveRouted {
		apiShared.Conflict(c, "迁移任务尚未切流完成")
		return
	}
	if input.Revision != 0 && input.Revision != task.Revision {
		apiShared.Conflict(c, model.ErrApplicationMigrationConflict.Error())
		return
	}
	plan, runtime, certificates, err := h.loadMigrationRuntime(app, task)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), task.TargetClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	runCtx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	marker := strconv.FormatUint(uint64(task.ID), 10)
	ready, err := mover.CheckApplicationNamespaceTargetReady(runCtx, runtime, plan, marker)
	if err != nil {
		apiShared.Conflict(c, "无法确认目标环境就绪: "+err.Error())
		return
	}
	if !ready {
		apiShared.Conflict(c, "目标应用或 Service 还未就绪")
		return
	}
	if err := mover.PrepareApplicationNamespaceCertificates(runCtx, runtime, marker, certificates, "verify"); err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	if err := mover.SwitchApplicationNamespaceMaintenanceRoutes(runCtx, runtime, plan, marker, app.Endpoints, true); err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	if err := mover.StopApplicationNamespaceSource(runCtx, runtime, plan, marker); err != nil {
		apiShared.Conflict(c, "停止源工作负载失败: "+err.Error())
		return
	}
	updated, err := h.applications.AdoptApplicationMigration(task.ID, apiShared.UserID(c), task.Revision)
	if err != nil {
		h.writeMigrationError(c, err)
		return
	}
	view := h.loadMigrationView(updated)
	apiShared.Success(c, gin.H{
		"adopted": true, "project_id": updated.TargetProjectID, "environment_id": updated.TargetEnvironmentID,
		"migration": view,
	})
}

func (h *ApplicationHandler) RestoreApplicationMigration(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	if task.Status != model.MigrationStatusActive {
		apiShared.Conflict(c, "迁移任务已结束")
		return
	}
	plan, runtime, _, err := h.loadMigrationRuntime(app, task)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	allowed := task.Phase == model.NamespaceMoveStopping || task.Phase == model.NamespaceMoveRestoring ||
		(task.Phase == model.NamespaceMoveStarting && (task.Mode == model.MigrationModeParallel || len(plan.Claims) == 0))
	if !allowed {
		apiShared.Conflict(c, model.ErrApplicationMigrationInvalid.Error())
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), task.TargetClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	workerTask := *task
	ctx := context.WithoutCancel(c.Request.Context())
	if !launchMigrationWorker(app.ID, func() {
		runCtx, cancel := context.WithTimeout(ctx, 35*time.Minute)
		defer cancel()
		marker := strconv.FormatUint(uint64(workerTask.ID), 10)
		save := func(phase, detail string) error {
			return h.applications.UpdateApplicationMigration(&workerTask, phase, detail)
		}
		if err := save(model.NamespaceMoveRestoring, workerTask.Detail); err != nil {
			return
		}
		if err := mover.RestoreApplicationNamespaceMaintenanceSource(runCtx, runtime, plan, marker); err != nil {
			_ = save(model.NamespaceMoveRestoring, err.Error())
			return
		}
		_ = save(model.NamespaceMovePrepared, "已恢复源副本")
	}) {
		apiShared.Conflict(c, "迁移操作正在执行")
		return
	}
	view := h.loadMigrationView(task)
	view.Running = true
	apiShared.Success(c, view)
}

func (h *ApplicationHandler) CancelApplicationMigration(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	if task.Status != model.MigrationStatusActive {
		apiShared.Conflict(c, "迁移任务已结束")
		return
	}
	if task.Phase != model.NamespaceMovePreparing && task.Phase != model.NamespaceMovePrepared && task.Phase != model.NamespaceMoveCanceling {
		apiShared.Conflict(c, model.ErrApplicationMigrationInvalid.Error())
		return
	}
	plan, runtime, certificates, err := h.loadMigrationRuntime(app, task)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), task.TargetClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	workerTask := *task
	ctx := context.WithoutCancel(c.Request.Context())
	if !launchMigrationWorker(app.ID, func() {
		runCtx, cancel := context.WithTimeout(ctx, 35*time.Minute)
		defer cancel()
		marker := strconv.FormatUint(uint64(workerTask.ID), 10)
		save := func(phase, detail string) error {
			return h.applications.UpdateApplicationMigration(&workerTask, phase, detail)
		}
		if err := save(model.NamespaceMoveCanceling, workerTask.Detail); err != nil {
			return
		}
		if err := mover.PrepareApplicationNamespaceCertificates(runCtx, runtime, marker, certificates, "cancel"); err != nil {
			_ = save(model.NamespaceMoveCanceling, err.Error())
			return
		}
		if err := mover.CleanupApplicationNamespaceMaintenance(runCtx, runtime, plan, marker); err != nil {
			_ = save(model.NamespaceMoveCanceling, err.Error())
			return
		}
		_ = h.applications.CompleteApplicationMigration(&workerTask, model.MigrationStatusCanceled, "已取消迁移")
	}) {
		apiShared.Conflict(c, "迁移操作正在执行")
		return
	}
	view := h.loadMigrationView(task)
	view.Running = true
	apiShared.Success(c, view)
}

func (h *ApplicationHandler) PreviewApplicationMigrationCleanup(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	if task.Status != model.MigrationStatusCompleted {
		apiShared.Conflict(c, "只有已接管的迁移可以清理旧资源")
		return
	}
	if app.EnvironmentID == task.SourceEnvironmentID || (app.Environment.ClusterID == task.SourceClusterID && app.Environment.Namespace == task.SourceNamespace) {
		apiShared.Conflict(c, "应用当前仍运行在源命名空间，不能清理旧资源")
		return
	}
	if task.CleanupStatus == model.MigrationCleanupDone {
		apiShared.Success(c, model.MigrationCleanupPreview{MigrationID: task.ID, Items: []model.MigrationCleanupItem{}})
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), task.SourceClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	var identities []model.MigrationResourceIdentity
	if task.SourceResources != "" {
		_ = json.Unmarshal([]byte(task.SourceResources), &identities)
	}
	runtime := cleanupRuntime(task, app.Name)
	items, err := mover.PlanNamespaceLegacyCleanup(c.Request.Context(), runtime, identities)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	response := cleanupPreview(task.ID, items)
	apiShared.Success(c, response)
}

func (h *ApplicationHandler) CleanupApplicationMigration(c *gin.Context) {
	app, task, ok := h.ownedMigrationFromContext(c)
	if !ok {
		return
	}
	var input struct {
		Confirmed bool `json:"confirmed"`
		Revision  uint `json:"revision"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirmed {
		apiShared.BadRequest(c, "请确认清理旧命名空间中的遗留资源")
		return
	}
	if task.Status != model.MigrationStatusCompleted {
		apiShared.Conflict(c, "只有已接管的迁移可以清理旧资源")
		return
	}
	if input.Revision != 0 && input.Revision != task.Revision {
		apiShared.Conflict(c, model.ErrApplicationMigrationConflict.Error())
		return
	}
	if app.EnvironmentID == task.SourceEnvironmentID || (app.Environment.ClusterID == task.SourceClusterID && app.Environment.Namespace == task.SourceNamespace) {
		apiShared.Conflict(c, "应用当前仍运行在源命名空间，不能清理旧资源")
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), task.SourceClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	var identities []model.MigrationResourceIdentity
	if task.SourceResources != "" {
		_ = json.Unmarshal([]byte(task.SourceResources), &identities)
	}
	runtime := cleanupRuntime(task, app.Name)
	planned, err := mover.PlanNamespaceLegacyCleanup(c.Request.Context(), runtime, identities)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	results := mover.ApplyNamespaceLegacyCleanup(c.Request.Context(), runtime, planned)
	failed := 0
	deleted := 0
	for _, item := range results {
		if item.Action == "failed" {
			failed++
		}
		if item.Action == "deleted" {
			deleted++
		}
	}
	status, detail := model.MigrationCleanupDone, ""
	if failed > 0 {
		status, detail = model.MigrationCleanupFailed, fmt.Sprintf("%d 项旧资源清理失败，可重试", failed)
	}
	if err := h.applications.UpdateApplicationMigrationCleanup(task, status, detail); err != nil {
		h.writeMigrationError(c, err)
		return
	}
	view := h.loadMigrationView(task)
	apiShared.Success(c, gin.H{"items": results, "migration": view, "cleanup_status": status, "deletable": deleted})
}

func (h *ApplicationHandler) ownedMigrationFromContext(c *gin.Context) (*model.Application, *model.ApplicationMigration, bool) {
	app, ok := h.ownedApplication(c)
	if !ok {
		return nil, nil, false
	}
	task, ok := h.ownedMigration(c, app)
	if !ok {
		return nil, nil, false
	}
	return app, task, true
}

func (h *ApplicationHandler) ownedMigration(c *gin.Context, app *model.Application) (*model.ApplicationMigration, bool) {
	id, err := apiShared.ParsePositiveID(c.Param("migrationID"))
	if err != nil {
		apiShared.BadRequest(c, "迁移 ID 无效")
		return nil, false
	}
	task, err := h.applications.GetApplicationMigration(id)
	if err != nil || task.ApplicationID != app.ID || task.OwnerID != apiShared.UserID(c) {
		apiShared.NotFound(c, "迁移记录不存在")
		return nil, false
	}
	return task, true
}

// acquireApplicationRuntimeMutation blocks releases and other runtime writes
// while a migration is active and serializes short operations against new
// migration actions in this process. Database phase/revision CAS remains the
// cross-instance authority.
func (h *ApplicationHandler) acquireApplicationRuntimeMutation(c *gin.Context, applicationID uint) (func(), bool) {
	if _, busy := migrationWorkers.LoadOrStore(applicationID, true); busy {
		apiShared.Conflict(c, "应用已有运行环境操作正在执行")
		return nil, false
	}
	unlock := func() { migrationWorkers.Delete(applicationID) }
	task, err := h.applications.GetActiveApplicationMigration(applicationID)
	if err != nil {
		unlock()
		apiShared.DBError(c, "读取迁移状态失败")
		return nil, false
	}
	if task != nil || err != nil {
		unlock()
		apiShared.ApplicationMigrationActive(c, task.Detail)
		return nil, false
	}
	return unlock, true
}

func launchMigrationWorker(applicationID uint, work func()) bool {
	if _, busy := migrationWorkers.LoadOrStore(applicationID, true); busy {
		return false
	}
	go func() {
		defer migrationWorkers.Delete(applicationID)
		work()
	}()
	return true
}

func migrationRunning(applicationID uint) bool {
	_, running := migrationWorkers.Load(applicationID)
	return running
}

func cleanupRuntime(task *model.ApplicationMigration, appName string) k8s.ApplicationNamespaceMove {
	return k8s.ApplicationNamespaceMove{
		ApplicationID: task.ApplicationID, Name: appName,
		SourceProjectID: task.SourceProjectID, SourceEnvironmentID: task.SourceEnvironmentID,
		TargetProjectID: task.TargetProjectID, TargetEnvironmentID: task.TargetEnvironmentID,
		SourceNamespace: task.SourceNamespace, TargetNamespace: task.TargetNamespace,
	}
}

func cleanupPreview(migrationID uint, items []model.MigrationCleanupItem) model.MigrationCleanupPreview {
	preview := model.MigrationCleanupPreview{MigrationID: migrationID, Items: items}
	for _, item := range items {
		if item.Action == "delete" {
			preview.Deletable++
		} else {
			preview.Skipped++
		}
	}
	return preview
}

func (h *ApplicationHandler) loadMigrationRuntime(app *model.Application, task *model.ApplicationMigration) (*k8s.ApplicationNamespaceMaintenancePlan, k8s.ApplicationNamespaceMove, map[string]string, error) {
	var plan k8s.ApplicationNamespaceMaintenancePlan
	if task.Plan == "" || json.Unmarshal([]byte(task.Plan), &plan) != nil || plan.Kind == "" {
		return nil, k8s.ApplicationNamespaceMove{}, nil, fmt.Errorf("读取迁移计划失败")
	}
	release, err := h.resources.GetRelease(task.ReleaseID)
	if err != nil {
		return nil, k8s.ApplicationNamespaceMove{}, nil, fmt.Errorf("源发布记录已不存在")
	}
	certificates, err := h.migrationCertificates(app)
	if err != nil {
		return nil, k8s.ApplicationNamespaceMove{}, nil, err
	}
	runtime := k8s.ApplicationNamespaceMove{
		ApplicationID: task.ApplicationID, Name: app.Name, SourceSequence: release.Sequence,
		SourceProjectID: task.SourceProjectID, SourceEnvironmentID: task.SourceEnvironmentID, SourceNamespace: task.SourceNamespace,
		TargetProjectID: task.TargetProjectID, TargetNamespace: task.TargetNamespace, TargetEnvironmentID: task.TargetEnvironmentID,
		CertificatesBySecret: map[string]string{},
	}
	for certificate, secret := range certificates {
		runtime.CertificatesBySecret[secret] = certificate
	}
	return &plan, runtime, certificates, nil
}

// probeMigrationTargetReady reports whether the target workload and Service
// are ready for route switching. It is read-only and used when rendering a
// migration stuck in the starting phase.
func (h *ApplicationHandler) probeMigrationTargetReady(ctx context.Context, task *model.ApplicationMigration) (bool, error) {
	app, err := h.queries.GetApplication(task.ApplicationID)
	if err != nil {
		return false, err
	}
	plan, runtime, _, err := h.loadMigrationRuntime(app, task)
	if err != nil {
		return false, err
	}
	scoped, err := h.forCluster(ctx, task.TargetClusterID)
	if err != nil {
		return false, err
	}
	if scoped.kubernetes == nil || !scoped.kubernetes.KubernetesAvailable() {
		return false, fmt.Errorf("目标集群未连接")
	}
	mover, ok := migrationMoverFrom(scoped.kubernetes)
	if !ok {
		return false, fmt.Errorf("当前集群不支持运行迁移")
	}
	marker := strconv.FormatUint(uint64(task.ID), 10)
	return mover.CheckApplicationNamespaceTargetReady(ctx, runtime, plan, marker)
}

func (h *ApplicationHandler) migrationCertificates(app *model.Application) (map[string]string, error) {
	certificates := map[string]string{}
	for _, endpoint := range app.Endpoints {
		if !endpoint.TLSEnabled || !endpointUsesIngress(endpoint) {
			continue
		}
		if endpoint.DomainID == 0 {
			return nil, fmt.Errorf("入口 %s 尚未绑定域名", endpoint.Domain)
		}
		domain, err := h.resources.GetManagedDomain(endpoint.DomainID)
		if err != nil || domain.CertificateName == "" || domain.TLSSecretName == "" || domain.TLSSecretName != endpoint.TLSSecretName {
			return nil, fmt.Errorf("入口 %s 的证书配置不完整", endpoint.Domain)
		}
		certificates[domain.CertificateName] = domain.TLSSecretName
	}
	return certificates, nil
}

func certificateNames(certificates map[string]string) []string {
	names := make([]string, 0, len(certificates))
	for name := range certificates {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (h *ApplicationHandler) migrationRegistryError(app *model.Application, release *model.Release, targetProjectID uint) error {
	registries := map[uint]bool{}
	if release.ImageRegistryID != nil {
		registries[*release.ImageRegistryID] = true
	}
	templates, err := h.applications.ListApplicationDeploymentTemplates(app.ID)
	if err != nil {
		return fmt.Errorf("读取上线模板失败")
	}
	for _, template := range templates {
		if !template.Enabled {
			continue
		}
		var spec struct {
			RegistryID uint `json:"registry_id"`
		}
		if json.Unmarshal([]byte(template.Spec), &spec) == nil && spec.RegistryID != 0 {
			registries[spec.RegistryID] = true
		}
	}
	for id := range registries {
		registry, err := h.resources.GetImageRegistryForProject(id, targetProjectID)
		if err != nil || !registry.Enabled {
			return fmt.Errorf("请先向目标项目授权镜像仓库 #%d", id)
		}
	}
	return nil
}

func (h *ApplicationHandler) buildMigrationPreflight(c *gin.Context, app *model.Application, targetEnvironmentID uint) *migrationPlanContext {
	ownerID := apiShared.UserID(c)
	ctx := c.Request.Context()
	pre := &model.MigrationPreflight{
		Source: model.MigrationEndpointPreview{
			ProjectID: app.ProjectID, ProjectName: app.Project.Name, EnvironmentID: app.EnvironmentID,
			EnvironmentName: app.Environment.Name, ClusterID: app.Environment.ClusterID, Namespace: app.Environment.Namespace,
		},
		Modes: map[string]model.MigrationModeOption{
			model.MigrationModeMaintenance: {Eligible: false, Reasons: []string{"尚未完成预检"}},
			model.MigrationModeParallel:    {Eligible: false, Reasons: []string{"尚未完成预检"}},
		},
		Preserved:  []string{"应用 ID", "发布历史", "上线模板与敏感值", "受管文件", "数据库绑定", "入口与托管域名", "自动发布回调", "能力标签"},
		ConfigMaps: []string{}, Secrets: []string{}, Claims: []string{}, Routes: []string{}, Domains: []string{},
		Blockers: []model.MigrationBlocker{}, Warnings: []model.MigrationBlocker{},
		ManualNotes: []string{"数据库连接与业务读写仍需在切流前人工确认"},
		GeneratedAt: time.Now(),
	}
	addBlocker := func(code, scope, message string) {
		pre.Blockers = append(pre.Blockers, model.MigrationBlocker{Code: code, Scope: scope, Message: message})
	}
	var release *model.Release
	var target *model.Environment
	var targetProject *model.Project
	basicTargetOK := false
	if found, err := h.applications.GetEnvironmentByID(targetEnvironmentID); err == nil {
		target = found
		pre.Target = model.MigrationEndpointPreview{
			ProjectID: target.ProjectID, EnvironmentID: target.ID, EnvironmentName: target.Name, ClusterID: target.ClusterID, Namespace: target.Namespace,
		}
		if project, projectErr := h.queries.GetProject(target.ProjectID); projectErr == nil {
			targetProject = project
			pre.Target.ProjectName = project.Name
		}
	} else {
		addBlocker("target_environment_missing", "target", "目标环境不存在")
	}
	if target != nil && targetProject != nil {
		if ownerID == 0 || targetProject.OwnerID != ownerID {
			addBlocker("target_forbidden", "target", "目标项目不属于当前用户")
		} else if target.ClusterID == 0 {
			addBlocker("target_cluster_unbound", "target", "目标环境尚未绑定集群")
		} else if target.ClusterID != app.Environment.ClusterID {
			addBlocker("cross_cluster_unsupported", "target", "暂不支持跨集群迁移，请选择与当前环境同集群的目标环境")
		} else if target.ID == app.EnvironmentID {
			addBlocker("same_environment", "target", "目标环境不能与当前环境相同")
		} else if target.Namespace == "" || target.Namespace == app.Environment.Namespace {
			addBlocker("namespace_not_distinct", "target", "目标环境必须使用不同于源环境的命名空间")
		} else {
			basicTargetOK = true
			if err := h.applications.EnsureNamespaceAvailable(target.Namespace, target.ID, target.ClusterID); err != nil {
				addBlocker("namespace_conflict", "target", "目标命名空间已被其他环境绑定: "+err.Error())
			}
		}
	}
	if app.IngressEnvironmentID != 0 || app.IngressNamespace != "" {
		addBlocker("legacy_ingress_anchor", "source", "应用仍保留旧版跨环境入口，请先单独迁移入口")
	}
	if app.UninstalledAt != nil {
		addBlocker("application_uninstalled", "source", "应用已卸载，请先重新发布后再迁移")
	}
	if archived, archivedErr := h.applications.IsProjectArchived(app.ProjectID); archivedErr != nil {
		addBlocker("project_state_unavailable", "source", "读取项目归档状态失败")
	} else if archived {
		addBlocker("project_archived", "source", model.ErrProjectArchived.Error())
	}
	if active, err := h.applications.GetActiveApplicationMigration(app.ID); err != nil {
		addBlocker("migration_state_unavailable", "source", "读取迁移状态失败")
	} else if active != nil {
		addBlocker("migration_active", "source", fmt.Sprintf("应用已有进行中的迁移 #%d，请先完成或取消", active.ID))
	}
	latest, err := h.applications.GetLatestSuccessfulRelease(app.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			addBlocker("no_successful_release", "source", "应用暂无可迁移的成功发布")
		} else {
			addBlocker("release_unavailable", "source", "读取当前成功发布失败")
		}
	} else {
		release = latest
		pre.ReleaseID, pre.Version, pre.Image = release.ID, release.Version, release.Image
	}
	move := model.ApplicationNamespaceMove{
		ApplicationID: app.ID, SourceEnvironmentID: app.EnvironmentID, TargetEnvironmentID: targetEnvironmentID,
		OwnerID: ownerID,
	}
	if release != nil {
		move.ReleaseID = release.ID
	}
	checkOK := false
	if basicTargetOK && release != nil && app.IngressNamespace == "" && app.IngressEnvironmentID == 0 {
		checkErr := h.applications.CheckApplicationNamespaceMove(move)
		if checkErr != nil {
			code, message := migrationCheckBlocker(checkErr)
			addBlocker(code, "target", message)
		} else {
			checkOK = true
		}
	}
	if checkOK {
		domainIDs, domainErr := h.applications.PlanApplicationNamespaceMoveDomains(move)
		if domainErr != nil {
			addBlocker("domain_conflict", "domain", domainErr.Error())
		} else {
			for _, id := range domainIDs {
				if domain, err := h.resources.GetManagedDomain(id); err == nil {
					pre.Domains = append(pre.Domains, domain.Hostname)
				}
			}
		}
	}
	if targetProject != nil && release != nil {
		if err := h.migrationRegistryError(app, release, targetProject.ID); err != nil {
			addBlocker("registry_unauthorized", "registry", err.Error())
		}
	}
	for _, endpoint := range app.Endpoints {
		path := endpoint.Path
		if path == "" {
			path = "/"
		}
		pre.Routes = append(pre.Routes, endpoint.Domain+path)
	}
	planned := &migrationPlanContext{preflight: pre}
	if target != nil && target.ClusterID != 0 && target.ClusterID == app.Environment.ClusterID && release != nil {
		if scoped, err := h.forCluster(ctx, target.ClusterID); err != nil {
			addBlocker("cluster_unavailable", "cluster", "无法连接目标集群")
		} else if !scoped.kubernetes.KubernetesAvailable() {
			addBlocker("cluster_unavailable", "cluster", "目标集群 Kubernetes 客户端不可用")
		} else if mover, ok := migrationMoverFrom(scoped.kubernetes); !ok {
			addBlocker("migration_unavailable", "cluster", "当前集群不支持运行迁移")
		} else {
			h.fillMigrationPlan(ctx, scoped, mover, app, target, release, planned, addBlocker)
		}
	} else if release != nil {
		pre.Modes[model.MigrationModeMaintenance] = model.MigrationModeOption{Eligible: false, Reasons: []string{"目标环境或集群不可用"}}
		pre.Modes[model.MigrationModeParallel] = model.MigrationModeOption{Eligible: false, Reasons: []string{"目标环境或集群不可用"}}
	}
	pre.Token = migrationPreflightToken(app, target, release)
	return planned
}

func (h *ApplicationHandler) fillMigrationPlan(ctx context.Context, scoped *ApplicationHandler, mover migrationMover, app *model.Application, target *model.Environment, release *model.Release, planned *migrationPlanContext, addBlocker func(code, scope, message string)) {
	pre := planned.preflight
	if target.Namespace != "" {
		if namespace, err := scoped.kubernetes.GetNamespace(ctx, target.Namespace); err != nil {
			addBlocker("target_namespace_missing", "target", "目标命名空间尚不可用，请先同步命名空间")
		} else if namespace.DeletionTimestamp != nil || (namespace.Status.Phase != "" && namespace.Status.Phase != corev1.NamespaceActive) {
			addBlocker("target_namespace_not_ready", "target", "目标命名空间尚未就绪")
		} else if owner := namespace.Labels["cylism.io/project-id"]; owner != "" && owner != strconv.FormatUint(uint64(target.ProjectID), 10) {
			addBlocker("target_namespace_conflict", "target", "目标命名空间属于其他项目")
		}
	}
	certificates, certErr := h.migrationCertificates(app)
	if certErr != nil {
		addBlocker("certificate_invalid", "domain", certErr.Error())
		certificates = map[string]string{}
	}
	kind := app.WorkloadKind
	if kind == "" {
		kind = "deployment"
	}
	runtime := k8s.ApplicationNamespaceMove{
		ApplicationID: app.ID, Name: app.Name, SourceSequence: release.Sequence,
		SourceProjectID: app.ProjectID, SourceEnvironmentID: app.EnvironmentID, SourceNamespace: app.Environment.Namespace,
		TargetProjectID: target.ProjectID, TargetNamespace: target.Namespace, TargetEnvironmentID: target.ID,
		CertificatesBySecret: map[string]string{},
	}
	for certificate, secret := range certificates {
		runtime.CertificatesBySecret[secret] = certificate
	}
	planned.runtime, planned.certificates = runtime, certificates
	plan, err := mover.PlanApplicationNamespaceMaintenance(ctx, runtime, kind)
	if err != nil {
		addBlocker("workload_ineligible", "source", err.Error())
		pre.Modes[model.MigrationModeMaintenance] = model.MigrationModeOption{Eligible: false, Reasons: []string{err.Error()}}
		pre.Modes[model.MigrationModeParallel] = model.MigrationModeOption{Eligible: false, Reasons: []string{err.Error()}}
		return
	}
	planned.plan = plan
	if plan.ConfigMaps != nil {
		pre.ConfigMaps = append([]string{}, plan.ConfigMaps...)
	}
	if plan.Secrets != nil {
		pre.Secrets = append([]string{}, plan.Secrets...)
	}
	for _, claim := range plan.Claims {
		pre.Claims = append(pre.Claims, claim.Name)
	}
	pre.Node, pre.ManualValidation = plan.Node, plan.ManualValidation
	pre.Modes[model.MigrationModeMaintenance] = model.MigrationModeOption{Eligible: true}
	if err := mover.CheckApplicationNamespaceMaintenance(ctx, runtime, plan, ""); err != nil {
		addBlocker("target_resources_conflict", "target", err.Error())
	}
	if err := mover.CheckApplicationNamespaceParallel(ctx, runtime, plan); err == nil {
		pre.Modes[model.MigrationModeParallel] = model.MigrationModeOption{Eligible: true}
	} else {
		pre.Modes[model.MigrationModeParallel] = model.MigrationModeOption{Eligible: false, Reasons: []string{err.Error()}}
	}
	if certErr == nil {
		if err := mover.PrepareApplicationNamespaceCertificates(ctx, runtime, "", certificates, "check"); err != nil {
			addBlocker("certificate_invalid", "domain", err.Error())
		}
	}
	if identities, err := mover.CollectApplicationNamespaceLegacyResources(ctx, runtime, plan, certificateNames(certificates)); err != nil {
		addBlocker("source_snapshot_failed", "source", "读取源资源清单失败: "+err.Error())
	} else {
		planned.sourceResources = identities
	}
}

func migrationCheckBlocker(err error) (string, string) {
	switch {
	case errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive):
		return "migration_active", "应用正在迁移运行环境，请先完成或取消迁移"
	case errors.Is(err, model.ErrApplicationMigrationConflict):
		return "release_in_progress", err.Error()
	case errors.Is(err, model.ErrApplicationNamespaceMoveChanged):
		return "target_conflict", "目标环境已有同名应用，或应用运行版本已变更，请刷新后重试"
	case errors.Is(err, model.ErrApplicationMigrationTarget):
		return "target_invalid", err.Error()
	default:
		var namespaceConflict *model.NamespaceConflictError
		if errors.As(err, &namespaceConflict) {
			return "namespace_conflict", namespaceConflict.Error()
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "target_not_found", "应用、目标项目或目标环境不存在"
		}
		return "preflight_failed", err.Error()
	}
}

func migrationPreflightToken(app *model.Application, target *model.Environment, release *model.Release) string {
	type tokenInput struct {
		ApplicationID uint
		ProjectID     uint
		EnvironmentID uint
		Name          string
		WorkloadKind  string
		UpdatedAt     time.Time
		Endpoints     []model.ApplicationEndpoint
		TargetID      uint
		TargetCluster uint
		TargetProject uint
		TargetNS      string
		TargetUpdated time.Time
		ReleaseID     uint
		ReleaseImage  string
		ReleaseVer    string
	}
	input := tokenInput{ApplicationID: app.ID, ProjectID: app.ProjectID, EnvironmentID: app.EnvironmentID, Name: app.Name, WorkloadKind: app.WorkloadKind, UpdatedAt: app.UpdatedAt, Endpoints: app.Endpoints}
	if target != nil {
		input.TargetID, input.TargetCluster, input.TargetProject, input.TargetNS, input.TargetUpdated =
			target.ID, target.ClusterID, target.ProjectID, target.Namespace, target.UpdatedAt
	}
	if release != nil {
		input.ReleaseID, input.ReleaseImage, input.ReleaseVer = release.ID, release.Image, release.Version
	}
	raw, _ := json.Marshal(input)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (h *ApplicationHandler) loadMigrationView(task *model.ApplicationMigration) migrationView {
	events, _ := h.applications.ListApplicationMigrationEvents(task.ID)
	view := migrationViewFromModel(task, events)
	return view
}

func migrationViewFromModel(task *model.ApplicationMigration, events []model.ApplicationMigrationEvent) migrationView {
	view := migrationView{
		ID: task.ID, ApplicationID: task.ApplicationID, Mode: task.Mode, Phase: task.Phase, Status: task.Status,
		Revision: task.Revision, Running: migrationRunning(task.ApplicationID),
		SourceProjectID: task.SourceProjectID, SourceEnvironmentID: task.SourceEnvironmentID, SourceClusterID: task.SourceClusterID, SourceNamespace: task.SourceNamespace,
		TargetProjectID: task.TargetProjectID, TargetEnvironmentID: task.TargetEnvironmentID, TargetClusterID: task.TargetClusterID, TargetNamespace: task.TargetNamespace,
		ReleaseID: task.ReleaseID, Version: task.Version, Image: task.Image, Detail: task.Detail, OwnerID: task.OwnerID,
		StartedAt: task.StartedAt, CompletedAt: task.CompletedAt, CreatedAt: task.CreatedAt, UpdatedAt: task.UpdatedAt,
		CleanupStatus: task.CleanupStatus, CleanupDetail: task.CleanupDetail,
		ConfigMaps: []string{}, Secrets: []string{}, Claims: []string{}, Routes: []string{},
		SourceResources: []model.MigrationResourceIdentity{}, Actions: []string{}, Logs: []model.ApplicationMigrationEvent{},
	}
	if events != nil {
		view.Logs = events
	}
	if task.Preflight != "" {
		var preflight model.MigrationPreflight
		if json.Unmarshal([]byte(task.Preflight), &preflight) == nil {
			view.Preflight = &preflight
			view.Routes = append(view.Routes, preflight.Routes...)
		}
	}
	var plan k8s.ApplicationNamespaceMaintenancePlan
	if task.Plan != "" && json.Unmarshal([]byte(task.Plan), &plan) == nil {
		view.ConfigMaps = append(view.ConfigMaps, plan.ConfigMaps...)
		view.Secrets = append(view.Secrets, plan.Secrets...)
		for _, claim := range plan.Claims {
			view.Claims = append(view.Claims, claim.Name)
		}
		view.Node, view.ManualValidation = plan.Node, plan.ManualValidation
		view.Actions = migrationActions(task, &plan)
	} else {
		view.Actions = migrationActions(task, nil)
	}
	if task.SourceResources != "" {
		_ = json.Unmarshal([]byte(task.SourceResources), &view.SourceResources)
	}
	if len(view.Actions) == 0 {
		view.Actions = []string{}
	}
	return view
}

func migrationActions(task *model.ApplicationMigration, plan *k8s.ApplicationNamespaceMaintenancePlan) []string {
	if task.Status != model.MigrationStatusActive {
		return []string{}
	}
	claims := 0
	if plan != nil {
		claims = len(plan.Claims)
	}
	switch task.Phase {
	case model.NamespaceMovePreparing:
		return []string{"prepare", "cancel"}
	case model.NamespaceMovePrepared:
		return []string{"start", "cancel"}
	case model.NamespaceMoveStopping:
		return []string{"start", "restore"}
	case model.NamespaceMoveStarting:
		actions := []string{"start", "switch"}
		if task.Mode == model.MigrationModeParallel || claims == 0 {
			actions = append(actions, "restore")
		}
		return actions
	case model.NamespaceMoveSwitching:
		return []string{"switch"}
	case model.NamespaceMoveRouted:
		return []string{"adopt"}
	case model.NamespaceMoveRestoring:
		return []string{"restore"}
	case model.NamespaceMoveCanceling:
		return []string{"cancel"}
	}
	return []string{}
}

func (h *ApplicationHandler) writeMigrationError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		apiShared.NotFound(c, "应用或迁移记录不存在")
	case errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive):
		apiShared.ApplicationMigrationActive(c, err.Error())
	case errors.Is(err, model.ErrApplicationMigrationConflict), errors.Is(err, model.ErrApplicationMigrationInvalid),
		errors.Is(err, model.ErrApplicationMigrationTarget), errors.Is(err, model.ErrApplicationNamespaceMoveChanged):
		apiShared.Conflict(c, err.Error())
	default:
		var namespaceConflict *model.NamespaceConflictError
		if errors.As(err, &namespaceConflict) {
			apiShared.Conflict(c, namespaceConflict.Error())
			return
		}
		apiShared.Conflict(c, err.Error())
	}
}

func (h *ApplicationHandler) namespaceMoveVolumeCopier(clusterID uint, plan *k8s.ApplicationNamespaceMaintenancePlan) (k8s.NamespaceMoveCopy, error) {
	if len(plan.Claims) == 0 {
		return nil, nil
	}
	if h.serverAddresses == nil {
		return nil, fmt.Errorf("本地卷迁移需要注册源节点的 SSH 连接")
	}
	servers, err := h.serverAddresses.ListServers()
	if err != nil {
		return nil, fmt.Errorf("读取集群服务器失败")
	}
	var server *model.Server
	for i := range servers {
		candidate := &servers[i]
		if candidate.ClusterID != nil && *candidate.ClusterID == clusterID && candidate.K8sNodeName == plan.Node {
			if server != nil {
				return nil, fmt.Errorf("节点 %s 匹配了多个服务器", plan.Node)
			}
			server = candidate
		}
	}
	if server == nil {
		return nil, fmt.Errorf("节点 %s 暂无已注册的 SSH 连接", plan.Node)
	}
	return func(ctx context.Context, source, target string, copyData bool) error {
		return transport.SyncLocalVolumeContext(ctx, server, h.encKey, source, target, copyData)
	}, nil
}
