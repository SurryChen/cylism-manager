package k8s

import (
	"context"
	"fmt"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const applicationNameLabel = "app.kubernetes.io/name"

// ApplicationUninstallScope identifies the platform-managed resources that
// belong to one application. ClaimNames are the PVC names referenced by its
// templates and release history.
type ApplicationUninstallScope struct {
	ApplicationName    string   `json:"application_name"`
	Namespace          string   `json:"namespace"`
	IngressNamespace   string   `json:"ingress_namespace,omitempty"`
	EnvironmentID      uint     `json:"environment_id"`
	ClaimNames         []string `json:"claim_names,omitempty"`
	ExcludedClaimNames []string `json:"excluded_claim_names,omitempty"`
}

type ApplicationUninstallResource struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type ApplicationUninstallPlan struct {
	Resources              []ApplicationUninstallResource `json:"resources"`
	PersistentVolumeClaims []PersistentVolumeClaimInfo    `json:"persistent_volume_claims"`
}

type ApplicationUninstallResult struct {
	DeletedResources              []ApplicationUninstallResource `json:"deleted_resources"`
	DeletedPersistentVolumeClaims []PersistentVolumeClaimInfo    `json:"deleted_persistent_volume_claims"`
}

func applicationUninstallSelector(name string) string {
	return fmt.Sprintf("%s=%s,%s=%s", ManagedByLabel, ManagedByValue, applicationNameLabel, name)
}

func ownsApplicationResource(labels map[string]string, name string) bool {
	if labels[ManagedByLabel] != ManagedByValue {
		return false
	}
	appName := labels[applicationNameLabel]
	return appName == "" || appName == name
}

func applicationWorkloadClaimNames(volumes []corev1.Volume, target map[string]struct{}) {
	for _, volume := range volumes {
		if volume.PersistentVolumeClaim != nil && strings.TrimSpace(volume.PersistentVolumeClaim.ClaimName) != "" {
			target[strings.TrimSpace(volume.PersistentVolumeClaim.ClaimName)] = struct{}{}
		}
	}
}

func resourcePriority(kind string) int {
	switch kind {
	case "Ingress":
		return 0
	case "Deployment", "StatefulSet":
		return 1
	case "Service":
		return 2
	case "ConfigMap", "Secret":
		return 3
	case "Certificate":
		return 4
	default:
		return 5
	}
}

func sortUninstallResources(resources []ApplicationUninstallResource) {
	sort.Slice(resources, func(i, j int) bool {
		left, right := resourcePriority(resources[i].Kind), resourcePriority(resources[j].Kind)
		if left != right {
			return left < right
		}
		if resources[i].Namespace != resources[j].Namespace {
			return resources[i].Namespace < resources[j].Namespace
		}
		if resources[i].Kind != resources[j].Kind {
			return resources[i].Kind < resources[j].Kind
		}
		return resources[i].Name < resources[j].Name
	})
}

func (c *Client) collectApplicationUninstallResources(ctx context.Context, scope ApplicationUninstallScope) ([]ApplicationUninstallResource, map[string]struct{}, error) {
	if c == nil || c.Clientset == nil {
		return nil, nil, fmt.Errorf("Kubernetes 客户端未初始化")
	}
	if strings.TrimSpace(scope.ApplicationName) == "" || strings.TrimSpace(scope.Namespace) == "" {
		return nil, nil, fmt.Errorf("应用卸载范围不完整")
	}
	claims := make(map[string]struct{}, len(scope.ClaimNames))
	for _, claim := range scope.ClaimNames {
		if claim = strings.TrimSpace(claim); claim != "" {
			claims[claim] = struct{}{}
		}
	}
	excludedClaims := make(map[string]struct{}, len(scope.ExcludedClaimNames))
	for _, claim := range scope.ExcludedClaimNames {
		if claim = strings.TrimSpace(claim); claim != "" {
			excludedClaims[claim] = struct{}{}
		}
	}
	resources := make([]ApplicationUninstallResource, 0, 8)
	seen := make(map[string]struct{}, 8)
	add := func(kind, namespace, name string) {
		if namespace == "" || name == "" {
			return
		}
		key := kind + "\x00" + namespace + "\x00" + name
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		resources = append(resources, ApplicationUninstallResource{Kind: kind, Namespace: namespace, Name: name})
	}
	selector := applicationUninstallSelector(scope.ApplicationName)

	deployments, err := c.Clientset.AppsV1().Deployments(scope.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, nil, fmt.Errorf("读取应用 Deployment: %w", err)
	}
	for i := range deployments.Items {
		deployment := &deployments.Items[i]
		if !ownsApplicationResource(deployment.Labels, scope.ApplicationName) {
			continue
		}
		add("Deployment", deployment.Namespace, deployment.Name)
		applicationWorkloadClaimNames(deployment.Spec.Template.Spec.Volumes, claims)
	}
	if _, exists := seen["Deployment\x00"+scope.Namespace+"\x00"+scope.ApplicationName]; !exists {
		deployment, getErr := c.Clientset.AppsV1().Deployments(scope.Namespace).Get(ctx, scope.ApplicationName, metav1.GetOptions{})
		if getErr == nil && ownsApplicationResource(deployment.Labels, scope.ApplicationName) {
			add("Deployment", deployment.Namespace, deployment.Name)
			applicationWorkloadClaimNames(deployment.Spec.Template.Spec.Volumes, claims)
		} else if getErr != nil && !apierrors.IsNotFound(getErr) {
			return nil, nil, fmt.Errorf("读取应用 Deployment: %w", getErr)
		}
	}

	statefulSets, err := c.Clientset.AppsV1().StatefulSets(scope.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, nil, fmt.Errorf("读取应用 StatefulSet: %w", err)
	}
	for i := range statefulSets.Items {
		statefulSet := &statefulSets.Items[i]
		if !ownsApplicationResource(statefulSet.Labels, scope.ApplicationName) {
			continue
		}
		add("StatefulSet", statefulSet.Namespace, statefulSet.Name)
		applicationWorkloadClaimNames(statefulSet.Spec.Template.Spec.Volumes, claims)
	}
	if _, exists := seen["StatefulSet\x00"+scope.Namespace+"\x00"+scope.ApplicationName]; !exists {
		statefulSet, getErr := c.Clientset.AppsV1().StatefulSets(scope.Namespace).Get(ctx, scope.ApplicationName, metav1.GetOptions{})
		if getErr == nil && ownsApplicationResource(statefulSet.Labels, scope.ApplicationName) {
			add("StatefulSet", statefulSet.Namespace, statefulSet.Name)
			applicationWorkloadClaimNames(statefulSet.Spec.Template.Spec.Volumes, claims)
		} else if getErr != nil && !apierrors.IsNotFound(getErr) {
			return nil, nil, fmt.Errorf("读取应用 StatefulSet: %w", getErr)
		}
	}

	services, err := c.Clientset.CoreV1().Services(scope.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, nil, fmt.Errorf("读取应用 Service: %w", err)
	}
	for i := range services.Items {
		service := &services.Items[i]
		if ownsApplicationResource(service.Labels, scope.ApplicationName) {
			add("Service", service.Namespace, service.Name)
		}
	}
	if _, exists := seen["Service\x00"+scope.Namespace+"\x00"+scope.ApplicationName]; !exists {
		service, getErr := c.Clientset.CoreV1().Services(scope.Namespace).Get(ctx, scope.ApplicationName, metav1.GetOptions{})
		if getErr == nil && ownsApplicationResource(service.Labels, scope.ApplicationName) {
			add("Service", service.Namespace, service.Name)
		} else if getErr != nil && !apierrors.IsNotFound(getErr) {
			return nil, nil, fmt.Errorf("读取应用 Service: %w", getErr)
		}
	}

	configMapName := scope.ApplicationName + "-config"
	if configMap, getErr := c.Clientset.CoreV1().ConfigMaps(scope.Namespace).Get(ctx, configMapName, metav1.GetOptions{}); getErr == nil {
		if ownsApplicationResource(configMap.Labels, scope.ApplicationName) {
			add("ConfigMap", configMap.Namespace, configMap.Name)
		}
	} else if !apierrors.IsNotFound(getErr) {
		return nil, nil, fmt.Errorf("读取应用 ConfigMap: %w", getErr)
	}

	secretName := scope.ApplicationName + "-secret"
	if secret, getErr := c.Clientset.CoreV1().Secrets(scope.Namespace).Get(ctx, secretName, metav1.GetOptions{}); getErr == nil {
		if secret.Type == corev1.SecretTypeOpaque && ownsApplicationResource(secret.Labels, scope.ApplicationName) {
			add("Secret", secret.Namespace, secret.Name)
		}
	} else if !apierrors.IsNotFound(getErr) {
		return nil, nil, fmt.Errorf("读取应用 Secret: %w", getErr)
	}

	ingressNamespaces := []string{scope.Namespace}
	if scope.IngressNamespace != "" && scope.IngressNamespace != scope.Namespace {
		ingressNamespaces = append(ingressNamespaces, scope.IngressNamespace)
	}
	for _, namespace := range ingressNamespaces {
		ingresses, listErr := c.Clientset.NetworkingV1().Ingresses(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if listErr != nil {
			return nil, nil, fmt.Errorf("读取应用 Ingress: %w", listErr)
		}
		for i := range ingresses.Items {
			ingress := &ingresses.Items[i]
			if ownsApplicationResource(ingress.Labels, scope.ApplicationName) {
				add("Ingress", ingress.Namespace, ingress.Name)
			}
		}
		key := "Ingress\x00" + namespace + "\x00" + scope.ApplicationName
		if _, exists := seen[key]; !exists {
			ingress, getErr := c.Clientset.NetworkingV1().Ingresses(namespace).Get(ctx, scope.ApplicationName, metav1.GetOptions{})
			if getErr == nil && ownsApplicationResource(ingress.Labels, scope.ApplicationName) {
				add("Ingress", ingress.Namespace, ingress.Name)
			} else if getErr != nil && !apierrors.IsNotFound(getErr) {
				return nil, nil, fmt.Errorf("读取应用 Ingress: %w", getErr)
			}
		}
	}

	if c.DynamicClient != nil || c.Config != nil {
		if dynamicClient, dynamicErr := c.dynamicClient(); dynamicErr == nil {
			certificateName := scope.ApplicationName + "-tls"
			certificate, getErr := dynamicClient.Resource(applicationCertificateGVR).Namespace(scope.Namespace).Get(ctx, certificateName, metav1.GetOptions{})
			if getErr == nil && ownsApplicationResource(certificate.GetLabels(), scope.ApplicationName) {
				add("Certificate", scope.Namespace, certificate.GetName())
			}
		}
	}
	for claim := range excludedClaims {
		delete(claims, claim)
	}
	sortUninstallResources(resources)
	return resources, claims, nil
}

func (c *Client) planApplicationUninstallPVCs(ctx context.Context, scope ApplicationUninstallScope, claims map[string]struct{}) ([]PersistentVolumeClaimInfo, error) {
	if len(claims) == 0 {
		return []PersistentVolumeClaimInfo{}, nil
	}
	names := make([]string, 0, len(claims))
	for name := range claims {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]PersistentVolumeClaimInfo, 0, len(names))
	for _, name := range names {
		info, err := c.GetPVCInfoContext(ctx, scope.Namespace, name)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("读取应用 PVC %s: %w", name, err)
		}
		if !info.Managed || info.OwnerType != "application" || info.ReadOnly {
			continue
		}
		if info.EnvironmentID != 0 && scope.EnvironmentID != 0 && info.EnvironmentID != scope.EnvironmentID {
			continue
		}
		result = append(result, *info)
	}
	return result, nil
}

func (c *Client) PlanApplicationUninstallContext(ctx context.Context, scope ApplicationUninstallScope) (*ApplicationUninstallPlan, error) {
	resources, claims, err := c.collectApplicationUninstallResources(ctx, scope)
	if err != nil {
		return nil, err
	}
	claimsList, err := c.planApplicationUninstallPVCs(ctx, scope, claims)
	if err != nil {
		return nil, err
	}
	return &ApplicationUninstallPlan{Resources: resources, PersistentVolumeClaims: claimsList}, nil
}

func (c *Client) deleteApplicationUninstallResource(ctx context.Context, resource ApplicationUninstallResource) error {
	options := metav1.DeleteOptions{}
	policy := metav1.DeletePropagationBackground
	options.PropagationPolicy = &policy
	switch resource.Kind {
	case "Ingress":
		return c.Clientset.NetworkingV1().Ingresses(resource.Namespace).Delete(ctx, resource.Name, options)
	case "Deployment":
		return c.Clientset.AppsV1().Deployments(resource.Namespace).Delete(ctx, resource.Name, options)
	case "StatefulSet":
		return c.Clientset.AppsV1().StatefulSets(resource.Namespace).Delete(ctx, resource.Name, options)
	case "Service":
		return c.Clientset.CoreV1().Services(resource.Namespace).Delete(ctx, resource.Name, options)
	case "ConfigMap":
		return c.Clientset.CoreV1().ConfigMaps(resource.Namespace).Delete(ctx, resource.Name, options)
	case "Secret":
		return c.Clientset.CoreV1().Secrets(resource.Namespace).Delete(ctx, resource.Name, options)
	case "Certificate":
		dynamicClient, err := c.dynamicClient()
		if err != nil {
			return nil
		}
		return dynamicClient.Resource(applicationCertificateGVR).Namespace(resource.Namespace).Delete(ctx, resource.Name, options)
	default:
		return fmt.Errorf("不支持卸载资源类型 %s", resource.Kind)
	}
}

func (c *Client) UninstallApplicationContext(ctx context.Context, scope ApplicationUninstallScope, cleanupData bool) (*ApplicationUninstallResult, error) {
	plan, err := c.PlanApplicationUninstallContext(ctx, scope)
	if err != nil {
		return nil, err
	}
	result := &ApplicationUninstallResult{
		DeletedResources:              make([]ApplicationUninstallResource, 0, len(plan.Resources)),
		DeletedPersistentVolumeClaims: []PersistentVolumeClaimInfo{},
	}
	for _, resource := range plan.Resources {
		if err := c.deleteApplicationUninstallResource(ctx, resource); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return result, fmt.Errorf("删除 %s %s/%s: %w", resource.Kind, resource.Namespace, resource.Name, err)
		}
		result.DeletedResources = append(result.DeletedResources, resource)
	}
	if cleanupData {
		for _, claim := range plan.PersistentVolumeClaims {
			if err := c.DeleteManagedPVCContext(ctx, claim.Namespace, claim.Name, scope.EnvironmentID); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return result, fmt.Errorf("删除数据卷 %s/%s: %w", claim.Namespace, claim.Name, err)
			}
			result.DeletedPersistentVolumeClaims = append(result.DeletedPersistentVolumeClaims, claim)
		}
	}
	return result, nil
}
