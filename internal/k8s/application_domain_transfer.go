package k8s

import (
	"context"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PrepareDomainTransferCertificate issues the certificate in the destination
// namespace while cert-manager can still serve the old ingress independently.
func (c *Client) PrepareDomainTransferCertificate(ctx context.Context, request CreateCertificateRequest) (bool, error) {
	cert, err := c.GetCertificateContext(ctx, request.Namespace, request.Name)
	if apierrors.IsNotFound(err) {
		if _, err := c.Clientset.CoreV1().Secrets(request.Namespace).Get(ctx, request.SecretName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			if err != nil {
				return false, err
			}
			return false, fmt.Errorf("目标命名空间已存在同名 TLS Secret，请先核对其归属")
		}
		issuers, err := c.ListIssuersContext(ctx)
		if err != nil {
			return false, err
		}
		if !slices.ContainsFunc(issuers, func(issuer IssuerInfo) bool {
			return issuer.Name == request.IssuerRef && issuer.Kind == "ClusterIssuer" && issuer.Ready && issuer.Mode == "acme_dns01"
		}) {
			return false, fmt.Errorf("迁移需要已就绪的 DNS-01 ClusterIssuer，以便提前签发证书")
		}
		cert, err = c.CreateCertificateContext(ctx, request)
		if apierrors.IsAlreadyExists(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}

	if len(cert.Domains) != 1 || cert.Domains[0] != request.Domains[0] || cert.Issuer != request.IssuerRef ||
		cert.IssuerKind != request.IssuerKind || cert.SecretName != request.SecretName {
		return false, fmt.Errorf("目标命名空间存在同名但配置不同的证书")
	}
	if cert.Status == "Failed" {
		return false, fmt.Errorf("目标证书签发失败: %s", cert.Reason)
	}
	if cert.Status != "Ready" {
		return false, nil
	}
	secret, err := c.Clientset.CoreV1().Secrets(request.Namespace).Get(ctx, request.SecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return namespaceMoveTLSSecretReady(secret), nil
}

func (c *Client) CheckDomainTransferService(ctx context.Context, namespace, name string, ports []int32) error {
	service, err := c.Clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("读取目标 Service: %w", err)
	}
	if ensureApplicationManaged(service.Labels) != nil || service.Spec.Type == corev1.ServiceTypeExternalName || len(service.Spec.Selector) == 0 {
		return fmt.Errorf("目标 Service 未由应用管理或没有 Pod 选择器")
	}
	for _, port := range ports {
		if !slices.ContainsFunc(service.Spec.Ports, func(item corev1.ServicePort) bool {
			return item.Port == port && item.Protocol == corev1.ProtocolTCP
		}) {
			return fmt.Errorf("目标 Service 缺少 TCP 端口 %d", port)
		}
	}
	endpoints, err := c.GetServiceEndpointsContext(ctx, namespace, name)
	if err != nil {
		return fmt.Errorf("读取目标 Service Endpoint: %w", err)
	}
	for _, slice := range endpoints {
		if slices.ContainsFunc(slice.Endpoints, func(point EndpointPoint) bool { return point.Ready }) {
			return nil
		}
	}
	return fmt.Errorf("目标 Service 没有就绪的后端，请先确认应用运行状态")
}

func (c *Client) CheckDomainTransferIngresses(ctx context.Context, hostname, sourceNamespace, sourceName, targetNamespace, targetName string) error {
	ingresses, err := c.Clientset.NetworkingV1().Ingresses("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("检查集群 Ingress: %w", err)
	}
	for _, ingress := range ingresses.Items {
		isSource := ingress.Namespace == sourceNamespace && ingress.Name == sourceName
		isTarget := ingress.Namespace == targetNamespace && ingress.Name == targetName
		if isSource || isTarget {
			if ensureApplicationManaged(ingress.Labels) != nil || ingress.Labels["app.kubernetes.io/name"] != ingress.Name ||
				ingress.Annotations[applicationCutoverAnnotation] != "" || ingress.DeletionTimestamp != nil {
				return fmt.Errorf("Ingress %s/%s 不可由当前应用接管", ingress.Namespace, ingress.Name)
			}
			continue
		}
		if slices.ContainsFunc(ingress.Spec.Rules, func(rule networkingv1.IngressRule) bool {
			return strings.EqualFold(rule.Host, hostname)
		}) {
			return fmt.Errorf("域名仍由其他 Ingress %s/%s 使用", ingress.Namespace, ingress.Name)
		}
	}
	return nil
}
