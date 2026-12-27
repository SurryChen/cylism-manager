package applicationapi

import (
	"context"
	"errors"
	"strings"
	"time"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/repository"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	auditservice "github.com/cylism/cylism-manager/internal/service/audit"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
)

type NamespaceClient interface {
	GetNamespace(context.Context, string) (*corev1.Namespace, error)
	UpdateNamespace(context.Context, *corev1.Namespace) (*corev1.Namespace, error)
	CreateNamespace(context.Context, *corev1.Namespace) (*corev1.Namespace, error)
}

type applicationServerAddressReader interface {
	ListServers() ([]model.Server, error)
}

type ApplicationHandler struct {
	resources        applicationResourceRepository
	applications     applicationManagementRepository
	sessions         repository.IntegrationSessionRepository
	queries          *applicationservice.QueryService
	encKey           []byte
	delegationSecret []byte
	kubernetes       KubernetesAdapter
	clusterClient    func(context.Context, uint) (*k8s.Client, error)
	serverAddresses  applicationServerAddressReader
	workflow         *applicationservice.ReleaseService
	workloads        *applicationservice.WorkloadService
	audit            auditservice.Repository
}

// applicationManagementRepository is the mutation surface used by the
// application aggregate handlers. Keeping it local prevents handlers from
// depending on release-state, integration-session, or domain persistence.
type applicationManagementRepository interface {
	repository.ApplicationQueryRepository
	repository.ApplicationWebhookRepository
	ListProjects() ([]model.Project, error)
	ListProjectsWithArchived() ([]model.Project, error)
	CreateProject(*model.Project) error
	UpdateProject(*model.Project) error
	DeleteProject(uint) error
	GetProjectWorkspace(uint, uint) (*model.Product, error)
	ArchiveProjectWorkspace(uint, uint) (*model.Product, error)
	IsProjectArchived(uint) (bool, error)
	CountProjectEnvironments(uint) (int64, error)
	CountProjectApplications(uint) (int64, error)
	ListEnvironments(uint) ([]model.Environment, error)
	GetEnvironmentByID(uint) (*model.Environment, error)
	CreateEnvironment(*model.Environment) error
	UpdateEnvironment(*model.Environment) error
	DeleteEnvironment(uint) error
	EnsureNamespaceAvailable(string, uint, ...uint) error
	ListEnvironmentNamespaceConflicts() ([]model.NamespaceConflict, error)
	IsEnvironmentNamespaceConflicted(string, ...uint) (bool, error)
	CountEnvironmentApplications(uint) (int64, error)
	CreateApplication(*model.Application) error
	CheckApplicationNamespaceMove(model.ApplicationNamespaceMove) error
	PlanApplicationNamespaceMoveDomains(model.ApplicationNamespaceMove) ([]uint, error)
	GetApplicationMigration(uint) (*model.ApplicationMigration, error)
	GetActiveApplicationMigration(uint) (*model.ApplicationMigration, error)
	ListApplicationMigrations(uint) ([]model.ApplicationMigration, error)
	CreateApplicationMigration(model.ApplicationMigrationCreate) (*model.ApplicationMigration, error)
	UpdateApplicationMigration(*model.ApplicationMigration, string, string) error
	CompleteApplicationMigration(*model.ApplicationMigration, string, string) error
	UpdateApplicationMigrationCleanup(*model.ApplicationMigration, string, string) error
	AdoptApplicationMigration(uint, uint, uint) (*model.ApplicationMigration, error)
	AddApplicationMigrationEvent(uint, string, string, string) error
	ListApplicationMigrationEvents(uint) ([]model.ApplicationMigrationEvent, error)
	DeleteUnreleasedApplication(uint) error
	MarkApplicationUninstalled(uint, time.Time) error
	HasPendingDatabaseOperationForApplication(uint) (bool, error)
	UpdateApplication(*model.Application) error
	ReplaceApplicationCapabilities(uint, []string) (*model.Application, error)
	GetLatestSuccessfulRelease(uint) (*model.Release, error)
	ListApplicationProductVersions(uint, uint) ([]model.ApplicationProductVersion, error)
	ListApplicationDeploymentTemplates(uint) ([]model.ApplicationDeploymentTemplate, error)
	GetApplicationDeploymentTemplate(uint, uint) (*model.ApplicationDeploymentTemplate, error)
	ListDatabaseBindingsForTemplate(uint) ([]model.DatabaseBinding, error)
	GetDatabaseInstance(uint) (*model.DatabaseInstance, error)
	GetDefaultApplicationDeploymentTemplate(uint) (*model.ApplicationDeploymentTemplate, error)
	CreateApplicationDeploymentTemplate(*model.ApplicationDeploymentTemplate, bool) error
	UpdateApplicationDeploymentTemplate(*model.ApplicationDeploymentTemplate) error
	UpdateApplicationDeploymentTemplateIfRevision(*model.ApplicationDeploymentTemplate, uint) error
	SaveDeploymentTemplateEdit(*model.ApplicationDeploymentTemplate, uint, []model.ApplicationManagedFile, *auditservice.AuditEventInput) error
	DeleteApplicationDeploymentTemplate(uint, uint) error
	SetDefaultApplicationDeploymentTemplate(uint, uint) error
	ListApplicationCatalogItems() ([]model.ApplicationCatalogItem, error)
	ListApplicationCatalogInstallations(uint, uint) ([]model.ApplicationCatalogInstallation, error)
	GetApplicationCatalogItem(uint) (*model.ApplicationCatalogItem, error)
	CreateApplicationCatalogItem(*model.ApplicationCatalogItem) error
	UpdateApplicationCatalogItem(*model.ApplicationCatalogItem, uint) error
	DeleteApplicationCatalogItem(uint) error
	ImportApplicationCatalogItems(uint, uint, uint, []model.ApplicationCatalogItem) ([]model.ApplicationCatalogInstallation, error)
	ListApplicationEndpoints(uint) ([]model.ApplicationEndpoint, error)
	GetApplicationEndpoint(uint, uint) (*model.ApplicationEndpoint, error)
	CreateApplicationEndpoint(*model.ApplicationEndpoint) error
	UpdateApplicationEndpoint(*model.ApplicationEndpoint) error
	DeleteApplicationEndpoint(uint, uint) error
	CountApplicationEndpointRoute(uint, string, uint) (int64, error)
	ListManagedDomainEndpoints(uint) ([]model.ApplicationEndpoint, error)
	CommitManagedDomainTransfer(model.ManagedDomain, model.Application, []model.ApplicationEndpoint, []model.ApplicationEndpoint) error
}

type applicationResourceRepository interface {
	repository.ReleaseWorkflowRepository
	repository.ApplicationManagedFileRepository
	repository.ApplicationDomainReader
	GetApplicationEndpoint(uint, uint) (*model.ApplicationEndpoint, error)
	GetApplicationDeploymentTemplate(uint, uint) (*model.ApplicationDeploymentTemplate, error)
	UpdateApplicationDeploymentTemplateIfRevision(*model.ApplicationDeploymentTemplate, uint) error
}

// ApplicationHandlerDependencies is the complete persistence contract needed
// to compose the application HTTP aggregate. It replaces the broader shared
// repository aggregate at this package boundary.
type ApplicationHandlerDependencies interface {
	applicationResourceRepository
	applicationManagementRepository
	repository.IntegrationSessionRepository
}

func (h *ApplicationHandler) WithServerAddressReader(reader applicationServerAddressReader) *ApplicationHandler {
	h.serverAddresses = reader
	return h
}

func (h *ApplicationHandler) WithDelegationSecret(secret []byte) *ApplicationHandler {
	h.delegationSecret = append([]byte(nil), secret...)
	return h
}

func (h *ApplicationHandler) WithAudit(logs auditservice.Repository) *ApplicationHandler {
	h.audit = logs
	return h
}

type workloadKindRequest struct {
	WorkloadKind string `json:"workload_kind"`
}

type applicationCapabilitiesRequest struct {
	Capabilities []string `json:"capabilities"`
}

// applicationDiscoveryInfo is intentionally limited to metadata needed by
// authorized management UIs. It never embeds templates or Secret references.

// NewApplicationHandlerWithDependencies constructs a handler from Bootstrap
// dependencies. It never creates a query service when one was not provided.
func NewApplicationHandlerWithDependencies(resources ApplicationHandlerDependencies, queries *applicationservice.QueryService, encKey []byte, dependencies KubernetesAdapter) *ApplicationHandler {
	return newApplicationHandler(resources, queries, encKey, dependencies)
}

func newApplicationHandler(resources ApplicationHandlerDependencies, queries *applicationservice.QueryService, encKey []byte, dependencies KubernetesAdapter) *ApplicationHandler {
	var applier applicationservice.ResourceApplier
	if dependencies != nil {
		applier = dependencies
	}
	handler := &ApplicationHandler{
		resources: resources, applications: resources, sessions: resources,
		queries: queries, encKey: append([]byte(nil), encKey...), kubernetes: dependencies,
		workflow: applicationservice.NewReleaseService(resources, encKey, applier),
	}
	handler.workloads = applicationservice.NewWorkloadService(resources, dependencies)
	return handler
}

func (h *ApplicationHandler) releaseWorkflow() *applicationservice.ReleaseService {
	return h.workflow
}

func (h *ApplicationHandler) namespaces() NamespaceClient {
	return h.kubernetes
}

func (h *ApplicationHandler) ListApplications(c *gin.Context) {
	projectID, err := apiShared.OptionalID(strings.TrimSpace(c.Query("project_id")))
	if err != nil {
		apiShared.BadRequest(c, "项目 ID 无效")
		return
	}
	environmentID, err := apiShared.OptionalID(strings.TrimSpace(c.Query("environment_id")))
	if err != nil {
		apiShared.BadRequest(c, "环境 ID 无效")
		return
	}
	applications, err := h.queries.ListApplications(projectID, environmentID)
	if err != nil {
		apiShared.DBError(c, err.Error())
		return
	}
	apiShared.Success(c, apiShared.ApplicationsDTO(applications))
}

// UpdateCapabilities replaces opaque application metadata. Capability values
// are not interpreted as authorization and do not affect a release.

func (h *ApplicationHandler) UpdateCapabilities(c *gin.Context) {
	applicationID, err := apiShared.ParseID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "应用 ID 无效")
		return
	}
	var req applicationCapabilitiesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		apiShared.BadRequest(c, "能力标签定义无效")
		return
	}
	app, err := h.applications.ReplaceApplicationCapabilities(applicationID, req.Capabilities)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		apiShared.NotFound(c, "应用不存在")
		return
	}
	if err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	apiShared.Success(c, apiShared.ApplicationDTO(app))
}

// DiscoverApplications provides a project-scoped, sanitized view for other
// control-plane UIs. It deliberately excludes deployment template data and
// all Secret references.

func (h *ApplicationHandler) GetApplication(c *gin.Context) {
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
	var releases []model.Release
	if c.Query("releases") != "false" {
		releases, _ = h.queries.ListReleases(id)
	}
	activeRelease, activeErr := h.resources.GetLatestSuccessfulRelease(id)
	if activeErr != nil {
		activeRelease = nil
	}
	apiShared.Success(c, gin.H{"application": apiShared.ApplicationDTO(app), "releases": apiShared.ReleasesDTO(releases), "active_release": apiShared.ReleaseDTO(activeRelease)})
}

func (h *ApplicationHandler) UpdateWorkloadKind(c *gin.Context) {
	if h.kubernetes == nil || !h.kubernetes.KubernetesAvailable() {
		apiShared.K8sUnavailable(c)
		return
	}
	applicationID, err := apiShared.ParseID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "应用 ID 无效")
		return
	}
	var req workloadKindRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		apiShared.BadRequest(c, "工作负载类型无效")
		return
	}
	req.WorkloadKind = strings.ToLower(strings.TrimSpace(req.WorkloadKind))
	if req.WorkloadKind != applicationservice.WorkloadKindDeployment && req.WorkloadKind != applicationservice.WorkloadKindStatefulSet {
		apiShared.ValidationError(c, "工作负载类型必须为 Deployment 或 StatefulSet")
		return
	}
	unlock, ok := h.acquireApplicationRuntimeMutation(c, applicationID)
	if !ok {
		return
	}
	defer unlock()
	app, err := h.queries.GetApplication(applicationID)
	if err != nil {
		apiShared.NotFound(c, "应用不存在")
		return
	}
	if app.WorkloadKind == req.WorkloadKind {
		apiShared.Success(c, apiShared.ApplicationDTO(app))
		return
	}
	if err := h.workloads.UpdateKind(c.Request.Context(), app, req.WorkloadKind); err != nil {
		if errors.Is(err, applicationservice.ErrWorkloadSnapshot) {
			apiShared.DBError(c, "读取成功发布快照失败")
			return
		}
		if errors.Is(err, applicationservice.ErrWorkloadPersistence) {
			apiShared.DBError(c, err.Error())
			return
		}
		apiShared.ValidationError(c, err.Error())
		return
	}
	apiShared.Success(c, apiShared.ApplicationDTO(app))
}

func (h *ApplicationHandler) CreateApplication(c *gin.Context) {
	var req struct {
		ProjectID     uint   `json:"project_id"`
		EnvironmentID uint   `json:"environment_id"`
		Name          string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID == 0 || req.EnvironmentID == 0 || strings.TrimSpace(req.Name) == "" {
		apiShared.BadRequest(c, "项目、环境和应用名称必填")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if err := applicationservice.ValidateApplicationName(req.Name); err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	environment, err := h.queries.ResolveEnvironment(req.ProjectID, req.EnvironmentID)
	if err != nil {
		apiShared.ValidationError(c, "环境不属于所选项目")
		return
	}
	if h.clusterClient != nil && environment.ClusterID == 0 {
		apiShared.ValidationError(c, "环境尚未绑定集群")
		return
	}
	if err := h.applications.EnsureNamespaceAvailable(environment.Namespace, environment.ID, environment.ClusterID); err != nil {
		apiShared.Conflict(c, "环境命名空间存在冲突，请先完成迁移")
		return
	}
	app := &model.Application{ProjectID: req.ProjectID, EnvironmentID: req.EnvironmentID, Name: req.Name, WorkloadKind: "deployment", CreatedBy: apiShared.UserID(c)}
	if err := h.applications.CreateApplication(app); err != nil {
		if errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive) {
			apiShared.ApplicationMigrationActive(c, err.Error())
			return
		}
		if errors.Is(err, model.ErrProjectArchived) {
			apiShared.Conflict(c, err.Error())
			return
		}
		apiShared.Conflict(c, "该环境内应用名称已存在")
		return
	}
	apiShared.Success(c, apiShared.ApplicationDTO(app))
}

func (h *ApplicationHandler) DeleteApplication(c *gin.Context) {
	id, err := apiShared.ParseID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "部署组件 ID 无效")
		return
	}
	if err := h.applications.DeleteUnreleasedApplication(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiShared.NotFound(c, "部署组件不存在")
			return
		}
		if errors.Is(err, model.ErrApplicationRequiresUninstall) {
			apiShared.Conflict(c, err.Error())
			return
		}
		apiShared.DBError(c, err.Error())
		return
	}
	apiShared.Success(c, gin.H{"deleted": true})
}
