package k8s

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestTraefikCutoverConfigurationRetainsLiveValuesAndWaitsForRollout(t *testing.T) {
	ctx := t.Context()
	replicas := int32(2)
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "traefik", Namespace: "kube-system", Generation: 1},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "traefik"}}},
		}},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 1, Replicas: 2, UpdatedReplicas: 2, ReadyReplicas: 2, AvailableReplicas: 2},
	}
	chart := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "helm.cattle.io/v1", "kind": "HelmChart",
		"metadata": map[string]any{"name": "traefik", "namespace": "kube-system"},
	}}
	config := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "helm.cattle.io/v1", "kind": "HelmChartConfig",
		"metadata": map[string]any{"name": "traefik", "namespace": "kube-system", "annotations": map[string]any{"example.com/owner": "operator"}},
		"spec": map[string]any{
			"valuesContent": "deployment:\n  replicas: 2\nproviders:\n  kubernetesIngress:\n    publishedService:\n      enabled: true\nadditionalArguments:\n  - --entryPoints.web.transport.respondingTimeouts.readTimeout=30m\n  - --providers.kubernetesingress.allowExternalNameServices=false\n",
			"failurePolicy": "abort",
		},
	}}
	client := &Client{Clientset: k8sfake.NewSimpleClientset(deployment), DynamicClient: dynamicfake.NewSimpleDynamicClient(helmChartConfigScheme(), chart, config)}
	state, err := client.GetTraefikCutoverStatus(ctx)
	if err != nil || !state.CanEnable || state.Configured || state.Ready || state.Revision == "" {
		t.Fatalf("unexpected initial gateway state: %+v %v", state, err)
	}
	// The chart changed after the user's precheck.
	current, err := client.GetHelmChartConfig(ctx, "kube-system", "traefik")
	if err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(current.Object, "modified", "metadata", "annotations", "example.com/owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.DynamicClient.Resource(helmChartConfigGVR).Namespace("kube-system").Update(ctx, current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.EnableTraefikCutover(ctx, state.Revision); err == nil {
		t.Fatal("accepted a stale revision")
	}
	state, err = client.GetTraefikCutoverStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state, err = client.EnableTraefikCutover(ctx, state.Revision)
	if err != nil || !state.Configured || state.Ready || state.CanEnable {
		t.Fatalf("expected configured but not yet ready: %+v %v", state, err)
	}
	current, err = client.GetHelmChartConfig(ctx, "kube-system", "traefik")
	if err != nil {
		t.Fatal(err)
	}
	values, err := traefikValues(current)
	if err != nil {
		t.Fatal(err)
	}
	published, _, _ := unstructured.NestedBool(values, "providers", "kubernetesIngress", "publishedService", "enabled")
	args, _, _ := unstructured.NestedStringSlice(values, "additionalArguments")
	policy, _, _ := unstructured.NestedString(current.Object, "spec", "failurePolicy")
	if !published || !traefikCutoverConfigured(values) || len(args) != 1 || !strings.Contains(args[0], "readTimeout=30m") ||
		policy != "abort" || current.GetAnnotations()["example.com/owner"] != "modified" {
		t.Fatalf("unrelated live Helm configuration was changed")
	}
	if _, err := client.EnableTraefikCutover(ctx, state.Revision); err != nil {
		t.Fatalf("repeated enable must be idempotent: %v", err)
	}
	deployment.Spec.Template.Spec.Containers[0].Args = []string{"--providers.kubernetesingress.allowExternalNameServices=true"}
	deployment.Generation = 2
	deployment.Status.ObservedGeneration = 2
	deployment.Status.UpdatedReplicas = 1
	if _, err := client.Clientset.AppsV1().Deployments("kube-system").Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := client.CheckApplicationEnvironmentCopyGateway(ctx); err == nil {
		t.Fatal("cutover was allowed before all gateway replicas were updated")
	}
	deployment.Status.UpdatedReplicas = 2
	if _, err := client.Clientset.AppsV1().Deployments("kube-system").Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	state, err = client.GetTraefikCutoverStatus(ctx)
	if err != nil || !state.Ready {
		t.Fatalf("fully rolled out gateway did not become ready: %+v %v", state, err)
	}
	if err := client.ApplyHelmChartConfig(ctx, "kube-system", "traefik", "replicas: 3\n"); err != nil {
		t.Fatal(err)
	}
	current, err = client.GetHelmChartConfig(ctx, "kube-system", "traefik")
	if err != nil {
		t.Fatal(err)
	}
	values, err = traefikValues(current)
	if err != nil || !traefikCutoverConfigured(values) {
		t.Fatalf("ordinary component save removed cutover support: %v", err)
	}
	bridge := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: ApplicationCutoverServiceName("account"), Namespace: "testing",
		Labels: map[string]string{ManagedByLabel: ManagedByValue}, Annotations: map[string]string{applicationMoveAnnotation: "1"}},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName}}
	if _, err := client.Clientset.CoreV1().Services(bridge.Namespace).Create(ctx, bridge, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteHelmChartConfig(ctx, "kube-system", "traefik"); err == nil {
		t.Fatal("allowed restoring Traefik defaults with an existing cutover bridge")
	}
}

func TestTraefikCutoverChecksExistingExternalNameRoutes(t *testing.T) {
	ctx := t.Context()
	client := &Client{Clientset: k8sfake.NewSimpleClientset(
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "existing"}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName}},
		&networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "existing"}, Spec: networkingv1.IngressSpec{
			DefaultBackend: &networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "existing"}},
		}},
	)}
	if err := client.checkTraefikExternalNameRoutes(ctx); err == nil || !strings.Contains(err.Error(), "apps/existing") {
		t.Fatalf("existing affected route not reported: %v", err)
	}
}
