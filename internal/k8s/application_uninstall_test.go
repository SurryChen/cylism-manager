package k8s

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func managedApplicationTestLabels(name string, environmentID int) map[string]string {
	labels := map[string]string{
		ManagedByLabel:           ManagedByValue,
		"app.kubernetes.io/name": name,
	}
	if environmentID != 0 {
		labels[EnvironmentLabel] = EnvironmentLabelValue(uint(environmentID))
	}
	return labels
}

func TestApplicationUninstallRemovesManagedResourcesAndOptionalPVC(t *testing.T) {
	const namespace = "project-grafana-production"
	labels := managedApplicationTestLabels("grafana", 5)
	replicas := int32(1)
	client := &Client{Clientset: k8sfake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "grafana", Namespace: namespace, Labels: labels},
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
				Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Volumes: []corev1.Volume{{
					Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "grafana-data"}},
				}}}},
			},
		},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "grafana", Namespace: namespace, Labels: labels}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "grafana-config", Namespace: namespace, Labels: labels}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "grafana-secret", Namespace: namespace, Labels: labels}, Type: corev1.SecretTypeOpaque},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cylism-regcred-1", Namespace: namespace, Labels: labels}, Type: corev1.SecretTypeDockerConfigJson},
		&networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "grafana", Namespace: namespace, Labels: labels}},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "grafana-data", Namespace: namespace, Labels: labels},
			Spec:       corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}},
			Status: corev1.PersistentVolumeClaimStatus{
				Phase:    corev1.ClaimBound,
				Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
			},
		},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: namespace, Labels: managedApplicationTestLabels("other", 5)}},
	)}
	ctx := context.Background()
	scope := ApplicationUninstallScope{
		ApplicationName: "grafana", Namespace: namespace, EnvironmentID: 5,
		ClaimNames: []string{"grafana-data"},
	}
	plan, err := client.PlanApplicationUninstallContext(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Resources) != 5 {
		t.Fatalf("plan resources = %#v", plan.Resources)
	}
	if len(plan.PersistentVolumeClaims) != 1 || plan.PersistentVolumeClaims[0].Name != "grafana-data" {
		t.Fatalf("plan PVCs = %#v", plan.PersistentVolumeClaims)
	}

	result, err := client.UninstallApplicationContext(ctx, scope, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.DeletedResources) != 5 || len(result.DeletedPersistentVolumeClaims) != 0 {
		t.Fatalf("unexpected uninstall result: %#v", result)
	}
	for name, check := range map[string]func() error{
		"deployment": func() error {
			_, err := client.Clientset.AppsV1().Deployments(namespace).Get(ctx, "grafana", metav1.GetOptions{})
			return err
		},
		"service": func() error {
			_, err := client.Clientset.CoreV1().Services(namespace).Get(ctx, "grafana", metav1.GetOptions{})
			return err
		},
		"configmap": func() error {
			_, err := client.Clientset.CoreV1().ConfigMaps(namespace).Get(ctx, "grafana-config", metav1.GetOptions{})
			return err
		},
		"secret": func() error {
			_, err := client.Clientset.CoreV1().Secrets(namespace).Get(ctx, "grafana-secret", metav1.GetOptions{})
			return err
		},
		"ingress": func() error {
			_, err := client.Clientset.NetworkingV1().Ingresses(namespace).Get(ctx, "grafana", metav1.GetOptions{})
			return err
		},
	} {
		if err := check(); !apierrors.IsNotFound(err) {
			t.Fatalf("%s should be deleted, got %v", name, err)
		}
	}
	if _, err := client.Clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, "grafana-data", metav1.GetOptions{}); err != nil {
		t.Fatalf("PVC must be retained by default: %v", err)
	}
	if _, err := client.Clientset.CoreV1().Secrets(namespace).Get(ctx, "cylism-regcred-1", metav1.GetOptions{}); err != nil {
		t.Fatalf("shared image pull secret must remain: %v", err)
	}
	if _, err := client.Clientset.AppsV1().Deployments(namespace).Get(ctx, "other", metav1.GetOptions{}); err != nil {
		t.Fatalf("another application must remain: %v", err)
	}

	cleanup, err := client.UninstallApplicationContext(ctx, scope, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cleanup.DeletedPersistentVolumeClaims) != 1 || cleanup.DeletedPersistentVolumeClaims[0].Name != "grafana-data" {
		t.Fatalf("cleanup result = %#v", cleanup)
	}
	if _, err := client.Clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, "grafana-data", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("PVC should be deleted with explicit cleanup, got %v", err)
	}
}

func TestApplicationUninstallDoesNotDeleteUnmanagedResources(t *testing.T) {
	client := &Client{Clientset: k8sfake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "legacy", Namespace: "apps", Labels: map[string]string{"owner": "external"}}},
	)}
	result, err := client.UninstallApplicationContext(context.Background(), ApplicationUninstallScope{ApplicationName: "legacy", Namespace: "apps", EnvironmentID: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.DeletedResources) != 0 {
		t.Fatalf("unmanaged resources were deleted: %#v", result.DeletedResources)
	}
	if _, err := client.Clientset.AppsV1().Deployments("apps").Get(context.Background(), "legacy", metav1.GetOptions{}); err != nil {
		t.Fatalf("unmanaged deployment was removed: %v", err)
	}
}

func TestApplicationUninstallExcludesClaimsUsedByOtherApplications(t *testing.T) {
	const namespace = "apps"
	labels := managedApplicationTestLabels("grafana", 5)
	client := &Client{Clientset: k8sfake.NewSimpleClientset(
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "shared-data", Namespace: namespace, Labels: labels},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
	)}
	scope := ApplicationUninstallScope{
		ApplicationName: "grafana", Namespace: namespace, EnvironmentID: 5,
		ClaimNames: []string{"shared-data"}, ExcludedClaimNames: []string{"shared-data"},
	}
	plan, err := client.PlanApplicationUninstallContext(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.PersistentVolumeClaims) != 0 {
		t.Fatalf("shared claim must not be cleanup eligible: %#v", plan.PersistentVolumeClaims)
	}
	if _, err := client.UninstallApplicationContext(context.Background(), scope, true); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Clientset.CoreV1().PersistentVolumeClaims(namespace).Get(context.Background(), "shared-data", metav1.GetOptions{}); err != nil {
		t.Fatalf("shared PVC must be retained: %v", err)
	}
}
