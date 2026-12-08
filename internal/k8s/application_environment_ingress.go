package k8s

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	environmentCopyPriorityAnnotation = "traefik.ingress.kubernetes.io/router.priority"
	environmentCopyRoutedAtAnnotation = "cylism.io/environment-cutover-routed-at"
	environmentCopyStandbyPriority    = "1"
)

type EnvironmentCopyRouteStatus struct {
	Prepared bool
	Legacy   bool
}

func environmentCopyActivePriority(original *networkingv1.Ingress) (string, error) {
	raw := original.Annotations[environmentCopyPriorityAnnotation]
	if raw == "" || raw == "0" {
		// With an implicit Traefik priority the generated Host/Path rule length
		// determines precedence. Use an explicit value above every cloned rule.
		priority := 2
		for _, rule := range original.Spec.Rules {
			for _, path := range rule.HTTP.Paths {
				priority = max(priority, len(rule.Host)+len(path.Path)+64)
			}
		}
		return strconv.Itoa(priority), nil
	}
	priority, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || priority <= 1 || priority >= 2147482647 {
		return "", fmt.Errorf("源 Ingress 的优先级无法安全配置备用入口")
	}
	return strconv.FormatInt(priority+1, 10), nil
}

func (c *Client) environmentCopyTargetIngress(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string) (*networkingv1.Ingress, error) {
	target, err := c.Clientset.NetworkingV1().Ingresses(move.TargetNamespace).Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	original, err := environmentCopyIngress(plan)
	if err != nil || original == nil {
		return nil, fmt.Errorf("无法读取原入口配置")
	}
	if err := validateEnvironmentCopyTargetIngress(original, target, move, marker); err != nil {
		return nil, err
	}
	return target, nil
}

func environmentCopyDesiredIngress(original *networkingv1.Ingress, move ApplicationNamespaceMove, marker string) *networkingv1.Ingress {
	desired := original.DeepCopy()
	desired.ObjectMeta = moveMetadata(desired.ObjectMeta, move.TargetNamespace, marker,
		fmt.Sprintf("project-%d", move.TargetProjectID), EnvironmentLabelValue(move.TargetEnvironmentID))
	desired.Annotations[environmentCopyPriorityAnnotation] = environmentCopyStandbyPriority
	delete(desired.Annotations, environmentCopyRoutedAtAnnotation)
	return desired
}

func validateEnvironmentCopyTargetIngress(original, target *networkingv1.Ingress, move ApplicationNamespaceMove, marker string) error {
	desired := environmentCopyDesiredIngress(original, move, marker)
	priority := target.Annotations[environmentCopyPriorityAnnotation]
	routedAt := target.Annotations[environmentCopyRoutedAtAnnotation]
	active, err := environmentCopyActivePriority(original)
	_, timeErr := time.Parse(time.RFC3339Nano, routedAt)
	if err != nil || marker == "" || target.DeletionTimestamp != nil || len(target.OwnerReferences) != 0 ||
		len(target.Finalizers) != 0 || target.Annotations[applicationMoveAnnotation] != marker ||
		!maps.Equal(target.Labels, desired.Labels) ||
		(target.Spec.IngressClassName != nil && *target.Spec.IngressClassName != "traefik") ||
		!sameNamespaceMoveTargetIngressSpec(target.Spec, desired.Spec) ||
		!((priority == environmentCopyStandbyPriority && routedAt == "") || (priority == active && timeErr == nil)) {
		return fmt.Errorf("目标 Ingress 已变更或同名占用")
	}
	actual := maps.Clone(target.Annotations)
	delete(actual, environmentCopyRoutedAtAnnotation)
	actual[environmentCopyPriorityAnnotation] = environmentCopyStandbyPriority
	if !sameNamespaceMoveIngressAnnotations(actual, desired.Annotations) {
		return fmt.Errorf("目标 Ingress 注解自准备后已变更")
	}
	return nil
}

func (c *Client) environmentCopySourceIngress(ctx context.Context, move ApplicationNamespaceMove, original *networkingv1.Ingress) (*networkingv1.Ingress, error) {
	current, err := c.Clientset.NetworkingV1().Ingresses(move.SourceNamespace).Get(ctx, original.Name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if current.UID != original.UID || current.DeletionTimestamp != nil || len(current.Finalizers) != 0 ||
		len(current.OwnerReferences) != 0 || !maps.Equal(current.Labels, original.Labels) {
		return nil, fmt.Errorf("源 Ingress 自预检后已变更")
	}
	return current, nil
}

func validateEnvironmentCopySourceIngress(original, current *networkingv1.Ingress) error {
	if !equality.Semantic.DeepEqual(current.Spec, original.Spec) ||
		!sameNamespaceMoveIngressAnnotations(current.Annotations, original.Annotations) {
		return fmt.Errorf("源 Ingress 配置自预检后已变更")
	}
	return nil
}

func (c *Client) environmentCopyPriorityGateway(ctx context.Context) (*appsv1.Deployment, error) {
	gateway, err := c.Clientset.AppsV1().Deployments("kube-system").Get(ctx, "traefik", metav1.GetOptions{})
	if err != nil || !traefikRolloutReady(gateway) {
		return nil, fmt.Errorf("Traefik 正在更新或尚未全部就绪")
	}
	if _, err := traefikIngressArguments(gateway); err != nil {
		return nil, err
	}
	return gateway, nil
}

func (c *Client) checkEnvironmentCopyRouteConflicts(ctx context.Context, move ApplicationNamespaceMove, original, target *networkingv1.Ingress) error {
	type route struct {
		host, path string
		exact      bool
	}
	var routes []route
	for _, rule := range original.Spec.Rules {
		if rule.Host == "" || strings.Contains(rule.Host, "*") || rule.HTTP == nil {
			return fmt.Errorf("切流需要指定明确的 Ingress 域名和路径")
		}
		for _, path := range rule.HTTP.Paths {
			if !strings.HasPrefix(path.Path, "/") || path.PathType == nil || (*path.PathType != networkingv1.PathTypePrefix && *path.PathType != networkingv1.PathTypeExact) ||
				path.Backend.Service == nil || path.Backend.Service.Port.Number == 0 {
				return fmt.Errorf("切流仅支持使用数字端口的 Prefix 或 Exact 路由")
			}
			current := route{rule.Host, path.Path, *path.PathType == networkingv1.PathTypeExact}
			for _, previous := range routes {
				if current.host == previous.host && (current.path == previous.path ||
					(!current.exact && strings.HasPrefix(previous.path, current.path)) ||
					(!previous.exact && strings.HasPrefix(current.path, previous.path))) {
					return fmt.Errorf("域名 %s 存在相互覆盖的路径，无法安全设置统一优先级", rule.Host)
				}
			}
			routes = append(routes, current)
		}
	}
	if len(routes) == 0 {
		return fmt.Errorf("源 Ingress 没有可切换的路由")
	}
	list, err := c.Clientset.NetworkingV1().Ingresses(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("无法检查同域名的其他 Ingress: %w", err)
	}
	for _, item := range list.Items {
		if (item.Namespace == move.SourceNamespace && item.Name == original.Name && item.UID == original.UID) ||
			(target != nil && item.Namespace == target.Namespace && item.Name == target.Name && item.UID == target.UID) {
			continue
		}
		if item.Labels["acme.cert-manager.io/http01-solver"] == "true" && item.Spec.DefaultBackend == nil &&
			len(item.Spec.Rules) == 1 && item.Spec.Rules[0].HTTP != nil &&
			len(item.Spec.Rules[0].HTTP.Paths) == 1 &&
			strings.HasPrefix(item.Spec.Rules[0].HTTP.Paths[0].Path, "/.well-known/acme-challenge/") {
			continue
		}
		for _, rule := range item.Spec.Rules {
			for _, selected := range routes {
				if rule.Host == selected.host || (strings.HasPrefix(rule.Host, "*.") && strings.HasSuffix(selected.host, rule.Host[1:])) {
					return fmt.Errorf("域名 %s 还有其他 Ingress %s/%s，无法安全调整路由优先级", selected.host, item.Namespace, item.Name)
				}
			}
		}
	}
	return nil
}

// PrepareApplicationEnvironmentCopyRoute stages an identical, lower-priority
// Ingress after the replica is ready. The original Ingress remains in service.
func (c *Client) PrepareApplicationEnvironmentCopyRoute(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string, prepare bool) (EnvironmentCopyRouteStatus, error) {
	var status EnvironmentCopyRouteStatus
	original, err := environmentCopyIngress(plan)
	if err != nil || original == nil {
		return status, fmt.Errorf("迁移计划缺少原 Ingress")
	}
	source, err := c.environmentCopySourceIngress(ctx, move, original)
	sourcePresent := err == nil
	if err != nil && !apierrors.IsNotFound(err) {
		return status, err
	}
	if sourcePresent && marker != "" && source.Annotations[applicationCutoverAnnotation] == marker {
		status.Legacy = true
		status.Prepared, err = c.routeLegacyApplicationEnvironmentCopy(ctx, move, plan, marker, "verify")
		return status, err
	}
	target, err := c.environmentCopyTargetIngress(ctx, move, plan, marker)
	if err != nil && !apierrors.IsNotFound(err) {
		return status, err
	}
	if sourcePresent {
		if err := validateEnvironmentCopySourceIngress(original, source); err != nil {
			return status, err
		}
		if err := c.checkEnvironmentCopyIngress(ctx, move, original, nil); err != nil {
			return status, err
		}
	} else if target == nil || target.Annotations[environmentCopyRoutedAtAnnotation] == "" {
		return status, fmt.Errorf("源 Ingress 缺失，请恢复源入口")
	}
	if _, err := environmentCopyActivePriority(original); err != nil {
		return status, err
	}
	if _, err := c.environmentCopyPriorityGateway(ctx); err != nil {
		return status, err
	}
	if err := c.checkEnvironmentCopyRouteConflicts(ctx, move, original, target); err != nil {
		return status, err
	}
	if !prepare && target == nil {
		return status, nil
	}
	for _, entry := range original.Spec.TLS {
		if slices.Contains(plan.Secrets, entry.SecretName) && move.CertificatesBySecret[entry.SecretName] != "" {
			return status, fmt.Errorf("TLS Secret %s 同时供应用 Pod 使用，需要单独安排证书迁移", entry.SecretName)
		}
	}
	if err := c.prepareEnvironmentCopyTLS(ctx, move, original, marker, prepare); err != nil {
		return status, err
	}
	if target == nil {
		ingresses := c.Clientset.NetworkingV1().Ingresses(move.TargetNamespace)
		desired := environmentCopyDesiredIngress(original, move, marker)
		dryRun, err := ingresses.Create(ctx, desired, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		if err != nil {
			return status, fmt.Errorf("目标入口未通过 Kubernetes 试运行，源入口仍可用: %w", err)
		}
		if err := validateEnvironmentCopyTargetIngress(original, dryRun, move, marker); err != nil {
			return status, err
		}
		if _, err := ingresses.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return status, fmt.Errorf("创建低优先级目标入口失败: %w", err)
		}
	}
	status.Prepared = true
	return status, nil
}

func (c *Client) RouteApplicationEnvironmentCopy(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker, action string) (bool, error) {
	original, err := environmentCopyIngress(plan)
	if err != nil || original == nil {
		return false, fmt.Errorf("迁移计划缺少原 Ingress")
	}
	source, err := c.environmentCopySourceIngress(ctx, move, original)
	if err != nil {
		return false, fmt.Errorf("无法确认原 Ingress，不能执行切流或切回: %w", err)
	}
	if marker != "" && source.Annotations[applicationCutoverAnnotation] == marker {
		return c.routeLegacyApplicationEnvironmentCopy(ctx, move, plan, marker, action)
	}
	if err := validateEnvironmentCopySourceIngress(original, source); err != nil {
		return false, err
	}
	target, err := c.environmentCopyTargetIngress(ctx, move, plan, marker)
	if apierrors.IsNotFound(err) && (action == "rollback" || action == "cleanup") {
		if action == "cleanup" {
			return false, c.cleanupEnvironmentCopyRoute(ctx, move, original, marker)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	atTarget := target.Annotations[environmentCopyRoutedAtAnnotation] != ""
	ingresses := c.Clientset.NetworkingV1().Ingresses(move.TargetNamespace)
	switch action {
	case "switch":
		if _, err := c.PrepareApplicationEnvironmentCopyRoute(ctx, move, plan, marker, false); err != nil {
			return atTarget, err
		}
		service, err := c.Clientset.CoreV1().Services(move.TargetNamespace).Get(ctx, move.Name, metav1.GetOptions{})
		if err != nil || checkNamespaceMoveResource(service, err, marker) != nil {
			return atTarget, fmt.Errorf("无法确认目标入口后端归属")
		}
		if err := validateEnvironmentCopyService(service, original); err != nil {
			return atTarget, err
		}
		if atTarget {
			return true, nil
		}
		priority, err := environmentCopyActivePriority(original)
		if err != nil {
			return false, err
		}
		target.Annotations[environmentCopyPriorityAnnotation] = priority
		target.Annotations[environmentCopyRoutedAtAnnotation] = time.Now().UTC().Format(time.RFC3339Nano)
		_, err = ingresses.Update(ctx, target, metav1.UpdateOptions{})
		return err == nil, err
	case "rollback":
		if !atTarget {
			return false, nil
		}
		workload, err := c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
		if err != nil {
			return true, err
		}
		service, err := c.Clientset.CoreV1().Services(move.SourceNamespace).Get(ctx, move.Name, metav1.GetOptions{})
		if err != nil || namespaceMoveHash([]any{service.UID, service.Spec}) != plan.Service {
			return true, fmt.Errorf("源 Service 已变更，请检查原入口后端")
		}
		if ready, err := c.namespaceMaintenanceReady(ctx, move, workload, plan); err != nil || !ready {
			return true, fmt.Errorf("源 Service 未确认就绪，无法切回")
		}
		target.Annotations[environmentCopyPriorityAnnotation] = environmentCopyStandbyPriority
		delete(target.Annotations, environmentCopyRoutedAtAnnotation)
		_, err = ingresses.Update(ctx, target, metav1.UpdateOptions{})
		return err != nil, err
	case "verify":
		return atTarget, nil
	case "cleanup":
		if atTarget {
			return true, fmt.Errorf("请先将入口切回源环境")
		}
		if err := ingresses.Delete(ctx, target.Name, environmentCopyIngressDeleteOptions(target)); err != nil && !apierrors.IsNotFound(err) {
			return false, err
		}
		return false, c.cleanupEnvironmentCopyRoute(ctx, move, original, marker)
	}
	return atTarget, fmt.Errorf("不支持的入口切流操作")
}

func environmentCopyIngressDeleteOptions(ingress *networkingv1.Ingress) metav1.DeleteOptions {
	uid, version := ingress.UID, ingress.ResourceVersion
	return metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}}
}

func (c *Client) cleanupEnvironmentCopyRoute(ctx context.Context, move ApplicationNamespaceMove, ingress *networkingv1.Ingress, marker string) error {
	if err := c.PrepareApplicationNamespaceCertificates(ctx, move, marker, environmentCopyCertificateNames(ingress, move), "cancel"); err != nil {
		return err
	}
	return deleteNamespaceMoveResource(ctx, c.Clientset.CoreV1().Services(move.SourceNamespace), ApplicationCutoverServiceName(move.Name), marker)
}

// FinalizeApplicationEnvironmentCopyRoute retires only the original Ingress.
// A retry can finish adoption if Kubernetes succeeded but saving the database failed.
func (c *Client) FinalizeApplicationEnvironmentCopyRoute(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string) (bool, error) {
	status, err := c.PrepareApplicationEnvironmentCopyRoute(ctx, move, plan, marker, false)
	if err != nil {
		return false, err
	}
	if !status.Prepared {
		return false, fmt.Errorf("目标入口尚未准备")
	}
	if status.Legacy {
		return true, nil
	}
	target, err := c.environmentCopyTargetIngress(ctx, move, plan, marker)
	if err != nil {
		return false, err
	}
	if target.Annotations[environmentCopyRoutedAtAnnotation] == "" {
		return false, fmt.Errorf("入口尚未切至目标环境")
	}
	if err := c.verifyEnvironmentCopyTraffic(ctx, move, target); err != nil {
		return false, err
	}
	original, err := environmentCopyIngress(plan)
	if err != nil || original == nil {
		return false, fmt.Errorf("迁移计划缺少原 Ingress")
	}
	source, err := c.environmentCopySourceIngress(ctx, move, original)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := validateEnvironmentCopySourceIngress(original, source); err != nil {
		return false, err
	}
	// Recheck both snapshots immediately before removing the fallback.
	current, err := c.environmentCopyTargetIngress(ctx, move, plan, marker)
	if err != nil || current.UID != target.UID || current.Annotations[environmentCopyRoutedAtAnnotation] != target.Annotations[environmentCopyRoutedAtAnnotation] {
		return false, fmt.Errorf("目标 Ingress 自验证后已变更")
	}
	err = c.Clientset.NetworkingV1().Ingresses(source.Namespace).Delete(ctx, source.Name, environmentCopyIngressDeleteOptions(source))
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	return false, err
}

func environmentCopyCertificateNames(ingress *networkingv1.Ingress, move ApplicationNamespaceMove) map[string]string {
	certificates := map[string]string{}
	for _, entry := range ingress.Spec.TLS {
		if name := move.CertificatesBySecret[entry.SecretName]; name != "" {
			certificates[name] = entry.SecretName
		}
	}
	return certificates
}

func (c *Client) prepareEnvironmentCopyTLS(ctx context.Context, move ApplicationNamespaceMove, ingress *networkingv1.Ingress, marker string, prepare bool) error {
	certificates := environmentCopyCertificateNames(ingress, move)
	if prepare {
		if err := c.PrepareApplicationNamespaceCertificates(ctx, move, marker, certificates, "prepare"); err != nil {
			return err
		}
	}
	if err := c.PrepareApplicationNamespaceCertificates(ctx, move, marker, certificates, "verify"); err != nil {
		return err
	}
	secrets := c.Clientset.CoreV1().Secrets(move.TargetNamespace)
	for _, entry := range ingress.Spec.TLS {
		current, err := secrets.Get(ctx, entry.SecretName, metav1.GetOptions{})
		if move.CertificatesBySecret[entry.SecretName] == "" {
			original, sourceErr := c.Clientset.CoreV1().Secrets(move.SourceNamespace).Get(ctx, entry.SecretName, metav1.GetOptions{})
			if sourceErr != nil {
				return fmt.Errorf("无法读取源入口的 TLS Secret %s", entry.SecretName)
			}
			if apierrors.IsNotFound(err) && prepare {
				meta := moveMetadata(metav1.ObjectMeta{Name: entry.SecretName, Labels: map[string]string{ManagedByLabel: ManagedByValue}},
					move.TargetNamespace, marker, fmt.Sprintf("project-%d", move.TargetProjectID), EnvironmentLabelValue(move.TargetEnvironmentID))
				current, err = secrets.Create(ctx, &corev1.Secret{ObjectMeta: meta, Type: corev1.SecretTypeTLS, Data: original.Data}, metav1.CreateOptions{})
			}
			if err != nil || !maps.EqualFunc(current.Data, original.Data, slices.Equal[[]byte]) {
				return fmt.Errorf("目标 TLS Secret %s 缺失或与源证书不一致", entry.SecretName)
			}
		}
		if err != nil {
			return fmt.Errorf("目标 TLS Secret %s 尚未就绪", entry.SecretName)
		}
		if err := validateEnvironmentCopyTLSSecret(current, entry.Hosts); err != nil {
			return fmt.Errorf("目标 TLS Secret %s: %w", entry.SecretName, err)
		}
	}
	return nil
}
