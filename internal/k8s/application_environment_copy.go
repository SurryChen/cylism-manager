package k8s

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

type environmentCopyResourceOptions struct{ allowMissing bool }

const applicationCutoverAnnotation = "cylism.io/environment-cutover"

// MarkAnchoredApplicationIngress prevents a normal release from replacing an
// unrelated route if the original Ingress has been removed or reassigned.
func MarkAnchoredApplicationIngress(ingress *networkingv1.Ingress) {
	ingress.Annotations = map[string]string{applicationCutoverAnnotation: ""}
}

func ApplicationCutoverServiceName(app string) string {
	return "cylism-route-" + namespaceMoveHash(app)[:20]
}

// CheckAnchoredApplicationService runs before a release changes resources or
// runs a database migration. The new Service must still serve the live route.
func (c *Client) CheckAnchoredApplicationService(ctx context.Context, namespace string, desired *corev1.Service) error {
	ingress, err := c.Clientset.NetworkingV1().Ingresses(namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil || ensureApplicationManaged(ingress.Labels) != nil || ingress.Annotations[applicationCutoverAnnotation] == "" {
		return fmt.Errorf("无法确认原命名空间的跨环境入口")
	}
	name := ApplicationCutoverServiceName(desired.Name)
	bridge, err := c.Clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil || ensureApplicationManaged(bridge.Labels) != nil || bridge.Spec.Type != corev1.ServiceTypeExternalName ||
		bridge.Annotations[applicationMoveAnnotation] != ingress.Annotations[applicationCutoverAnnotation] ||
		bridge.Spec.ExternalName != environmentCopyServiceAddress(desired) {
		return fmt.Errorf("跨环境入口 Service 与当前部署环境不一致")
	}
	if desired.Spec.Type != corev1.ServiceTypeClusterIP {
		return fmt.Errorf("跨环境入口要求目标保持 ClusterIP Service")
	}
	for _, rule := range ingress.Spec.Rules {
		if rule.HTTP == nil {
			return fmt.Errorf("跨环境入口的路由无效")
		}
		for _, path := range rule.HTTP.Paths {
			backend := path.Backend.Service
			if backend == nil || backend.Name != name || !serviceHasTCPPort(desired.Spec.Ports, backend.Port.Number) ||
				!serviceHasTCPPort(bridge.Spec.Ports, backend.Port.Number) {
				return fmt.Errorf("跨环境入口使用的 TCP Service 端口必须保留")
			}
		}
	}
	return nil
}

func (c *Client) PlanApplicationEnvironmentCopy(ctx context.Context, move ApplicationNamespaceMove, endpoints []model.ApplicationEndpoint) (*ApplicationNamespaceMaintenancePlan, error) {
	source, err := c.namespaceWorkload(ctx, move.SourceNamespace, move.Name, "deployment")
	if err != nil {
		return nil, err
	}
	if err := validateNamespaceMoveDeployment(source.dep); err != nil {
		return nil, err
	}
	for _, volume := range source.template.Spec.Volumes {
		if volume.ConfigMap == nil && volume.Secret == nil && volume.EmptyDir == nil {
			return nil, fmt.Errorf("应用使用需单独准备的卷 %s", volume.Name)
		}
	}
	plan, err := c.PlanApplicationNamespaceMaintenance(ctx, move, "deployment")
	if err != nil {
		return nil, err
	}
	source, err = c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
	if err != nil {
		return nil, err
	}
	// The public Ingress and its TLS Secret remain at the source. Copy only
	// the resources referenced by the Pod template.
	plan.ConfigMaps, plan.Secrets = namespaceMoveReferences(source.template.Spec)
	_, plan.Dependencies, err = c.namespaceMoveDependencies(ctx, move, source, plan)
	if err != nil {
		return nil, err
	}
	original, err := environmentCopyIngress(plan)
	if err != nil {
		return nil, err
	}
	if err := c.checkEnvironmentCopyIngress(ctx, move, original, endpoints); err != nil {
		return nil, err
	}
	service, err := c.Clientset.CoreV1().Services(move.SourceNamespace).Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if err := validateEnvironmentCopyService(service, original); err != nil {
		return nil, err
	}
	if ready, err := c.namespaceMaintenanceReady(ctx, move, source, plan); err != nil || !ready {
		return nil, fmt.Errorf("源 Service 尚未确认有就绪的应用端点")
	}
	if _, err := c.Clientset.CoreV1().Services(move.SourceNamespace).Get(ctx, ApplicationCutoverServiceName(move.Name), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("无法确认源命名空间的切流 Service 名称可用")
	}
	if err := c.checkEnvironmentCopyTargets(ctx, move, plan, source, "", true); err != nil {
		return nil, err
	}
	return plan, nil
}

func (c *Client) checkEnvironmentCopyIngress(ctx context.Context, move ApplicationNamespaceMove, original *networkingv1.Ingress, endpoints []model.ApplicationEndpoint) error {
	if original == nil {
		return fmt.Errorf("缺少应用 Ingress")
	}
	if err := c.validateNamespaceMoveIngress(original, endpoints); err != nil {
		return err
	}
	if endpoints != nil {
		count := 0
		for _, rule := range original.Spec.Rules {
			count += len(rule.HTTP.Paths)
		}
		if count == 0 || count != len(endpoints) {
			return fmt.Errorf("源 Ingress 路由与 Manager 的入口记录不一致")
		}
	}
	if original.Spec.IngressClassName != nil && *original.Spec.IngressClassName != "traefik" {
		return fmt.Errorf("首版只支持 Traefik 管理的 HTTP Ingress")
	}
	if class := original.Annotations["kubernetes.io/ingress.class"]; class != "" && class != "traefik" {
		return fmt.Errorf("首版只支持 Traefik 管理的 HTTP Ingress")
	}
	if original.Spec.IngressClassName != nil {
		class, err := c.Clientset.NetworkingV1().IngressClasses().Get(ctx, *original.Spec.IngressClassName, metav1.GetOptions{})
		if err != nil || class.Spec.Controller != "traefik.io/ingress-controller" {
			return fmt.Errorf("无法确认 IngressClass 由 Traefik 管理")
		}
	}
	for _, config := range original.Spec.TLS {
		secret, err := c.Clientset.CoreV1().Secrets(move.SourceNamespace).Get(ctx, config.SecretName, metav1.GetOptions{})
		if err != nil || !namespaceMoveTLSSecretReady(secret) {
			return fmt.Errorf("源 Ingress 的 TLS Secret %s 未就绪", config.SecretName)
		}
		certificate, err := tls.X509KeyPair(secret.Data[corev1.TLSCertKey], secret.Data[corev1.TLSPrivateKeyKey])
		if err != nil {
			return fmt.Errorf("源 Ingress 的证书与私钥无法匹配")
		}
		leaf, err := x509.ParseCertificate(certificate.Certificate[0])
		now := time.Now()
		if err != nil || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
			return fmt.Errorf("源 Ingress 的证书不在有效期内")
		}
		for _, host := range config.Hosts {
			if leaf.VerifyHostname(host) != nil {
				return fmt.Errorf("源 Ingress 的证书不覆盖 %s", host)
			}
		}
	}
	return nil
}

// CheckApplicationEnvironmentCopyGateway checks the live cutover capability.
// Preparing a target Service and Deployment does not require this capability.
func (c *Client) CheckApplicationEnvironmentCopyGateway(ctx context.Context) error {
	controller, err := c.Clientset.AppsV1().Deployments("kube-system").Get(ctx, "traefik", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("无法确认集群的 Traefik 配置: %w", err)
	}
	if controller.Status.ReadyReplicas == 0 || controller.Status.ObservedGeneration < controller.Generation {
		return fmt.Errorf("Traefik 尚未就绪")
	}
	for _, container := range controller.Spec.Template.Spec.Containers {
		if container.Name != "traefik" {
			continue
		}
		if slices.ContainsFunc(container.Args, func(arg string) bool {
			arg = strings.ToLower(arg)
			return arg == "--providers.kubernetesingress.allowexternalnameservices=true" || arg == "--providers.kubernetesingress.allowexternalnameservices"
		}) && !slices.ContainsFunc(container.Args, func(arg string) bool {
			arg = strings.ToLower(arg)
			return arg == "--providers.kubernetesingress.allowexternalnameservices=false" || arg == "--providers.kubernetesingress=false" ||
				strings.HasPrefix(arg, "--providers.kubernetesingress.namespaces=") || strings.HasPrefix(arg, "--providers.kubernetesingress.labelselector=") ||
				strings.HasPrefix(arg, "--providers.kubernetesingress.ingressclass=") && arg != "--providers.kubernetesingress.ingressclass=traefik"
		}) {
			return nil
		}
	}
	return fmt.Errorf("请确认 Traefik 的 Kubernetes Ingress provider 已启用 allowExternalNameServices，且可读取所需路由")
}

func (c *Client) checkEnvironmentCopyTargets(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, source *namespaceWorkload, marker string, allowMissing bool) error {
	_, err := c.targetNamespaceMaintenanceWorkload(ctx, move, source, plan, marker)
	if err == nil && marker == "" {
		return fmt.Errorf("目标环境已存在同名 Deployment")
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if _, err := c.namespaceWorkload(ctx, move.TargetNamespace, move.Name, "statefulset"); !apierrors.IsNotFound(err) {
		return fmt.Errorf("无法确认目标环境没有同名 StatefulSet")
	}
	if _, err := c.Clientset.NetworkingV1().Ingresses(move.TargetNamespace).Get(ctx, move.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		return fmt.Errorf("无法确认目标环境没有同名 Ingress")
	}
	return c.prepareNamespaceMoveResources(ctx, move, source, plan, marker, false, environmentCopyResourceOptions{allowMissing: allowMissing})
}

// StageApplicationEnvironmentCopy copies dependencies and starts a pinned
// Deployment alongside the source. It does not create a second Ingress.
func (c *Client) StageApplicationEnvironmentCopy(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string, prepare bool) (ApplicationNamespaceMoveStatus, error) {
	var status ApplicationNamespaceMoveStatus
	source, err := c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
	if err != nil {
		return status, err
	}
	if err := validateNamespaceMoveDeployment(source.dep); err != nil || *source.replicas != plan.Replicas {
		return status, fmt.Errorf("源 Deployment 未保持原有的就绪副本")
	}
	if !prepare {
		if _, err := c.targetNamespaceMaintenanceWorkload(ctx, move, source, plan, marker); apierrors.IsNotFound(err) {
			return status, nil
		} else if err != nil {
			return status, err
		}
	}
	if err := c.checkEnvironmentCopyTargets(ctx, move, plan, source, marker, prepare); err != nil {
		return status, err
	}
	if prepare {
		if err := c.prepareNamespaceMoveResources(ctx, move, source, plan, marker, true, environmentCopyResourceOptions{}); err != nil {
			return status, err
		}
		if err := c.prepareNamespaceMaintenanceWorkload(ctx, move, source, plan, marker); err != nil {
			return status, err
		}
	}
	target, err := c.targetNamespaceMaintenanceWorkload(ctx, move, source, plan, marker)
	if apierrors.IsNotFound(err) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	status.Prepared = *target.replicas == plan.Replicas
	if !status.Prepared {
		if prepare {
			if err := c.scaleNamespaceMaintenanceWorkload(ctx, target, plan.Replicas); err != nil {
				return status, err
			}
			status.Prepared = true
		}
		return status, nil
	}
	status.Ready, err = c.namespaceMaintenanceReady(ctx, move, target, plan)
	return status, err
}

func environmentCopyIngress(plan *ApplicationNamespaceMaintenancePlan) (*networkingv1.Ingress, error) {
	if plan.Ingress == "" {
		return nil, nil
	}
	var ingress networkingv1.Ingress
	if err := json.Unmarshal([]byte(plan.Ingress), &ingress); err != nil {
		return nil, err
	}
	return &ingress, nil
}

// RouteApplicationEnvironmentCopy swaps only backend names on the original
// Ingress. The bridge is a selectorless ExternalName Service; it follows the
// target Service DNS name and does not rely on target Pod or Service IPs.
func (c *Client) RouteApplicationEnvironmentCopy(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker, action string) (bool, error) {
	original, err := environmentCopyIngress(plan)
	if err != nil {
		return false, err
	}
	if original == nil {
		return false, fmt.Errorf("迁移计划缺少原 Ingress")
	}
	ingresses := c.Clientset.NetworkingV1().Ingresses(move.SourceNamespace)
	current, err := ingresses.Get(ctx, original.Name, metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	bridgeName := ApplicationCutoverServiceName(move.Name)
	bridged := original.Spec.DeepCopy()
	for _, rule := range bridged.Rules {
		for i := range rule.HTTP.Paths {
			rule.HTTP.Paths[i].Backend.Service.Name = bridgeName
		}
	}
	annotations := maps.Clone(current.Annotations)
	delete(annotations, applicationCutoverAnnotation)
	if current.UID != original.UID || current.DeletionTimestamp != nil || !maps.Equal(current.Labels, original.Labels) ||
		ensureApplicationManaged(current.Labels) != nil || !sameNamespaceMoveIngressAnnotations(annotations, original.Annotations) {
		return false, fmt.Errorf("源 Ingress 自预检后已变更")
	}
	atTarget := current.Annotations[applicationCutoverAnnotation] == marker && equality.Semantic.DeepEqual(current.Spec, *bridged)
	atSource := current.Annotations[applicationCutoverAnnotation] == "" && equality.Semantic.DeepEqual(current.Spec, original.Spec)
	if !atSource && !atTarget {
		return false, fmt.Errorf("源 Ingress 后端自预检后已变更")
	}
	services := c.Clientset.CoreV1().Services(move.SourceNamespace)
	switch action {
	case "switch", "verify":
		if err := c.checkEnvironmentCopyIngress(ctx, move, original, nil); err != nil {
			return false, err
		}
		if err := c.CheckApplicationEnvironmentCopyGateway(ctx); err != nil {
			return false, err
		}
		target, err := c.Clientset.CoreV1().Services(move.TargetNamespace).Get(ctx, move.Name, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		if err := checkNamespaceMoveResource(target, nil, marker); err != nil {
			return false, err
		}
		if err := validateEnvironmentCopyService(target, original); err != nil {
			return false, err
		}
		if err := c.ensureEnvironmentCutoverBridge(ctx, move.SourceNamespace, target, move.Name, marker, action == "switch"); err != nil {
			return false, err
		}
		if action == "verify" {
			return atTarget, nil
		}
		if atTarget {
			return true, nil
		}
		current.Spec = *bridged
		if current.Annotations == nil {
			current.Annotations = make(map[string]string)
		}
		current.Annotations[applicationCutoverAnnotation] = marker
		_, err = ingresses.Update(ctx, current, metav1.UpdateOptions{})
		return err == nil, err
	case "rollback":
		if atTarget {
			source, err := c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
			if err != nil {
				return true, err
			}
			service, err := services.Get(ctx, move.Name, metav1.GetOptions{})
			if err != nil || namespaceMoveHash([]any{service.UID, service.Spec}) != plan.Service {
				return true, fmt.Errorf("源 Service 已变更，请检查原入口后端")
			}
			ready, err := c.namespaceMaintenanceReady(ctx, move, source, plan)
			if err != nil || !ready {
				return true, fmt.Errorf("源 Service 未确认就绪，无法回退入口")
			}
			current.Spec.Rules = original.Spec.Rules
			delete(current.Annotations, applicationCutoverAnnotation)
			if _, err := ingresses.Update(ctx, current, metav1.UpdateOptions{}); err != nil {
				return true, err
			}
		}
		return false, nil
	case "cleanup":
		if atTarget {
			return true, fmt.Errorf("请先将入口切回源环境")
		}
		return false, deleteNamespaceMoveResource(ctx, services, bridgeName, marker)
	}
	return atTarget, nil
}

func validateEnvironmentCopyService(service *corev1.Service, ingress *networkingv1.Ingress) error {
	if service.Spec.Type != corev1.ServiceTypeClusterIP || service.Spec.ClusterIP == "" ||
		service.Spec.ClusterIP == corev1.ClusterIPNone || len(service.Spec.ExternalIPs) != 0 {
		return fmt.Errorf("切流需要使用普通的 ClusterIP Service")
	}
	for _, rule := range ingress.Spec.Rules {
		for _, path := range rule.HTTP.Paths {
			portNumber := path.Backend.Service.Port.Number
			if !serviceHasTCPPort(service.Spec.Ports, portNumber) {
				return fmt.Errorf("Service 缺少入口使用的 TCP 端口 %d", portNumber)
			}
		}
	}
	return nil
}

func serviceHasTCPPort(ports []corev1.ServicePort, number int32) bool {
	return number > 0 && slices.ContainsFunc(ports, func(port corev1.ServicePort) bool {
		return port.Port == number && (port.Protocol == corev1.ProtocolTCP || port.Protocol == "")
	})
}

func environmentCopyServiceAddress(service *corev1.Service) string {
	return fmt.Sprintf("%s.%s.svc.cluster.local", service.Name, service.Namespace)
}

func (c *Client) ensureEnvironmentCutoverBridge(ctx context.Context, namespace string, target *corev1.Service, appName, marker string, create bool) error {
	services := c.Clientset.CoreV1().Services(namespace)
	name := ApplicationCutoverServiceName(appName)
	address := environmentCopyServiceAddress(target)
	var ports []corev1.ServicePort
	for _, port := range target.Spec.Ports {
		if port.Protocol == corev1.ProtocolTCP || port.Protocol == "" {
			ports = append(ports, corev1.ServicePort{Name: port.Name, Port: port.Port, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt32(port.Port)})
		}
	}
	current, err := services.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) && create {
		_, err = services.Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: namespace, Labels: map[string]string{ManagedByLabel: ManagedByValue},
			Annotations: map[string]string{applicationMoveAnnotation: marker},
		}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: address, Ports: ports}}, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if current.Annotations[applicationMoveAnnotation] != marker || ensureApplicationManaged(current.Labels) != nil ||
		current.Spec.Type != corev1.ServiceTypeExternalName || current.Spec.ExternalName != address || !slices.Equal(current.Spec.Ports, ports) {
		return fmt.Errorf("切流 Service 已变更或同名占用")
	}
	return nil
}

func (c *Client) CancelApplicationEnvironmentCopy(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string) error {
	if _, err := c.RouteApplicationEnvironmentCopy(ctx, move, plan, marker, "rollback"); err != nil {
		return err
	}
	deployments := c.Clientset.AppsV1().Deployments(move.TargetNamespace)
	target, err := deployments.Get(ctx, move.Name, metav1.GetOptions{})
	if err == nil {
		if err := checkNamespaceMoveResource(target, nil, marker); err != nil {
			return err
		}
		if target.Spec.Replicas == nil {
			return fmt.Errorf("无法确认目标 Deployment 的副本数")
		}
		if err := c.updateNamespaceMaintenanceWorkload(ctx, &namespaceWorkload{dep: target, meta: &target.ObjectMeta, replicas: target.Spec.Replicas, template: &target.Spec.Template}, 0, ""); err != nil {
			return err
		}
		workload, err := c.namespaceWorkload(ctx, move.TargetNamespace, move.Name, "deployment")
		if err != nil {
			return err
		}
		if err := c.waitNamespaceMaintenanceStopped(ctx, workload); err != nil {
			return err
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	cleanup := *plan
	cleanup.ConfigMaps, cleanup.Secrets = nil, nil
	if err := c.CleanupApplicationNamespaceMaintenance(ctx, move, &cleanup, marker); err != nil {
		return err
	}
	_, err = c.RouteApplicationEnvironmentCopy(ctx, move, plan, marker, "cleanup")
	return err
}
