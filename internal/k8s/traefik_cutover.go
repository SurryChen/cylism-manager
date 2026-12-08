package k8s

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const traefikExternalNameArgument = "--providers.kubernetesingress.allowexternalnameservices"

// TraefikCutoverStatus describes the actual gateway and its Helm configuration.
// It intentionally exposes neither the full chart values nor arbitrary targets.
type TraefikCutoverStatus struct {
	Configured bool   `json:"configured"`
	Ready      bool   `json:"ready"`
	CanEnable  bool   `json:"can_enable"`
	Revision   string `json:"revision"`
	Detail     string `json:"detail"`
}

func traefikIngressArguments(deployment *appsv1.Deployment) (enabled bool, err error) {
	disabled := false
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name != "traefik" {
			continue
		}
		for _, argument := range container.Args {
			arg := strings.ToLower(argument)
			switch {
			case arg == traefikExternalNameArgument, arg == traefikExternalNameArgument+"=true":
				enabled = true
			case arg == traefikExternalNameArgument+"=false":
				disabled = true
			case arg == "--providers.kubernetesingress=false",
				strings.HasPrefix(arg, "--providers.kubernetesingress.namespaces="),
				strings.HasPrefix(arg, "--providers.kubernetesingress.labelselector="),
				strings.HasPrefix(arg, "--providers.kubernetesingress.ingressclass=") && arg != "--providers.kubernetesingress.ingressclass=traefik":
				return false, fmt.Errorf("Traefik 的 Ingress provider 使用了需要单独验证的路由范围")
			}
		}
		return enabled && !disabled, nil
	}
	return false, fmt.Errorf("未找到 Traefik 容器")
}

func traefikRolloutReady(deployment *appsv1.Deployment) bool {
	if deployment == nil || deployment.DeletionTimestamp != nil || deployment.Spec.Paused {
		return false
	}
	replicas := desiredReplicas(deployment.Spec.Replicas)
	status := deployment.Status
	return replicas > 0 && status.ObservedGeneration >= deployment.Generation &&
		status.Replicas == replicas && status.UpdatedReplicas == replicas &&
		status.ReadyReplicas == replicas && status.AvailableReplicas == replicas
}

func traefikCutoverReady(deployment *appsv1.Deployment) error {
	if !traefikRolloutReady(deployment) {
		return fmt.Errorf("Traefik 正在更新或尚未全部就绪")
	}
	enabled, err := traefikIngressArguments(deployment)
	if err != nil {
		return err
	}
	if !enabled {
		return fmt.Errorf("Traefik 尚未启用跨环境入口所需的 ExternalName Service")
	}
	return nil
}

func traefikValues(config *unstructured.Unstructured) (map[string]any, error) {
	values := map[string]any{}
	if config == nil {
		return values, nil
	}
	content, _, err := unstructured.NestedString(config.Object, "spec", "valuesContent")
	if err != nil {
		return nil, fmt.Errorf("无法读取现有 Traefik 配置")
	}
	if err := yaml.Unmarshal([]byte(content), &values); err != nil {
		return nil, fmt.Errorf("现有 Traefik 配置无法解析")
	}
	if values == nil {
		values = map[string]any{}
	}
	return values, nil
}

// Normalize just this setting while preserving other chart values. Use the
// chart's own provider values rather than overriding unrelated CLI arguments.
func enableTraefikCutoverValues(values map[string]any) error {
	if err := unstructured.SetNestedField(values, true, "providers", "kubernetesIngress", "allowExternalNameServices"); err != nil {
		return fmt.Errorf("现有 Traefik provider 配置格式不受支持")
	}
	args, found, err := unstructured.NestedStringSlice(values, "additionalArguments")
	if err != nil {
		return fmt.Errorf("现有 Traefik additionalArguments 配置格式不受支持")
	}
	if found {
		retained := make([]string, 0, len(args))
		for _, arg := range args {
			normalized := strings.ToLower(arg)
			if normalized == traefikExternalNameArgument || strings.HasPrefix(normalized, traefikExternalNameArgument+"=") {
				continue
			}
			retained = append(retained, arg)
		}
		return unstructured.SetNestedStringSlice(values, retained, "additionalArguments")
	}
	return nil
}

func traefikCutoverConfigured(values map[string]any) bool {
	enabled, _, _ := unstructured.NestedBool(values, "providers", "kubernetesIngress", "allowExternalNameServices")
	return enabled
}

// The ordinary component editor does not expose the provider settings.
// Preserve the already enabled capability when it saves capacity/timeouts.
func preserveTraefikCutoverValues(current *unstructured.Unstructured, desired string) (string, error) {
	existing, err := traefikValues(current)
	if err != nil {
		return "", err
	}
	if !traefikCutoverConfigured(existing) {
		return desired, nil
	}
	var values map[string]any
	if err := yaml.Unmarshal([]byte(desired), &values); err != nil {
		return "", fmt.Errorf("Traefik 配置无法解析")
	}
	if values == nil {
		values = map[string]any{}
	}
	if _, present := values["providers"]; !present {
		values["providers"] = existing["providers"]
	}
	if err := enableTraefikCutoverValues(values); err != nil {
		return "", err
	}
	content, err := yaml.Marshal(values)
	return string(content), err
}

func traefikCutoverRevision(chart, config *unstructured.Unstructured) string {
	return namespaceMoveHash([]any{chart.Object, config})
}

func (c *Client) traefikCutoverState(ctx context.Context) (TraefikCutoverStatus, *unstructured.Unstructured, map[string]any, error) {
	status := TraefikCutoverStatus{}
	if c == nil || c.Clientset == nil {
		return status, nil, nil, fmt.Errorf("Kubernetes 客户端未初始化")
	}
	deployment, err := c.Clientset.AppsV1().Deployments("kube-system").Get(ctx, "traefik", metav1.GetOptions{})
	if err != nil {
		return status, nil, nil, fmt.Errorf("无法读取 Traefik Deployment: %w", err)
	}
	if err := traefikCutoverReady(deployment); err != nil {
		status.Detail = err.Error()
	} else {
		status.Ready = true
	}
	chart, err := c.GetHelmChart(ctx, "kube-system", "traefik")
	if err != nil {
		if status.Ready {
			return status, nil, nil, nil
		}
		return status, nil, nil, err
	}
	if chart == nil {
		if !status.Ready {
			status.Detail = "未发现受 K3s Helm 控制器管理的 Traefik"
		}
		return status, nil, nil, nil
	}
	config, err := c.GetHelmChartConfig(ctx, "kube-system", "traefik")
	if err != nil {
		return status, nil, nil, err
	}
	values, err := traefikValues(config)
	if err != nil {
		return status, nil, nil, err
	}
	status.Configured = traefikCutoverConfigured(values)
	status.Revision = traefikCutoverRevision(chart, config)
	if status.Ready {
		return status, config, values, nil
	}
	if _, err := traefikIngressArguments(deployment); err != nil {
		status.Detail = err.Error()
		return status, config, values, nil
	}
	if chart.GetDeletionTimestamp() != nil || (config != nil && config.GetDeletionTimestamp() != nil) {
		status.Detail = "Traefik Helm 资源正在删除"
		return status, config, values, nil
	}
	if _, failed, detail := helmChartCondition(chart); failed {
		status.Detail = "Traefik Helm 安装失败：" + detail
		return status, config, values, nil
	}
	if status.Configured {
		status.Detail = "Traefik 配置已保存，等待网关全部副本更新；若长时间未生效，请检查 Helm 安装任务"
		return status, config, values, nil
	}
	if !traefikRolloutReady(deployment) {
		return status, config, values, nil
	}
	if err := c.checkTraefikExternalNameRoutes(ctx); err != nil {
		status.Detail = err.Error()
		return status, config, values, nil
	}
	status.CanEnable = true
	return status, config, values, nil
}

func (c *Client) GetTraefikCutoverStatus(ctx context.Context) (TraefikCutoverStatus, error) {
	status, _, _, err := c.traefikCutoverState(ctx)
	return status, err
}

func (c *Client) EnableTraefikCutover(ctx context.Context, revision string) (TraefikCutoverStatus, error) {
	status, current, values, err := c.traefikCutoverState(ctx)
	if err != nil {
		return status, err
	}
	if status.Ready || status.Configured {
		return status, nil
	}
	if revision == "" || status.Revision != revision {
		return status, fmt.Errorf("网关配置已变化，请刷新后重试")
	}
	if !status.CanEnable {
		return status, fmt.Errorf("当前无法配置 Traefik：%s", status.Detail)
	}
	if err := enableTraefikCutoverValues(values); err != nil {
		return status, err
	}
	content, err := yaml.Marshal(values)
	if err != nil {
		return status, fmt.Errorf("无法生成 Traefik 配置")
	}
	resource := c.DynamicClient.Resource(helmChartConfigGVR).Namespace("kube-system")
	if current == nil {
		current = &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "helm.cattle.io/v1",
			"kind":       "HelmChartConfig",
			"metadata":   map[string]any{"name": "traefik", "namespace": "kube-system", "labels": map[string]any{ManagedByLabel: ManagedByValue}},
			"spec":       map[string]any{"valuesContent": string(content)},
		}}
		_, err = resource.Create(ctx, current, metav1.CreateOptions{})
	} else {
		err = unstructured.SetNestedField(current.Object, string(content), "spec", "valuesContent")
		if err == nil {
			_, err = resource.Update(ctx, current, metav1.UpdateOptions{})
		}
	}
	if err != nil {
		switch {
		case apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err):
			return status, fmt.Errorf("Traefik 配置已变化，请刷新后重试")
		case apierrors.IsForbidden(err):
			return status, fmt.Errorf("集群未授予修改 Traefik HelmChartConfig 的权限")
		default:
			return status, fmt.Errorf("保存 Traefik HelmChartConfig 失败，请检查集群连接和配置状态")
		}
	}
	return c.GetTraefikCutoverStatus(ctx)
}

// Enabling the provider can affect existing routes that were previously
// inactive. Inspect existing Ingress backends before changing the gateway.
func (c *Client) checkTraefikExternalNameRoutes(ctx context.Context) error {
	services, err := c.Clientset.CoreV1().Services("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("无法核对跨环境入口的使用情况: %w", err)
	}
	externalNames := map[string]bool{}
	for _, service := range services.Items {
		if service.Spec.Type != corev1.ServiceTypeExternalName {
			continue
		}
		externalNames[service.Namespace+"/"+service.Name] = true
		if strings.HasPrefix(service.Name, "cylism-route-") &&
			service.Labels[ManagedByLabel] == ManagedByValue && service.Annotations[applicationMoveAnnotation] != "" {
			return fmt.Errorf("仍有应用保留跨环境入口，请先核对现有入口的运行状态")
		}
	}
	if len(externalNames) == 0 {
		return nil
	}
	ingresses, err := c.Clientset.NetworkingV1().Ingresses("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("无法核对现有 Ingress：%w", err)
	}
	for _, ingress := range ingresses.Items {
		if backend := ingress.Spec.DefaultBackend; backend != nil && backend.Service != nil && externalNames[ingress.Namespace+"/"+backend.Service.Name] {
			return fmt.Errorf("已有 Ingress %s/%s 引用 ExternalName Service，请先核对该入口", ingress.Namespace, ingress.Name)
		}
		for _, rule := range ingress.Spec.Rules {
			if rule.HTTP == nil {
				continue
			}
			for _, path := range rule.HTTP.Paths {
				if backend := path.Backend.Service; backend != nil && externalNames[ingress.Namespace+"/"+backend.Name] {
					return fmt.Errorf("已有 Ingress %s/%s 引用 ExternalName Service，请先核对该入口", ingress.Namespace, ingress.Name)
				}
			}
		}
	}
	return nil
}
