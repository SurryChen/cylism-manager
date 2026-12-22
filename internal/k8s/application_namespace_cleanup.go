package k8s

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cylism/cylism-manager/internal/model"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// CollectApplicationNamespaceLegacyResources snapshots the identities of
// resources left in the source namespace for this application.
func (c *Client) CollectApplicationNamespaceLegacyResources(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, certificates []string) ([]model.MigrationResourceIdentity, error) {
	identities := make([]model.MigrationResourceIdentity, 0, 4+len(plan.ConfigMaps)+len(plan.Secrets)+len(plan.Claims)+len(certificates))
	add := func(kind, name, uid string) {
		if name == "" {
			return
		}
		identities = append(identities, model.MigrationResourceIdentity{Kind: kind, Namespace: move.SourceNamespace, Name: name, UID: uid})
	}
	workloadKind := "Deployment"
	if plan.Kind == "statefulset" {
		workloadKind = "StatefulSet"
	}
	if obj, err := c.namespaceWorkload(ctx, move.SourceNamespace, move.Name, plan.Kind); err == nil {
		add(workloadKind, move.Name, string(obj.meta.UID))
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	if service, err := c.Clientset.CoreV1().Services(move.SourceNamespace).Get(ctx, move.Name, metav1.GetOptions{}); err == nil {
		add("Service", move.Name, string(service.UID))
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	if ingress, err := c.Clientset.NetworkingV1().Ingresses(move.SourceNamespace).Get(ctx, move.Name, metav1.GetOptions{}); err == nil {
		add("Ingress", move.Name, string(ingress.UID))
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	for _, name := range plan.ConfigMaps {
		if obj, err := c.Clientset.CoreV1().ConfigMaps(move.SourceNamespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
			add("ConfigMap", name, string(obj.UID))
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
	}
	for _, name := range plan.Secrets {
		if obj, err := c.Clientset.CoreV1().Secrets(move.SourceNamespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
			add("Secret", name, string(obj.UID))
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
	}
	for _, claim := range plan.Claims {
		if obj, err := c.Clientset.CoreV1().PersistentVolumeClaims(move.SourceNamespace).Get(ctx, claim.Name, metav1.GetOptions{}); err == nil {
			add("PersistentVolumeClaim", claim.Name, string(obj.UID))
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
	}
	if len(certificates) > 0 {
		if dynamicClient, err := c.dynamicClient(); err == nil {
			resource := dynamicClient.Resource(applicationCertificateStatusGVR).Namespace(move.SourceNamespace)
			for _, name := range certificates {
				if obj, err := resource.Get(ctx, name, metav1.GetOptions{}); err == nil {
					add("Certificate", name, string(obj.GetUID()))
				} else if !apierrors.IsNotFound(err) {
					return nil, err
				}
			}
		}
	}
	return identities, nil
}

type legacyCleanupCandidate struct {
	identity model.MigrationResourceIdentity
	labels   map[string]string
}

func legacyCleanupName(kind, name string) string { return kind + "/" + name }

func (c *Client) PlanNamespaceLegacyCleanup(ctx context.Context, move ApplicationNamespaceMove, identities []model.MigrationResourceIdentity) ([]model.MigrationCleanupItem, error) {
	items := make([]model.MigrationCleanupItem, 0, len(identities))
	for _, identity := range identities {
		item := model.MigrationCleanupItem{MigrationResourceIdentity: identity}
		candidate, found, err := c.getLegacyCleanupCandidate(ctx, move, identity)
		if err != nil {
			item.Action, item.Reason = "skip", "读取资源失败: "+err.Error()
			items = append(items, item)
			continue
		}
		if !found {
			item.Action, item.Reason = "skip", "资源已不存在"
			items = append(items, item)
			continue
		}
		if string(candidate.identity.UID) != "" && candidate.identity.UID != identity.UID {
			item.Action, item.Reason = "skip", "资源 UID 已变更"
			items = append(items, item)
			continue
		}
		if reason := c.legacyResourceSkipReason(ctx, move, identity, candidate.labels); reason != "" {
			item.Action, item.Reason = "skip", reason
			items = append(items, item)
			continue
		}
		item.Action = "delete"
		items = append(items, item)
	}
	return items, nil
}

func (c *Client) ApplyNamespaceLegacyCleanup(ctx context.Context, move ApplicationNamespaceMove, items []model.MigrationCleanupItem) []model.MigrationCleanupItem {
	result := make([]model.MigrationCleanupItem, 0, len(items))
	for _, item := range items {
		out := item
		if item.Action != "delete" {
			result = append(result, out)
			continue
		}
		candidate, found, err := c.getLegacyCleanupCandidate(ctx, move, item.MigrationResourceIdentity)
		if err != nil {
			out.Action, out.Reason = "failed", err.Error()
			result = append(result, out)
			continue
		}
		if !found {
			out.Action, out.Reason = "skip", "资源已不存在"
			result = append(result, out)
			continue
		}
		if candidate.identity.UID != item.UID {
			out.Action, out.Reason = "skip", "资源 UID 已变更"
			result = append(result, out)
			continue
		}
		if reason := c.legacyResourceSkipReason(ctx, move, item.MigrationResourceIdentity, candidate.labels); reason != "" {
			out.Action, out.Reason = "skip", reason
			result = append(result, out)
			continue
		}
		if err := c.deleteLegacyCleanupCandidate(ctx, move, item.MigrationResourceIdentity); err != nil {
			out.Action, out.Reason = "failed", err.Error()
			result = append(result, out)
			continue
		}
		out.Action, out.Reason = "deleted", ""
		result = append(result, out)
	}
	return result
}

func (c *Client) getLegacyCleanupCandidate(ctx context.Context, move ApplicationNamespaceMove, identity model.MigrationResourceIdentity) (legacyCleanupCandidate, bool, error) {
	candidate := legacyCleanupCandidate{identity: identity}
	if identity.Namespace != move.SourceNamespace || identity.Name == "" {
		return candidate, false, nil
	}
	switch identity.Kind {
	case "Deployment", "StatefulSet":
		kind := strings.ToLower(identity.Kind)
		if identity.Kind == "Deployment" {
			kind = "deployment"
		}
		workload, err := c.namespaceWorkload(ctx, move.SourceNamespace, identity.Name, kind)
		if apierrors.IsNotFound(err) {
			return candidate, false, nil
		}
		if err != nil {
			return candidate, false, err
		}
		candidate.identity.UID, candidate.labels = string(workload.meta.UID), workload.meta.Labels
		return candidate, true, nil
	case "Service":
		obj, err := c.Clientset.CoreV1().Services(move.SourceNamespace).Get(ctx, identity.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return candidate, false, nil
			}
			return candidate, false, err
		}
		candidate.identity.UID, candidate.labels = string(obj.UID), obj.Labels
		return candidate, true, nil
	case "Ingress":
		obj, err := c.Clientset.NetworkingV1().Ingresses(move.SourceNamespace).Get(ctx, identity.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return candidate, false, nil
			}
			return candidate, false, err
		}
		candidate.identity.UID, candidate.labels = string(obj.UID), obj.Labels
		return candidate, true, nil
	case "ConfigMap":
		obj, err := c.Clientset.CoreV1().ConfigMaps(move.SourceNamespace).Get(ctx, identity.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return candidate, false, nil
			}
			return candidate, false, err
		}
		candidate.identity.UID, candidate.labels = string(obj.UID), obj.Labels
		return candidate, true, nil
	case "Secret":
		obj, err := c.Clientset.CoreV1().Secrets(move.SourceNamespace).Get(ctx, identity.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return candidate, false, nil
			}
			return candidate, false, err
		}
		candidate.identity.UID, candidate.labels = string(obj.UID), obj.Labels
		return candidate, true, nil
	case "PersistentVolumeClaim":
		obj, err := c.Clientset.CoreV1().PersistentVolumeClaims(move.SourceNamespace).Get(ctx, identity.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return candidate, false, nil
			}
			return candidate, false, err
		}
		candidate.identity.UID, candidate.labels = string(obj.UID), obj.Labels
		return candidate, true, nil
	case "Certificate":
		dynamicClient, err := c.dynamicClient()
		if err != nil {
			return candidate, false, err
		}
		obj, err := dynamicClient.Resource(applicationCertificateStatusGVR).Namespace(move.SourceNamespace).Get(ctx, identity.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return candidate, false, nil
			}
			return candidate, false, err
		}
		candidate.identity.UID, candidate.labels = string(obj.GetUID()), obj.GetLabels()
		return candidate, true, nil
	}
	return candidate, false, fmt.Errorf("不支持的资源类型 %s", identity.Kind)
}

func (c *Client) legacyResourceSkipReason(ctx context.Context, move ApplicationNamespaceMove, identity model.MigrationResourceIdentity, labels map[string]string) string {
	if identity.Kind == "Certificate" {
		if managedBy := labels[ManagedByLabel]; managedBy != "" && managedBy != ManagedByValue {
			return "资源不由当前平台管理"
		}
		return c.legacyCertificateStillUsed(ctx, move, identity)
	}
	if ensureApplicationManaged(labels) != nil {
		return "资源不由当前平台管理"
	}
	switch identity.Kind {
	case "Deployment", "StatefulSet":
		if identity.Name != move.Name {
			return "不是该应用的源工作负载"
		}
	case "Service", "Ingress":
		if identity.Name != move.Name {
			return "不是该应用的源资源"
		}
	case "ConfigMap", "Secret":
		return c.legacyConfigStillUsed(ctx, move, identity)
	}
	return ""
}

func (c *Client) legacyConfigStillUsed(ctx context.Context, move ApplicationNamespaceMove, identity model.MigrationResourceIdentity) string {
	deployments, err := c.Clientset.AppsV1().Deployments(move.SourceNamespace).List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, item := range deployments.Items {
			if item.Name == move.Name {
				continue
			}
			configs, secrets := namespaceMoveReferences(item.Spec.Template.Spec)
			if legacyReferenced(identity, configs, secrets) {
				return "仍被工作负载 " + item.Name + " 引用"
			}
		}
	}
	statefulSets, err := c.Clientset.AppsV1().StatefulSets(move.SourceNamespace).List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, item := range statefulSets.Items {
			if item.Name == move.Name {
				continue
			}
			configs, secrets := namespaceMoveReferences(item.Spec.Template.Spec)
			if legacyReferenced(identity, configs, secrets) {
				return "仍被工作负载 " + item.Name + " 引用"
			}
		}
	}
	if identity.Kind == "Secret" {
		ingresses, err := c.Clientset.NetworkingV1().Ingresses(move.SourceNamespace).List(ctx, metav1.ListOptions{})
		if err == nil {
			for _, ingress := range ingresses.Items {
				if ingress.Name == move.Name {
					continue
				}
				for _, tls := range ingress.Spec.TLS {
					if tls.SecretName == identity.Name {
						return "仍被入口 " + ingress.Name + " 使用"
					}
				}
			}
		}
	}
	return ""
}

func legacyReferenced(identity model.MigrationResourceIdentity, configs, secrets []string) bool {
	switch identity.Kind {
	case "ConfigMap":
		return slices.Contains(configs, identity.Name)
	case "Secret":
		return slices.Contains(secrets, identity.Name)
	}
	return false
}

func (c *Client) legacyCertificateStillUsed(ctx context.Context, move ApplicationNamespaceMove, identity model.MigrationResourceIdentity) string {
	dynamicClient, err := c.dynamicClient()
	if err != nil {
		return ""
	}
	obj, err := dynamicClient.Resource(applicationCertificateStatusGVR).Namespace(move.SourceNamespace).Get(ctx, identity.Name, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	secretName, _, _ := unstructured.NestedString(obj.Object, "spec", "secretName")
	if secretName == "" {
		return ""
	}
	ingresses, err := c.Clientset.NetworkingV1().Ingresses(move.SourceNamespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	for _, ingress := range ingresses.Items {
		if ingress.Name == move.Name {
			continue
		}
		for _, tls := range ingress.Spec.TLS {
			if tls.SecretName == secretName {
				return "证书仍被入口 " + ingress.Name + " 使用"
			}
		}
	}
	return ""
}

func (c *Client) deleteLegacyCleanupCandidate(ctx context.Context, move ApplicationNamespaceMove, identity model.MigrationResourceIdentity) error {
	uid := types.UID(identity.UID)
	options := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}
	namespace := move.SourceNamespace
	var err error
	switch identity.Kind {
	case "Deployment":
		err = c.Clientset.AppsV1().Deployments(namespace).Delete(ctx, identity.Name, options)
	case "StatefulSet":
		err = c.Clientset.AppsV1().StatefulSets(namespace).Delete(ctx, identity.Name, options)
	case "Service":
		err = c.Clientset.CoreV1().Services(namespace).Delete(ctx, identity.Name, options)
	case "Ingress":
		err = c.Clientset.NetworkingV1().Ingresses(namespace).Delete(ctx, identity.Name, options)
	case "ConfigMap":
		err = c.Clientset.CoreV1().ConfigMaps(namespace).Delete(ctx, identity.Name, options)
	case "Secret":
		err = c.Clientset.CoreV1().Secrets(namespace).Delete(ctx, identity.Name, options)
	case "PersistentVolumeClaim":
		err = c.Clientset.CoreV1().PersistentVolumeClaims(namespace).Delete(ctx, identity.Name, options)
	case "Certificate":
		dynamicClient, clientErr := c.dynamicClient()
		if clientErr != nil {
			return clientErr
		}
		err = dynamicClient.Resource(applicationCertificateStatusGVR).Namespace(namespace).Delete(ctx, identity.Name, options)
	default:
		return fmt.Errorf("不支持的资源类型 %s", identity.Kind)
	}
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
