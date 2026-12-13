package k8s

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const domainTransferCertificateOwner = "cylism.io/managed-domain-id"

// PrepareDomainTransferCertificate issues the certificate in the destination
// namespace while cert-manager can still serve the old ingress independently.
// A nil result means the certificate or its TLS Secret is still pending.
func (c *Client) PrepareDomainTransferCertificate(ctx context.Context, domainID uint, request CreateCertificateRequest) (*CertInfo, error) {
	client, err := c.dynamicClient()
	if err != nil {
		return nil, err
	}
	certificates := client.Resource(certGVR).Namespace(request.Namespace)
	existing, err := certificates.List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("读取目标命名空间的证书: %w", err)
	}
	byName := make(map[string]*unstructured.Unstructured, len(existing.Items))
	secretReferences := make(map[string]int, len(existing.Items))
	for i := range existing.Items {
		item := &existing.Items[i]
		byName[item.GetName()] = item
		secret, _, _ := unstructured.NestedString(item.Object, "spec", "secretName")
		secretReferences[secret]++
	}

	type certificateNames struct{ certificate, secret string }
	owner := strconv.FormatUint(uint64(domainID), 10)
	defaultName := "cylism-domain-" + owner
	alternateName := defaultName + "-transfer"
	candidates := []certificateNames{{request.Name, request.SecretName}}
	if strings.HasPrefix(request.Name, alternateName) {
		// A reverse transfer can reuse the original certificate in the source namespace.
		candidates = append([]certificateNames{{defaultName, defaultName + "-tls"}}, candidates...)
	}
	for i := 1; i <= 8; i++ {
		name := alternateName
		if i > 1 {
			name += "-" + strconv.Itoa(i)
		}
		names := certificateNames{name, name + "-tls"}
		if !slices.Contains(candidates, names) {
			candidates = append(candidates, names)
		}
	}

	secrets := c.Clientset.CoreV1().Secrets(request.Namespace)
	var available certificateNames
	for _, names := range candidates {
		if item := byName[names.certificate]; item != nil {
			cert := certToInfo(item)
			registeredOwner := item.GetAnnotations()[domainTransferCertificateOwner]
			if !slices.Equal(cert.Domains, request.Domains) || cert.Issuer != request.IssuerRef ||
				cert.IssuerKind != request.IssuerKind || cert.SecretName != names.secret || secretReferences[names.secret] != 1 ||
				item.GetDeletionTimestamp() != nil || (registeredOwner != "" && registeredOwner != owner) ||
				(strings.HasPrefix(names.certificate, alternateName) && registeredOwner != owner) {
				continue
			}
			if cert.Status == "Failed" {
				return nil, fmt.Errorf("目标证书 %s 签发失败: %s", cert.Name, cert.Reason)
			}
			if cert.Status != "Ready" {
				return nil, nil
			}
			secret, err := secrets.Get(ctx, names.secret, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			if secret.DeletionTimestamp == nil && namespaceMoveTLSSecretReady(secret) {
				return &cert, nil
			}
			return nil, nil
		}
		if available.certificate != "" || secretReferences[names.secret] != 0 {
			continue
		}
		_, err := secrets.Get(ctx, names.secret, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			available = names
			continue
		}
		if err != nil {
			return nil, err
		}
	}
	if available.certificate == "" {
		return nil, fmt.Errorf("目标命名空间没有可用的证书和 TLS Secret 名称")
	}
	issuers, err := c.ListIssuersContext(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(issuers, func(issuer IssuerInfo) bool {
		return issuer.Name == request.IssuerRef && issuer.Kind == "ClusterIssuer" && issuer.Ready && issuer.Mode == "acme_dns01"
	}) {
		return nil, fmt.Errorf("迁移需要已就绪的 DNS-01 ClusterIssuer，以便提前签发证书")
	}
	request.Name, request.SecretName = available.certificate, available.secret
	object := certificateObject(request)
	object.SetAnnotations(map[string]string{domainTransferCertificateOwner: owner})
	if _, err := certificates.Create(ctx, object, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return nil, err
	}
	return nil, nil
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
