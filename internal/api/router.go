package api

import (
	"context"
	agentapi "github.com/cylism/cylism-manager/internal/api/agent"
	applicationapi "github.com/cylism/cylism-manager/internal/api/application"
	authapi "github.com/cylism/cylism-manager/internal/api/auth"
	cloudapi "github.com/cylism/cylism-manager/internal/api/cloud"
	deliveryapi "github.com/cylism/cylism-manager/internal/api/delivery"
	clusterapi "github.com/cylism/cylism-manager/internal/api/infrastructure/cluster"
	kubernetesapi "github.com/cylism/cylism-manager/internal/api/infrastructure/kubernetes"
	networkapi "github.com/cylism/cylism-manager/internal/api/infrastructure/network"
	storageapi "github.com/cylism/cylism-manager/internal/api/infrastructure/storage"
	productapi "github.com/cylism/cylism-manager/internal/api/product"
	runtimeapi "github.com/cylism/cylism-manager/internal/api/runtime"
	systemapi "github.com/cylism/cylism-manager/internal/api/system"
	"github.com/cylism/cylism-manager/internal/integration/aitools"
	auditservice "github.com/cylism/cylism-manager/internal/service/audit"
	"github.com/gin-gonic/gin"
)

// RouteDependencies is the fully composed HTTP dependency graph. The API
// package only binds these already-created handlers; construction belongs to
// internal/bootstrap.
type RouteDependencies struct {
	Product        *productapi.Handler
	Auth           AuthDependencies
	Application    ApplicationDependencies
	RuntimeAgent   RuntimeAgentDependencies
	Delivery       DeliveryDependencies
	Infrastructure InfrastructureDependencies
	System         SystemDependencies
}

type AuthDependencies struct {
	Config          *authapi.AuthConfig
	Audit           gin.HandlerFunc
	AuditRepository auditservice.Repository
	Handler         *authapi.AuthHandler
}

type ApplicationDependencies struct {
	Handler *applicationapi.ApplicationHandler
	AITools *aitools.Service
}

type RuntimeAgentDependencies struct {
	Artifact   *agentapi.AgentArtifactHandler
	Agent      *agentapi.AgentHandler
	Runtime    *runtimeapi.RuntimeHandler
	AgentOp    *agentapi.AgentOperationHandler
	Components *systemapi.SystemComponentHandler
	Network    *networkapi.NetworkHandler
}

type DeliveryDependencies struct {
	Platform    *deliveryapi.PlatformHandler
	Image       *deliveryapi.ImageRegistryHandler
	NodeMirrors *deliveryapi.NodeRegistryMirrorHandler
	Managed     *deliveryapi.ManagedOCIRegistryHandler
	Proxy       *deliveryapi.RegistryProxyHandler
	ProxyRelay  *deliveryapi.RegistryProxyRelayHandler
	Chart       *deliveryapi.ChartRepositoryHandler
	Cloud       *cloudapi.Handler
	Database    *cloudapi.DatabaseHandler
}

type InfrastructureDependencies struct {
	Network      *networkapi.NetworkHandler
	Catalog      *clusterapi.CatalogHandler
	AccessCert   *clusterapi.AccessCertificateHandler
	Deployment   *clusterapi.DeploymentHandler
	CrossService *clusterapi.CrossServiceHandler
	Server       *clusterapi.ServerHandler
	Terminal     *clusterapi.ServerTerminalHandler
	Site         *networkapi.SiteHandler
	Operation    *systemapi.OperationHandler
	Domain       *networkapi.DomainHandler
	Node         *clusterapi.NodeHandler
	NodeJoin     *clusterapi.NodeJoinProgressHandler
	Ingress      *networkapi.IngressHandler
	Certificate  *networkapi.CertHandler
	K8s          *kubernetesapi.K8sHandler
	Platform     *kubernetesapi.ClusterPlatformHandler
	Storage      *storageapi.StorageHandler
	CRD          *kubernetesapi.CRDHandler
	AuditLog     *systemapi.AuditHandler
	DBAdmin      *systemapi.DBAdminHandler
}

type SystemDependencies struct {
	Dashboard            *systemapi.DashboardHandler
	Monitoring           *systemapi.MonitoringHandler
	Alerting             *systemapi.AlertingHandler
	Logging              *systemapi.LoggingHandler
	ClusterObservability func(context.Context, uint) (*systemapi.MonitoringHandler, *systemapi.LoggingHandler, *systemapi.AlertingHandler, error)
}

// RegisterRoutes binds all HTTP/WebSocket routes using the fully composed
// dependency graph. No services, adapters, or handlers are constructed here.
func RegisterRoutes(r *gin.Engine, deps RouteDependencies) {
	registerPublicRoutes(r, deps.RuntimeAgent.Artifact, deps.RuntimeAgent.Agent)
	registerAuthRoutes(r, deps.Auth.Handler, deps.Auth.Config)
	if deps.Application.AITools != nil {
		r.POST(aitools.InvokePath, deps.Application.Handler.AIToolHandler(deps.Application.AITools))
	}
	if deps.Product != nil {
		r.GET(productapi.GitHubManifestCallbackPath, deps.Product.GitHubManifestCallback)
		r.GET(productapi.GitHubInstallationReturnPath, productapi.GitHubInstallationReturn)
	}

	apiGroup := r.Group("/api")
	if deps.Auth.Config != nil {
		apiGroup.Use(authapi.JWTAuthMiddleware(deps.Auth.Config.JWTSecret))
	}
	if deps.Auth.Audit != nil {
		apiGroup.Use(deps.Auth.Audit)
	}
	if deps.Application.AITools != nil {
		registerAIToolSettingsRoutes(apiGroup, deps.Application.AITools)
	}
	registerProductRoutes(apiGroup, deps.Product)
	registerRuntimeRoutes(apiGroup, deps.RuntimeAgent.Runtime, deps.RuntimeAgent.AgentOp, deps.RuntimeAgent.Components, deps.RuntimeAgent.Network)
	registerDashboardRoutes(apiGroup, deps.System.Dashboard)
	registerDeliveryRoutes(r, apiGroup, deliveryRouteHandlers{
		image: deps.Delivery.Image, nodeMirrors: deps.Delivery.NodeMirrors, managed: deps.Delivery.Managed,
		proxy: deps.Delivery.Proxy, proxyRelay: deps.Delivery.ProxyRelay, chart: deps.Delivery.Chart, cloud: deps.Delivery.Cloud, database: deps.Delivery.Database, platform: deps.Delivery.Platform,
	})
	registerMonitoringRoutes(apiGroup, deps.System.Monitoring)
	registerLoggingRoutes(apiGroup, deps.System.Logging)
	registerAlertingRoutes(r, apiGroup, deps.System.Alerting)
	if deps.System.ClusterObservability != nil {
		apiGroup.GET("/clusters/:id/monitoring/alerts/history", deps.System.Alerting.History)
		registerAlertSuppressionRoutes(apiGroup.Group("/clusters/:id/monitoring/alerts"), deps.System.Alerting)
		registerClusterObservabilityRoutes(r, apiGroup, deps.System.ClusterObservability)
	}
	if deps.Auth.Config != nil {
		registerApplicationRoutes(r, apiGroup, deps.Application.Handler, deps.Auth.Config.JWTSecret, deps.Auth.Audit, deps.Auth.AuditRepository)
	} else {
		registerApplicationRoutes(r, apiGroup, deps.Application.Handler, nil, deps.Auth.Audit, deps.Auth.AuditRepository)
	}
	infra := deps.Infrastructure
	registerInfrastructureRoutes(apiGroup, infra.Catalog, infra.AccessCert, infra.Deployment, infra.CrossService, infra.Server, infra.Terminal, infra.Site,
		infra.Operation, infra.Domain, infra.Node, infra.NodeJoin, infra.Ingress, infra.Certificate,
		infra.K8s, infra.Platform, infra.Storage, infra.Network, infra.CRD, infra.AuditLog, infra.DBAdmin)
}
