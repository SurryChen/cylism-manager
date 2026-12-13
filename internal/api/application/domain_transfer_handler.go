package applicationapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	networkservice "github.com/cylism/cylism-manager/internal/service/network"
	"github.com/gin-gonic/gin"
)

type domainTransferKubernetes interface {
	PrepareDomainTransferCertificate(context.Context, uint, k8s.CreateCertificateRequest) (*k8s.CertInfo, error)
	CheckDomainTransferService(context.Context, string, string, []int32) error
	CheckDomainTransferIngresses(context.Context, string, string, string, string, string) error
}

type domainTransferRequest struct {
	DomainID            uint `json:"domain_id" binding:"required"`
	SourceEnvironmentID uint `json:"source_environment_id" binding:"required"`
}

// TransferManagedDomain can be called again while the destination certificate
// is issuing. Only the final call changes routing and the domain record.
func (h *ApplicationHandler) TransferManagedDomain(c *gin.Context) {
	targetID, err := apiShared.ParsePositiveID(c.Param("id"))
	if err != nil {
		apiShared.BadRequest(c, "应用 ID 无效")
		return
	}
	var req domainTransferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		apiShared.BadRequest(c, "请选择受管域名和来源环境")
		return
	}
	provider, ok := h.kubernetes.(interface {
		domainTransfer() domainTransferKubernetes
	})
	if !ok {
		apiShared.K8sUnavailable(c)
		return
	}
	unlockDomain, ok := networkservice.TryLockManagedDomain(req.DomainID)
	if !ok {
		apiShared.Conflict(c, "域名已有操作正在执行")
		return
	}
	defer unlockDomain()
	target, err := h.queries.GetApplication(targetID)
	if err != nil {
		apiShared.NotFound(c, "目标应用不存在")
		return
	}
	domain, err := h.resources.GetManagedDomain(req.DomainID)
	if err != nil {
		apiShared.NotFound(c, "受管域名不存在")
		return
	}
	previous, err := h.applications.ListManagedDomainEndpoints(domain.ID)
	if err != nil {
		apiShared.DBError(c, "读取域名绑定失败")
		return
	}
	if domain.EnvironmentID == target.EnvironmentID && len(previous) > 0 &&
		!slices.ContainsFunc(previous, func(endpoint model.ApplicationEndpoint) bool { return endpoint.ApplicationID != targetID }) {
		apiShared.Success(c, gin.H{"status": "completed"})
		return
	}
	if domain.EnvironmentID != req.SourceEnvironmentID {
		apiShared.Conflict(c, "域名归属已变更，请刷新后重试")
		return
	}
	environment, err := h.queries.GetEnvironment(target.Environment.ProjectID, req.SourceEnvironmentID)
	if err != nil || environment.ClusterID == 0 || environment.ClusterID != target.Environment.ClusterID ||
		environment.Namespace != domain.Namespace || domain.Namespace == target.Environment.Namespace ||
		target.IngressNamespace != "" || target.EndpointEnvironmentID() != target.EnvironmentID {
		apiShared.ValidationError(c, "仅支持在同项目、同集群的不同命名空间之间迁移域名，目标应用需使用本环境的入口")
		return
	}
	if !domain.Enabled || domain.CertificateOwnership == "imported" || domain.CertificateName == "" || domain.TLSSecretName == "" ||
		(domain.AdoptionStatus != "" && domain.AdoptionStatus != "active") {
		apiShared.ValidationError(c, "域名需已启用、由 Manager 签发证书且当前解析已生效")
		return
	}

	unlockTarget, ok := h.acquireApplicationRuntimeMutation(c, target.ID)
	if !ok {
		return
	}
	defer unlockTarget()
	var source *model.Application
	if len(previous) > 0 {
		source, err = h.queries.GetApplication(previous[0].ApplicationID)
		if err != nil || source.EnvironmentID != environment.ID || source.Environment.Namespace != domain.Namespace ||
			source.IngressNamespace != "" || source.EndpointEnvironmentID() != source.EnvironmentID ||
			slices.ContainsFunc(previous, func(endpoint model.ApplicationEndpoint) bool {
				return endpoint.ApplicationID != source.ID || !endpointUsesIngress(endpoint)
			}) {
			apiShared.ValidationError(c, "仅支持迁移同一来源应用的 HTTP 入口")
			return
		}
		unlockSource, ok := h.acquireApplicationRuntimeMutation(c, source.ID)
		if !ok {
			return
		}
		defer unlockSource()
	}

	service, err := h.applicationServiceSpec(target)
	if err != nil {
		apiShared.ValidationError(c, "读取目标应用 Service 配置失败")
		return
	}
	next, fallbackPort, err := domainTransferEndpoints(*domain, target.ID, previous, service)
	if err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	ctx := c.Request.Context()
	kube := provider.domainTransfer()
	ports := make([]int32, 0, len(next))
	for _, endpoint := range next {
		ports = append(ports, endpoint.ServicePort)
	}
	if err := kube.CheckDomainTransferService(ctx, target.Environment.Namespace, target.Name, ports); err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	certificate, err := kube.PrepareDomainTransferCertificate(ctx, domain.ID, k8s.CreateCertificateRequest{
		Name: domain.CertificateName, Namespace: target.Environment.Namespace, Domains: []string{domain.Hostname},
		SecretName: domain.TLSSecretName, IssuerRef: domain.IssuerRef, IssuerKind: "ClusterIssuer",
	})
	if err != nil {
		apiShared.ValidationError(c, fmt.Sprintf("准备目标证书: %v", err))
		return
	}
	if certificate == nil {
		apiShared.Success(c, gin.H{"status": "waiting_certificate"})
		return
	}
	transferred := *domain
	transferred.CertificateName, transferred.TLSSecretName = certificate.Name, certificate.SecretName
	for i := range next {
		if next[i].TLSEnabled {
			next[i].TLSSecretName = certificate.SecretName
		}
	}

	unlockIngress := applicationservice.LockEndpointReconciliation()
	defer unlockIngress()
	sourceName := ""
	if source != nil {
		sourceName = source.Name
	}
	if err := kube.CheckDomainTransferIngresses(ctx, domain.Hostname, domain.Namespace, sourceName, target.Environment.Namespace, target.Name); err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	fresh, err := h.applications.ListManagedDomainEndpoints(domain.ID)
	if err != nil || !slices.Equal(fresh, previous) {
		apiShared.Conflict(c, "域名绑定已变更，请刷新后重试")
		return
	}
	if err := h.cutoverManagedDomain(ctx, transferred, source, target, previous, next, fallbackPort); err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	apiShared.Success(c, gin.H{"status": "completed"})
}

func domainTransferEndpoints(domain model.ManagedDomain, targetID uint, previous []model.ApplicationEndpoint, service applicationservice.ServiceSpec) ([]model.ApplicationEndpoint, int32, error) {
	primary, ok := service.PrimaryTCPPort()
	if !ok {
		return nil, 0, fmt.Errorf("目标应用没有可用于 Ingress 的 TCP Service 端口")
	}
	next := slices.Clone(previous)
	if len(next) == 0 {
		next = []model.ApplicationEndpoint{{
			DomainID: domain.ID, Domain: domain.Hostname, Path: "/", TLSEnabled: true, IssuerRef: domain.IssuerRef,
			Exposure: applicationservice.ExposurePublic, IngressMode: "ingress", IngressEnabled: true,
			AccessMode: model.ApplicationEndpointAccessPublic,
		}}
	}
	for i := range next {
		entry := &next[i]
		port, err := applicationservice.ResolveEndpointServicePort(service, entry.ServicePort, entry.Protocol, true)
		if err != nil {
			return nil, 0, fmt.Errorf("目标应用无法使用原入口 %s 的端口: %w", entry.Path, err)
		}
		entry.ApplicationID, entry.ServicePort, entry.Protocol = targetID, port.Port, port.Protocol
	}
	return next, primary.Port, nil
}

func (h *ApplicationHandler) cutoverManagedDomain(ctx context.Context, domain model.ManagedDomain, source, target *model.Application, previous, next []model.ApplicationEndpoint, port int32) error {
	targetBefore, err := h.applications.ListApplicationEndpoints(target.ID)
	if err != nil {
		return fmt.Errorf("读取目标应用入口: %w", err)
	}
	if slices.ContainsFunc(targetBefore, func(endpoint model.ApplicationEndpoint) bool {
		return strings.EqualFold(endpoint.Domain, domain.Hostname)
	}) {
		return fmt.Errorf("目标应用已有同名入口，请先核对原绑定")
	}
	var sourceBefore []model.ApplicationEndpoint
	if source != nil {
		sourceBefore, err = h.applications.ListApplicationEndpoints(source.ID)
		if err != nil {
			return fmt.Errorf("读取来源应用入口: %w", err)
		}
		if slices.ContainsFunc(sourceBefore, func(endpoint model.ApplicationEndpoint) bool {
			return endpoint.DomainID != domain.ID && strings.EqualFold(endpoint.Domain, domain.Hostname)
		}) {
			return fmt.Errorf("来源应用存在未关联此受管域名的同名入口，请先核对原绑定")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Once the source changes, a browser disconnect must not stop the target
	// write or its compensation. Both still have a bounded Kubernetes timeout.
	cutoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	attemptedTarget := false
	restore := func(cause error) error {
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		var restoreErr error
		if attemptedTarget {
			restoreErr = h.kubernetes.SyncApplicationEndpoints(restoreCtx, applicationContextFor(target), targetBefore, port)
		}
		if source != nil {
			restoreErr = errors.Join(restoreErr, h.kubernetes.SyncApplicationEndpoints(restoreCtx, applicationContextFor(source), sourceBefore, previous[0].ServicePort))
		}
		if restoreErr != nil {
			return fmt.Errorf("%v；自动恢复入口失败: %w", cause, restoreErr)
		}
		return fmt.Errorf("%w；已恢复原入口配置", cause)
	}
	if source != nil {
		remaining := slices.DeleteFunc(slices.Clone(sourceBefore), func(endpoint model.ApplicationEndpoint) bool { return endpoint.DomainID == domain.ID })
		if err := h.kubernetes.SyncApplicationEndpoints(cutoverCtx, applicationContextFor(source), remaining, previous[0].ServicePort); err != nil {
			return restore(fmt.Errorf("解绑来源 Ingress: %w", err))
		}
	}
	attemptedTarget = true
	if err := h.kubernetes.SyncApplicationEndpoints(cutoverCtx, applicationContextFor(target), append(slices.Clone(targetBefore), next...), port); err != nil {
		return restore(fmt.Errorf("绑定目标 Ingress: %w", err))
	}
	if err := h.applications.CommitManagedDomainTransfer(domain, *target, previous, next); err != nil {
		return restore(fmt.Errorf("保存域名迁移结果: %w", err))
	}
	return nil
}
