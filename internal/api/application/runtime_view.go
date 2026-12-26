package applicationapi

import (
	"context"
	"sort"
	"strings"
	"time"

	networkapi "github.com/cylism/cylism-manager/internal/api/infrastructure/network"
	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/model"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	"github.com/gin-gonic/gin"
)

type workspaceRuntimeSummary = applicationservice.WorkspaceRuntimeSummary

type workspaceApplicationInfo struct {
	apiShared.ApplicationView
	ActiveRelease      *apiShared.ReleaseView  `json:"active_release,omitempty"`
	LatestRelease      *apiShared.ReleaseView  `json:"latest_release,omitempty"`
	Runtime            workspaceRuntimeSummary `json:"runtime"`
	EndpointURL        string                  `json:"endpoint_url,omitempty"`
	EndpointAccessMode string                  `json:"endpoint_access_mode,omitempty"`
	EndpointCount      int                     `json:"endpoint_count"`
}

type workspaceReleaseSummary struct {
	ID              uint      `json:"id"`
	ApplicationID   uint      `json:"application_id"`
	ApplicationName string    `json:"application_name"`
	Sequence        uint      `json:"sequence"`
	Version         string    `json:"version"`
	Image           string    `json:"image"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
}

type applicationDiscoveryInfo struct {
	ID            uint                        `json:"id"`
	ProjectID     uint                        `json:"project_id"`
	EnvironmentID uint                        `json:"environment_id"`
	Name          string                      `json:"name"`
	WorkloadKind  string                      `json:"workload_kind"`
	Capabilities  []string                    `json:"capabilities"`
	Environment   applicationEnvironmentInfo  `json:"environment"`
	Endpoints     []applicationPublicEndpoint `json:"endpoints"`
	Runtime       applicationRuntimeInfo      `json:"runtime"`
}

type applicationEnvironmentInfo struct {
	ID        uint   `json:"id"`
	ClusterID uint   `json:"cluster_id"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type applicationPublicEndpoint struct {
	Domain         string `json:"domain"`
	Path           string `json:"path"`
	ServicePort    int32  `json:"service_port"`
	Protocol       string `json:"protocol"`
	TLSEnabled     bool   `json:"tls_enabled"`
	IngressEnabled bool   `json:"ingress_enabled"`
}

type applicationRuntimeInfo = applicationservice.RuntimeInfo
type applicationReleaseSummary = applicationservice.ReleaseSummary

func (h *ApplicationHandler) DiscoverApplications(c *gin.Context) {
	projectID, err := apiShared.OptionalID(strings.TrimSpace(c.Query("project_id")))
	if err != nil || projectID == 0 {
		apiShared.BadRequest(c, "项目 ID 必填且必须有效")
		return
	}
	if _, err := h.queries.GetProject(projectID); err != nil {
		apiShared.NotFound(c, "项目不存在")
		return
	}
	environmentID, err := apiShared.OptionalID(strings.TrimSpace(c.Query("environment_id")))
	if err != nil {
		apiShared.BadRequest(c, "环境 ID 无效")
		return
	}
	if environmentID != 0 {
		if _, err := h.queries.ResolveEnvironment(projectID, environmentID); err != nil {
			apiShared.ValidationError(c, "环境不属于所选项目")
			return
		}
	}
	capability := strings.TrimSpace(c.Query("capability"))
	if capability != "" {
		normalized, err := model.NormalizeApplicationCapabilities([]string{capability})
		if err != nil {
			apiShared.ValidationError(c, err.Error())
			return
		}
		capability = normalized[0]
	}
	applications, err := h.queries.ListApplications(projectID, environmentID)
	if err != nil {
		apiShared.DBError(c, err.Error())
		return
	}
	if capability != "" {
		filtered := applications[:0]
		for _, app := range applications {
			if applicationHasCapability(app, capability) {
				filtered = append(filtered, app)
			}
		}
		applications = filtered
	}
	releases, err := h.queries.ListReleasesByApplications(applicationIDs(applications))
	if err != nil {
		apiShared.DBError(c, err.Error())
		return
	}
	runtimes := h.runtimeInfos(c.Request.Context(), applications, releases)
	infos := make([]applicationDiscoveryInfo, 0, len(applications))
	for _, app := range applications {
		infos = append(infos, applicationDiscoveryInfoFromModel(app, runtimes[app.ID]))
	}
	apiShared.Success(c, infos)
}

func (h *ApplicationHandler) GetApplicationRuntime(c *gin.Context) {
	applicationID, err := apiShared.ParseID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "应用 ID 无效")
		return
	}
	app, err := h.queries.GetApplication(applicationID)
	if err != nil {
		apiShared.NotFound(c, "应用不存在")
		return
	}
	releases, err := h.queries.ListReleases(applicationID)
	if err != nil {
		apiShared.DBError(c, err.Error())
		return
	}
	runtime := h.runtimeInfos(c.Request.Context(), []model.Application{*app}, map[uint][]model.Release{applicationID: releases})[applicationID]
	apiShared.Success(c, runtime)
}

func applicationIDs(applications []model.Application) []uint {
	ids := make([]uint, 0, len(applications))
	for _, app := range applications {
		ids = append(ids, app.ID)
	}
	return ids
}

func applicationHasCapability(app model.Application, capability string) bool {
	for _, item := range app.Capabilities {
		if item == capability {
			return true
		}
	}
	return false
}

func applicationDiscoveryInfoFromModel(app model.Application, runtime applicationRuntimeInfo) applicationDiscoveryInfo {
	endpoints := make([]applicationPublicEndpoint, 0, len(app.Endpoints))
	for _, endpoint := range app.Endpoints {
		protocol := endpoint.Protocol
		if protocol == "" {
			protocol = applicationservice.ServiceProtocolTCP
		}
		endpoints = append(endpoints, applicationPublicEndpoint{Domain: endpoint.Domain, Path: endpoint.Path, ServicePort: endpoint.ServicePort, Protocol: protocol, TLSEnabled: endpoint.TLSEnabled, IngressEnabled: endpointUsesIngress(endpoint)})
	}
	capabilities := append([]string{}, app.Capabilities...)
	return applicationDiscoveryInfo{
		ID: app.ID, ProjectID: app.ProjectID, EnvironmentID: app.EnvironmentID, Name: app.Name, WorkloadKind: app.WorkloadKind, Capabilities: capabilities,
		Environment: applicationEnvironmentInfo{ID: app.Environment.ID, ClusterID: app.Environment.ClusterID, Name: app.Environment.Name, Namespace: app.Environment.Namespace}, Endpoints: endpoints, Runtime: runtime,
	}
}

func (h *ApplicationHandler) WorkspaceOverview(c *gin.Context) {
	projectID, err := apiShared.OptionalID(strings.TrimSpace(c.Query("project_id")))
	if err != nil || projectID == 0 {
		apiShared.BadRequest(c, "项目 ID 必填且必须有效")
		return
	}
	environmentID, err := apiShared.OptionalID(strings.TrimSpace(c.Query("environment_id")))
	if err != nil || environmentID == 0 {
		apiShared.BadRequest(c, "环境 ID 必填且必须有效")
		return
	}
	project, err := h.queries.GetProject(projectID)
	if err != nil {
		apiShared.NotFound(c, "项目不存在")
		return
	}
	environment, applications, names, ok := h.workspaceScope(c, projectID, environmentID)
	if !ok {
		return
	}
	scoped, err := h.forCluster(c.Request.Context(), environment.ClusterID)
	if err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	if apiShared.PaginationRequested(c) {
		scoped.workspaceApplicationPage(c, environment.Namespace, applications, names)
		return
	}
	domainInfos := make([]networkapi.ManagedDomainInfo, 0)
	if environment.ProjectID == projectID {
		domains, err := h.resources.ListManagedDomains(environmentID)
		if err != nil {
			apiShared.DBError(c, err.Error())
			return
		}
		for index := range domains {
			domainInfos = append(domainInfos, networkapi.ManagedDomainInfoFor(c.Request.Context(), &domains[index], scoped.kubernetes, h.resources))
		}
	}
	type workspaceRelease struct {
		apiShared.ReleaseView
		ApplicationName string `json:"application_name"`
	}
	failedReleases := make([]workspaceRelease, 0)
	recentReleases := make([]workspaceRelease, 0)
	releaseSummaries := make([]workspaceReleaseSummary, 0)
	includeReleaseHistory := c.Query("releases") != "false"
	applicationIDs := make([]uint, 0, len(applications))
	for _, app := range applications {
		applicationIDs = append(applicationIDs, app.ID)
	}
	allReleases, releaseErr := h.queries.ListReleasesByApplications(applicationIDs)
	if releaseErr == nil {
		for _, app := range applications {
			releases := allReleases[app.ID]
			for _, release := range releases {
				item := workspaceRelease{ReleaseView: *apiShared.ReleaseDTO(&release), ApplicationName: app.Name}
				recentReleases = append(recentReleases, item)
				if includeReleaseHistory {
					releaseSummaries = append(releaseSummaries, workspaceReleaseSummary{ID: release.ID, ApplicationID: app.ID, ApplicationName: app.Name, Sequence: release.Sequence, Version: release.Version, Image: release.Image, Status: release.Status, CreatedAt: release.CreatedAt})
				}
				if release.Status == model.ReleaseStatusFailed {
					failedReleases = append(failedReleases, item)
				}
			}
		}
	}
	sort.Slice(recentReleases, func(i, j int) bool { return recentReleases[i].CreatedAt.After(recentReleases[j].CreatedAt) })
	sort.Slice(releaseSummaries, func(i, j int) bool { return releaseSummaries[i].CreatedAt.After(releaseSummaries[j].CreatedAt) })
	if len(recentReleases) > 8 {
		recentReleases = recentReleases[:8]
	}
	workspaceApplications := scoped.workspaceApplicationInfos(c.Request.Context(), environment.Namespace, applications, allReleases)
	apiShared.Success(c, gin.H{"project": apiShared.ProjectDTO(project), "environment": apiShared.EnvironmentDTO(environment), "applications": workspaceApplications, "domains": domainInfos, "failed_releases": failedReleases, "recent_releases": recentReleases, "releases": releaseSummaries})
}

func (h *ApplicationHandler) workspaceApplicationInfos(ctx context.Context, namespace string, applications []model.Application, allReleases map[uint][]model.Release) []workspaceApplicationInfo {
	podStates, runtimeAvailable := h.queries.WorkspacePodStates(ctx, h.kubernetes, namespace)
	infos := make([]workspaceApplicationInfo, 0, len(applications))
	for _, app := range applications {
		var latest, active, observed *model.Release
		for index := range allReleases[app.ID] {
			release := &allReleases[app.ID][index]
			if latest == nil {
				latest = release
			}
			if active == nil && release.Status == model.ReleaseStatusSucceeded {
				active = release
			}
			if runtimeAvailable && podStates[applicationservice.WorkspacePodKey(app.Name, release.Sequence)].TotalPods > 0 && (observed == nil || release.Sequence > observed.Sequence) {
				observed = release
			}
		}
		runtime := workspaceRuntimeSummary{Status: "not_released"}
		if observed != nil {
			active = observed
			runtime = podStates[applicationservice.WorkspacePodKey(app.Name, observed.Sequence)]
		}
		if latest != nil {
			switch {
			case !runtimeAvailable:
				runtime.Status = "unknown"
			case releaseInProgress(latest.Status):
				runtime.Status = "deploying"
			case observed == nil:
				runtime.Status = "unavailable"
			}
		}
		if app.UninstalledAt != nil {
			runtime = workspaceRuntimeSummary{Status: model.RuntimeStatusUninstalled}
		}
		infos = append(infos, workspaceApplicationInfo{ApplicationView: *apiShared.ApplicationDTO(&app), ActiveRelease: apiShared.ReleaseDTO(active), LatestRelease: apiShared.ReleaseDTO(latest), Runtime: runtime, EndpointURL: applicationEndpointURL(app), EndpointAccessMode: applicationEndpointAccessMode(app), EndpointCount: len(app.Endpoints)})
	}
	return infos
}

func releaseInProgress(status string) bool {
	switch status {
	case model.ReleaseStatusDraft, model.ReleaseStatusValidating, model.ReleaseStatusMigrating, model.ReleaseStatusApplying, model.ReleaseStatusWaitingReady, model.ReleaseStatusVerifying, model.ReleaseStatusRollingBack:
		return true
	default:
		return false
	}
}

func applicationEndpointURL(app model.Application) string {
	for _, endpoint := range app.Endpoints {
		if !endpointUsesIngress(endpoint) || strings.TrimSpace(endpoint.Domain) == "" || endpoint.AccessMode == model.ApplicationEndpointAccessProtectedConsole {
			continue
		}
		scheme := "http"
		if endpoint.TLSEnabled {
			scheme = "https"
		}
		return scheme + "://" + endpoint.Domain + strings.TrimSpace(endpoint.Path)
	}
	return ""
}

func applicationEndpointAccessMode(app model.Application) string {
	protected := false
	for _, endpoint := range app.Endpoints {
		if !endpointUsesIngress(endpoint) {
			continue
		}
		if endpoint.AccessMode != model.ApplicationEndpointAccessProtectedConsole {
			return model.ApplicationEndpointAccessPublic
		}
		protected = true
	}
	if protected {
		return model.ApplicationEndpointAccessProtectedConsole
	}
	return ""
}
