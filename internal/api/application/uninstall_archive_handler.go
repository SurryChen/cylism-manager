package applicationapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	auditservice "github.com/cylism/cylism-manager/internal/service/audit"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type applicationUninstallPreview struct {
	ApplicationID          uint                               `json:"application_id"`
	ApplicationName        string                             `json:"application_name"`
	ProjectID              uint                               `json:"project_id"`
	EnvironmentID          uint                               `json:"environment_id"`
	Namespace              string                             `json:"namespace"`
	AlreadyUninstalled     bool                               `json:"already_uninstalled"`
	UninstalledAt          *time.Time                         `json:"uninstalled_at,omitempty"`
	CanUninstall           bool                               `json:"can_uninstall"`
	Blockers               []string                           `json:"blockers"`
	Resources              []k8s.ApplicationUninstallResource `json:"resources"`
	PersistentVolumeClaims []k8s.PersistentVolumeClaimInfo    `json:"persistent_volume_claims"`
	KubernetesAvailable    bool                               `json:"kubernetes_available"`
}

type applicationUninstallRequest struct {
	CleanupData        bool `json:"cleanup_data"`
	ConfirmCleanupData bool `json:"confirm_cleanup_data"`
}

type projectArchiveApplication struct {
	ID              uint       `json:"id"`
	Name            string     `json:"name"`
	EnvironmentName string     `json:"environment_name"`
	Namespace       string     `json:"namespace"`
	Status          string     `json:"status"`
	UninstalledAt   *time.Time `json:"uninstalled_at,omitempty"`
	NeedsUninstall  bool       `json:"needs_uninstall"`
}

type projectArchivePreview struct {
	ProjectID              uint                            `json:"project_id"`
	ProjectName            string                          `json:"project_name"`
	ProductID              uint                            `json:"product_id,omitempty"`
	Stage                  string                          `json:"stage,omitempty"`
	AlreadyArchived        bool                            `json:"already_archived"`
	CanArchive             bool                            `json:"can_archive"`
	CleanupAvailable       bool                            `json:"cleanup_available"`
	Applications           []projectArchiveApplication     `json:"applications"`
	PersistentVolumeClaims []k8s.PersistentVolumeClaimInfo `json:"persistent_volume_claims"`
	Blockers               []string                        `json:"blockers"`
	Warnings               []string                        `json:"warnings"`
}

type projectArchiveRequest struct {
	CleanupData        bool `json:"cleanup_data"`
	ConfirmCleanupData bool `json:"confirm_cleanup_data"`
}

type applicationVolumeSpec struct {
	Volumes []struct {
		ClaimName string `json:"claim_name"`
	} `json:"volumes"`
}

func (h *ApplicationHandler) ownedApplicationForManagement(c *gin.Context, app *model.Application) bool {
	userID := apiShared.UserID(c)
	if userID != 0 && app.Project.OwnerID != 0 && app.Project.OwnerID != userID {
		apiShared.NotFound(c, "应用不存在")
		return false
	}
	return true
}

func (h *ApplicationHandler) ownedProjectForManagement(c *gin.Context, project *model.Project) bool {
	userID := apiShared.UserID(c)
	if userID != 0 && project.OwnerID != 0 && project.OwnerID != userID {
		apiShared.NotFound(c, "项目不存在")
		return false
	}
	return true
}

func (h *ApplicationHandler) applicationClaimNames(applicationID uint) ([]string, error) {
	claims := make(map[string]struct{})
	collect := func(raw string) {
		var spec applicationVolumeSpec
		if json.Unmarshal([]byte(raw), &spec) != nil {
			return
		}
		for _, volume := range spec.Volumes {
			if volume.ClaimName != "" {
				claims[volume.ClaimName] = struct{}{}
			}
		}
	}
	templates, err := h.applications.ListApplicationDeploymentTemplates(applicationID)
	if err != nil {
		return nil, err
	}
	for _, template := range templates {
		collect(template.Spec)
	}
	releases, err := h.applications.ListReleases(applicationID)
	if err != nil {
		return nil, err
	}
	for _, release := range releases {
		collect(release.DesiredSpec)
	}
	names := make([]string, 0, len(claims))
	for name := range claims {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func applicationUninstallScope(app *model.Application, claims, excludedClaims []string) k8s.ApplicationUninstallScope {
	return k8s.ApplicationUninstallScope{
		ApplicationName:    app.Name,
		Namespace:          app.Environment.Namespace,
		IngressNamespace:   app.IngressNamespace,
		EnvironmentID:      app.EnvironmentID,
		ClaimNames:         claims,
		ExcludedClaimNames: excludedClaims,
	}
}

func (h *ApplicationHandler) sharedClaimNamesForApplication(app *model.Application, allowed map[uint]struct{}) ([]string, error) {
	applications, err := h.queries.ListApplications(0, app.EnvironmentID)
	if err != nil {
		return nil, err
	}
	shared := make(map[string]struct{})
	for i := range applications {
		other := &applications[i]
		if other.ID == app.ID {
			continue
		}
		if _, isAllowed := allowed[other.ID]; isAllowed {
			continue
		}
		claims, err := h.applicationClaimNames(other.ID)
		if err != nil {
			return nil, err
		}
		for _, claim := range claims {
			shared[claim] = struct{}{}
		}
	}
	names := make([]string, 0, len(shared))
	for name := range shared {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (h *ApplicationHandler) applicationOperationBlockers(app *model.Application) ([]string, []model.Release, error) {
	blockers := make([]string, 0, 3)
	active, err := h.applications.GetActiveApplicationMigration(app.ID)
	if err != nil {
		return nil, nil, err
	}
	if active != nil {
		blockers = append(blockers, "存在进行中的迁移，请先完成或取消")
	}
	releases, err := h.applications.ListReleases(app.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, release := range releases {
		if release.Status != model.ReleaseStatusSucceeded && release.Status != model.ReleaseStatusFailed && release.Status != model.ReleaseStatusRolledBack {
			blockers = append(blockers, fmt.Sprintf("发布 #%d 尚未结束", release.Sequence))
			break
		}
	}
	pending, err := h.applications.HasPendingDatabaseOperationForApplication(app.ID)
	if err != nil {
		return nil, nil, err
	}
	if pending {
		blockers = append(blockers, "存在进行中的数据库任务，请先处理")
	}
	return blockers, releases, nil
}

func applicationHasRuntimeResources(releases []model.Release, app *model.Application) bool {
	return len(releases) > 0 || len(app.Endpoints) > 0
}

func bindOptionalJSON(c *gin.Context, target any) bool {
	if c.Request.Body == nil {
		return true
	}
	if err := c.ShouldBindJSON(target); err != nil && !errors.Is(err, io.EOF) {
		apiShared.BadRequest(c, "请求内容格式无效")
		return false
	}
	return true
}

func (h *ApplicationHandler) buildApplicationUninstallPreview(c *gin.Context, app *model.Application) (*applicationUninstallPreview, error) {
	preview := &applicationUninstallPreview{
		ApplicationID: app.ID, ApplicationName: app.Name, ProjectID: app.ProjectID,
		EnvironmentID: app.EnvironmentID, Namespace: app.Environment.Namespace,
		AlreadyUninstalled: app.UninstalledAt != nil, UninstalledAt: app.UninstalledAt,
		Blockers: []string{}, Resources: []k8s.ApplicationUninstallResource{},
		PersistentVolumeClaims: []k8s.PersistentVolumeClaimInfo{},
	}
	blockers, _, err := h.applicationOperationBlockers(app)
	if err != nil {
		return nil, err
	}
	preview.Blockers = append(preview.Blockers, blockers...)
	archived, err := h.applications.IsProjectArchived(app.ProjectID)
	if err != nil {
		return nil, err
	}
	if archived {
		preview.Blockers = append(preview.Blockers, model.ErrProjectArchived.Error())
	}
	if app.Environment.ClusterID == 0 {
		preview.Blockers = append(preview.Blockers, "环境尚未绑定集群")
		return preview, nil
	}
	scoped, err := h.forCluster(c.Request.Context(), app.Environment.ClusterID)
	if err != nil {
		preview.Blockers = append(preview.Blockers, err.Error())
		return preview, nil
	}
	if scoped.kubernetes == nil || !scoped.kubernetes.KubernetesAvailable() {
		preview.Blockers = append(preview.Blockers, "集群 Kubernetes 客户端不可用")
		return preview, nil
	}
	preview.KubernetesAvailable = true
	claims, err := h.applicationClaimNames(app.ID)
	if err != nil {
		return nil, err
	}
	shared, err := h.sharedClaimNamesForApplication(app, map[uint]struct{}{app.ID: {}})
	if err != nil {
		return nil, err
	}
	plan, err := scoped.kubernetes.PlanApplicationUninstall(c.Request.Context(), applicationUninstallScope(app, claims, shared))
	if err != nil {
		preview.Blockers = append(preview.Blockers, "读取集群资源失败："+err.Error())
		return preview, nil
	}
	preview.Resources = plan.Resources
	preview.PersistentVolumeClaims = plan.PersistentVolumeClaims
	preview.CanUninstall = len(preview.Blockers) == 0
	return preview, nil
}

func (h *ApplicationHandler) ApplicationUninstallPreview(c *gin.Context) {
	id, err := apiShared.ParseID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "应用 ID 无效")
		return
	}
	app, err := h.queries.GetApplication(id)
	if err != nil {
		apiShared.NotFound(c, "应用不存在")
		return
	}
	if !h.ownedApplicationForManagement(c, app) {
		return
	}
	preview, err := h.buildApplicationUninstallPreview(c, app)
	if err != nil {
		apiShared.DBError(c, "读取应用卸载信息失败")
		return
	}
	apiShared.Success(c, preview)
}

func (h *ApplicationHandler) UninstallApplication(c *gin.Context) {
	id, err := apiShared.ParseID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "应用 ID 无效")
		return
	}
	var request applicationUninstallRequest
	if !bindOptionalJSON(c, &request) {
		return
	}
	if request.CleanupData && !request.ConfirmCleanupData {
		apiShared.BadRequest(c, "请确认删除应用数据卷，数据删除后不可恢复")
		return
	}
	app, err := h.queries.GetApplication(id)
	if err != nil {
		apiShared.NotFound(c, "应用不存在")
		return
	}
	if !h.ownedApplicationForManagement(c, app) {
		return
	}
	unlock, ok := h.acquireApplicationRuntimeMutation(c, id)
	if !ok {
		return
	}
	defer unlock()
	preview, err := h.buildApplicationUninstallPreview(c, app)
	if err != nil {
		apiShared.DBError(c, "读取应用卸载信息失败")
		return
	}
	if len(preview.Blockers) > 0 {
		apiShared.Conflict(c, preview.Blockers[0])
		return
	}
	if app.Environment.ClusterID == 0 {
		apiShared.Conflict(c, "环境尚未绑定集群")
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), app.Environment.ClusterID)
	if err != nil {
		apiShared.Conflict(c, err.Error())
		return
	}
	if scoped.kubernetes == nil || !scoped.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	claims, err := h.applicationClaimNames(app.ID)
	if err != nil {
		apiShared.DBError(c, "读取应用数据卷引用失败")
		return
	}
	shared, err := h.sharedClaimNamesForApplication(app, map[uint]struct{}{app.ID: {}})
	if err != nil {
		apiShared.DBError(c, "读取共享数据卷失败")
		return
	}
	result, err := scoped.kubernetes.UninstallApplication(c.Request.Context(), applicationUninstallScope(app, claims, shared), request.CleanupData)
	if err != nil {
		h.recordUninstallAudit(c, app, request.CleanupData, 0, model.AuditOutcomeFailed, err.Error())
		apiShared.InternalError(c, "卸载应用失败："+err.Error())
		return
	}
	now := time.Now()
	if err := h.applications.MarkApplicationUninstalled(app.ID, now); err != nil {
		if errors.Is(err, model.ErrApplicationUninstallActive) || errors.Is(err, model.ErrProjectArchived) {
			apiShared.Conflict(c, err.Error())
			return
		}
		apiShared.DBError(c, "保存应用卸载状态失败")
		return
	}
	updated, err := h.queries.GetApplication(app.ID)
	if err != nil {
		apiShared.DBError(c, "读取应用状态失败")
		return
	}
	h.recordUninstallAudit(c, app, request.CleanupData, len(result.DeletedPersistentVolumeClaims), model.AuditOutcomeSucceeded, "卸载应用集群资源")
	apiShared.Success(c, gin.H{
		"application":                      apiShared.ApplicationDTO(updated),
		"deleted_resources":                result.DeletedResources,
		"deleted_persistent_volume_claims": result.DeletedPersistentVolumeClaims,
		"data_retained":                    len(preview.PersistentVolumeClaims) > 0 && !request.CleanupData,
	})
}

func (h *ApplicationHandler) recordUninstallAudit(c *gin.Context, app *model.Application, cleanup bool, deletedPVCs int, outcome, detail string) {
	if h.audit == nil || app == nil {
		return
	}
	_ = auditservice.NewService(h.audit).Record(auditservice.AuditEventInput{
		Action: "application.uninstall", ResourceType: "application", ResourceID: app.ID, TargetName: app.Name,
		Actor:  auditservice.Actor{Type: model.AuditActorUser, ID: apiShared.UserID(c)},
		Source: model.AuditSourceAPI, Outcome: outcome, Summary: "卸载应用 " + app.Name,
		Metadata: map[string]any{"detail": detail, "cleanup_data": cleanup, "deleted_pvcs": deletedPVCs},
	})
}

func (h *ApplicationHandler) buildProjectArchivePreview(c *gin.Context, project *model.Project) (*projectArchivePreview, error) {
	ownerID := apiShared.UserID(c)
	if ownerID == 0 || project.OwnerID == 0 {
		ownerID = project.OwnerID
	}
	product, err := h.applications.GetProjectWorkspace(ownerID, project.ID)
	if err != nil {
		return nil, err
	}
	applications, err := h.queries.ListApplications(project.ID)
	if err != nil {
		return nil, err
	}
	projectApplications := make(map[uint]struct{}, len(applications))
	for i := range applications {
		projectApplications[applications[i].ID] = struct{}{}
	}
	preview := &projectArchivePreview{
		ProjectID: project.ID, ProjectName: project.Name, ProductID: product.ID,
		Stage: product.Stage, AlreadyArchived: product.Stage == model.ProductStageArchived,
		Applications:           make([]projectArchiveApplication, 0, len(applications)),
		PersistentVolumeClaims: []k8s.PersistentVolumeClaimInfo{},
		Blockers:               []string{}, Warnings: []string{},
		CleanupAvailable: true,
	}
	warnings := make(map[string]struct{})
	addWarning := func(message string) {
		if _, exists := warnings[message]; exists {
			return
		}
		warnings[message] = struct{}{}
		preview.Warnings = append(preview.Warnings, message)
		preview.CleanupAvailable = false
	}
	claimMap := make(map[string]k8s.PersistentVolumeClaimInfo)
	for i := range applications {
		app := &applications[i]
		operationBlockers, releases, err := h.applicationOperationBlockers(app)
		if err != nil {
			return nil, err
		}
		needsUninstall := app.UninstalledAt == nil && applicationHasRuntimeResources(releases, app)
		status := "draft"
		if app.UninstalledAt != nil {
			status = "uninstalled"
		} else if needsUninstall {
			status = "active"
		}
		preview.Applications = append(preview.Applications, projectArchiveApplication{
			ID: app.ID, Name: app.Name, EnvironmentName: app.Environment.Name,
			Namespace: app.Environment.Namespace, Status: status,
			UninstalledAt: app.UninstalledAt, NeedsUninstall: needsUninstall,
		})
		if needsUninstall {
			preview.Blockers = append(preview.Blockers, fmt.Sprintf("应用 %s 尚未卸载", app.Name))
		}
		for _, blocker := range operationBlockers {
			preview.Blockers = append(preview.Blockers, fmt.Sprintf("应用 %s %s", app.Name, blocker))
		}
		claims, err := h.applicationClaimNames(app.ID)
		if err != nil {
			return nil, err
		}
		if len(claims) == 0 {
			continue
		}
		if app.Environment.ClusterID == 0 {
			addWarning(fmt.Sprintf("环境 %s 尚未绑定集群，无法读取数据卷", app.Environment.Name))
			continue
		}
		scoped, err := h.forCluster(c.Request.Context(), app.Environment.ClusterID)
		if err != nil {
			addWarning(fmt.Sprintf("环境 %s 无法连接集群：%s", app.Environment.Name, err.Error()))
			continue
		}
		if scoped.kubernetes == nil || !scoped.kubernetes.KubernetesAvailable() {
			addWarning(fmt.Sprintf("环境 %s 的集群 Kubernetes 客户端不可用", app.Environment.Name))
			continue
		}
		shared, err := h.sharedClaimNamesForApplication(app, projectApplications)
		if err != nil {
			return nil, err
		}
		plan, err := scoped.kubernetes.PlanApplicationUninstall(c.Request.Context(), applicationUninstallScope(app, claims, shared))
		if err != nil {
			addWarning(fmt.Sprintf("环境 %s 读取数据卷失败：%s", app.Environment.Name, err.Error()))
			continue
		}
		for _, claim := range plan.PersistentVolumeClaims {
			claimMap[claim.Namespace+"\x00"+claim.Name] = claim
		}
	}
	claims := make([]k8s.PersistentVolumeClaimInfo, 0, len(claimMap))
	for _, claim := range claimMap {
		claims = append(claims, claim)
	}
	sort.Slice(claims, func(i, j int) bool {
		if claims[i].Namespace != claims[j].Namespace {
			return claims[i].Namespace < claims[j].Namespace
		}
		return claims[i].Name < claims[j].Name
	})
	preview.PersistentVolumeClaims = claims
	preview.CanArchive = !preview.AlreadyArchived && len(preview.Blockers) == 0
	return preview, nil
}

func (h *ApplicationHandler) ProjectArchivePreview(c *gin.Context) {
	projectID, err := apiShared.ParseID(c.Param("projectID"))
	if err != nil {
		apiShared.BadRequest(c, "项目 ID 无效")
		return
	}
	project, err := h.queries.GetProject(projectID)
	if err != nil {
		apiShared.NotFound(c, "项目不存在")
		return
	}
	if !h.ownedProjectForManagement(c, project) {
		return
	}
	preview, err := h.buildProjectArchivePreview(c, project)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiShared.NotFound(c, "项目资料不存在")
			return
		}
		apiShared.DBError(c, "读取项目归档信息失败")
		return
	}
	apiShared.Success(c, preview)
}

func (h *ApplicationHandler) ArchiveProject(c *gin.Context) {
	projectID, err := apiShared.ParseID(c.Param("projectID"))
	if err != nil {
		apiShared.BadRequest(c, "项目 ID 无效")
		return
	}
	var request projectArchiveRequest
	if !bindOptionalJSON(c, &request) {
		return
	}
	if request.CleanupData && !request.ConfirmCleanupData {
		apiShared.BadRequest(c, "请确认清理项目数据卷，数据删除后不可恢复")
		return
	}
	project, err := h.queries.GetProject(projectID)
	if err != nil {
		apiShared.NotFound(c, "项目不存在")
		return
	}
	if !h.ownedProjectForManagement(c, project) {
		return
	}
	preview, err := h.buildProjectArchivePreview(c, project)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiShared.NotFound(c, "项目资料不存在")
			return
		}
		apiShared.DBError(c, "读取项目归档信息失败")
		return
	}
	if preview.AlreadyArchived {
		h.recordProjectArchiveAudit(c, project, request.CleanupData, 0, model.AuditOutcomeSucceeded, "项目已归档")
		ownerID := apiShared.UserID(c)
		if ownerID == 0 || project.OwnerID == 0 {
			ownerID = project.OwnerID
		}
		product, productErr := h.applications.GetProjectWorkspace(ownerID, project.ID)
		if productErr != nil {
			apiShared.DBError(c, "读取项目资料失败")
			return
		}
		apiShared.Success(c, gin.H{"product": product, "deleted_persistent_volume_claims": []k8s.PersistentVolumeClaimInfo{}})
		return
	}
	if len(preview.Blockers) > 0 {
		apiShared.Conflict(c, preview.Blockers[0])
		return
	}
	if request.CleanupData && !preview.CleanupAvailable {
		apiShared.Conflict(c, "部分环境无法确认数据卷清理范围，请先修复集群连接或选择保留数据归档")
		return
	}
	ownerID := apiShared.UserID(c)
	if ownerID == 0 || project.OwnerID == 0 {
		ownerID = project.OwnerID
	}
	deletedClaims := make([]k8s.PersistentVolumeClaimInfo, 0)
	if request.CleanupData && len(preview.PersistentVolumeClaims) > 0 {
		applications, err := h.queries.ListApplications(project.ID)
		if err != nil {
			apiShared.DBError(c, "读取项目应用失败")
			return
		}
		projectApplications := make(map[uint]struct{}, len(applications))
		for i := range applications {
			projectApplications[applications[i].ID] = struct{}{}
		}
		for i := range applications {
			app := &applications[i]
			claims, err := h.applicationClaimNames(app.ID)
			if err != nil {
				apiShared.DBError(c, "读取应用数据卷引用失败")
				return
			}
			if len(claims) == 0 || app.Environment.ClusterID == 0 {
				continue
			}
			scoped, err := h.forCluster(c.Request.Context(), app.Environment.ClusterID)
			if err != nil || scoped.kubernetes == nil || !scoped.kubernetes.KubernetesAvailable() {
				if err != nil {
					apiShared.Conflict(c, err.Error())
				} else {
					apiShared.K8sUnavailable(c)
				}
				return
			}
			shared, err := h.sharedClaimNamesForApplication(app, projectApplications)
			if err != nil {
				apiShared.DBError(c, "读取共享数据卷失败")
				return
			}
			result, err := scoped.kubernetes.UninstallApplication(c.Request.Context(), applicationUninstallScope(app, claims, shared), true)
			if err != nil {
				h.recordProjectArchiveAudit(c, project, true, len(deletedClaims), model.AuditOutcomeFailed, err.Error())
				apiShared.InternalError(c, "清理项目数据卷失败："+err.Error())
				return
			}
			deletedClaims = append(deletedClaims, result.DeletedPersistentVolumeClaims...)
		}
	}
	product, err := h.applications.ArchiveProjectWorkspace(ownerID, project.ID)
	if err != nil {
		if errors.Is(err, model.ErrProjectArchiveBlocked) || errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive) {
			apiShared.Conflict(c, err.Error())
			return
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiShared.NotFound(c, "项目资料不存在")
			return
		}
		apiShared.DBError(c, "归档项目失败")
		return
	}
	h.recordProjectArchiveAudit(c, project, request.CleanupData, len(deletedClaims), model.AuditOutcomeSucceeded, "归档项目")
	apiShared.Success(c, gin.H{"product": product, "deleted_persistent_volume_claims": deletedClaims})
}

func (h *ApplicationHandler) recordProjectArchiveAudit(c *gin.Context, project *model.Project, cleanup bool, deletedPVCs int, outcome, detail string) {
	if h.audit == nil || project == nil {
		return
	}
	_ = auditservice.NewService(h.audit).Record(auditservice.AuditEventInput{
		Action: "project.archive", ResourceType: "project", ResourceID: project.ID, TargetName: project.Name,
		Actor:  auditservice.Actor{Type: model.AuditActorUser, ID: apiShared.UserID(c)},
		Source: model.AuditSourceAPI, Outcome: outcome, Summary: "归档项目 " + project.Name,
		Metadata: map[string]any{"detail": detail, "cleanup_data": cleanup, "deleted_pvcs": deletedPVCs},
	})
}
