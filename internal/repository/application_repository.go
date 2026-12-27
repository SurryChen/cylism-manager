package repository

import (
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	auditservice "github.com/cylism/cylism-manager/internal/service/audit"
	"github.com/cylism/cylism-manager/internal/store"
)

// ApplicationReader loads a single application with the project and
// environment data required to render or release it.
type ApplicationReader interface {
	GetApplication(uint) (*model.Application, error)
}

// ApplicationQueryRepository is the read model used by application views.
// It deliberately excludes mutation and Kubernetes operations.
type ApplicationQueryRepository interface {
	ApplicationReader
	GetProject(uint) (*model.Project, error)
	GetEnvironment(uint, uint) (*model.Environment, error)
	ListApplications(...uint) ([]model.Application, error)
	ListReleases(uint) ([]model.Release, error)
	ListReleasesPage([]uint, int, int) ([]model.Release, int64, error)
	ListReleasesByApplications([]uint) (map[uint][]model.Release, error)
}

type ApplicationWebhookRepository interface {
	GetApplicationDeployWebhook(uint) (*model.ApplicationDeployWebhook, error)
	SaveApplicationDeployWebhook(*model.ApplicationDeployWebhook) error
	DisableApplicationDeployWebhook(uint) error
	ConsumeApplicationDeployWebhookNonce(*model.ApplicationDeployWebhook, string, time.Time) error
}

// ApplicationManagementRepository contains the application-owned persistence
// operations used by project, environment, template, and endpoint handlers.
// Cross-domain resources, such as image registries and managed domains, stay
// outside this interface so their ownership remains explicit.
type ApplicationManagementRepository interface {
	ApplicationQueryRepository
	ApplicationWebhookRepository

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
	GetDatabaseBindingForTemplate(uint) (*model.DatabaseBinding, error)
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

// ReleaseRepository contains the durable state transitions used by the
// release state machine. The service owns the transition order; the
// repository only persists the resulting records.
type ReleaseRepository interface {
	ApplicationReader
	ListReleases(uint) ([]model.Release, error)
	CreateRelease(*model.Release) error
	GetRelease(uint) (*model.Release, error)
	UpdateRelease(*model.Release) error
	CreateReleaseOperation(*model.ReleaseOperation) error
	UpdateReleaseOperation(*model.ReleaseOperation) error
	CreateOperationLog(*model.OperationLog) error
	UpdateOperationLog(*model.OperationLog) error
}

// ReleaseWorkflowRepository extends the release state repository with the
// current editable application resources used to prepare a release.
type ReleaseWorkflowRepository interface {
	ReleaseRepository
	GetDefaultApplicationDeploymentTemplate(uint) (*model.ApplicationDeploymentTemplate, error)
	GetLatestSuccessfulRelease(uint) (*model.Release, error)
	UpsertApplicationManagedFile(*model.ApplicationManagedFile) error
	DisableApplicationManagedFilesNotIn(uint, map[string]struct{}) error
	GetImageRegistryForProject(uint, uint) (*model.ImageRegistry, error)
	ListNodeRegistryMirrors() ([]model.NodeRegistryMirror, error)
	ListApplicationEndpoints(uint) ([]model.ApplicationEndpoint, error)
	UpdateApplicationEndpoint(*model.ApplicationEndpoint) error
}

// ApplicationManagedFileRepository persists the ConfigMap/Secret bindings
// exposed by application integrations. It is intentionally separate from the
// release state machine: integration callers need to read and edit a binding
// without gaining release-transition methods.
type ApplicationManagedFileRepository interface {
	ListApplicationManagedFiles(uint) ([]model.ApplicationManagedFile, error)
	GetApplicationManagedFile(uint, uint) (*model.ApplicationManagedFile, error)
	AdvanceApplicationManagedFileVersion(uint, uint, uint) (uint, error)
}

// ApplicationDomainReader is the small cross-domain read dependency required
// when an application endpoint is bound to a managed domain or rendered in a
// workspace view.
type ApplicationDomainReader interface {
	GetManagedDomain(uint) (*model.ManagedDomain, error)
	ListManagedDomains(...uint) ([]model.ManagedDomain, error)
	CountApplicationEndpointsByDomain(uint) (int64, error)
}

// ApplicationHandlerRepository composes the exact persistence capabilities
// used by the application HTTP aggregate. It is a handler-local composition,
// not a new generic Store abstraction.
type ApplicationHandlerRepository interface {
	ApplicationManagementRepository
	ReleaseWorkflowRepository
	ApplicationManagedFileRepository
	ApplicationDomainReader
	IntegrationSessionRepository
}

// IntegrationSessionRepository persists short-lived opaque handoff sessions
// used by external application integrations.
type IntegrationSessionRepository interface {
	CreateIntegrationSession(*model.IntegrationSession) error
	ExchangeIntegrationSession(string, string, time.Time, time.Time) (*model.IntegrationSession, error)
	GetActiveIntegrationSession(string, time.Time) (*model.IntegrationSession, error)
}

// Store is the current SQLite implementation. These assertions make any
// persistence drift visible at compile time while consumers depend only on
// the narrow contracts above.
var (
	_ ApplicationQueryRepository       = (*store.Store)(nil)
	_ ApplicationManagementRepository  = (*store.Store)(nil)
	_ ReleaseRepository                = (*store.Store)(nil)
	_ ReleaseWorkflowRepository        = (*store.Store)(nil)
	_ ApplicationManagedFileRepository = (*store.Store)(nil)
	_ ApplicationDomainReader          = (*store.Store)(nil)
	_ ApplicationHandlerRepository     = (*store.Store)(nil)
	_ IntegrationSessionRepository     = (*store.Store)(nil)
)
