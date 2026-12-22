package k8s

import (
	"context"
	"testing"

	"github.com/cylism/cylism-manager/internal/model"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestNamespaceMoveReferencesIncludesProjectedSources(t *testing.T) {
	configs, secrets := namespaceMoveReferences(corev1.PodSpec{
		Volumes: []corev1.Volume{{Name: "projected", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
			{ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "app-config"}}},
			{Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "app-secret"}}},
		}}}}},
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "registry-pull"}},
	})
	if len(configs) != 1 || configs[0] != "app-config" {
		t.Fatalf("projected configmap not collected: %v", configs)
	}
	if len(secrets) != 2 || secrets[0] != "app-secret" || secrets[1] != "registry-pull" {
		t.Fatalf("projected secret or pull secret not collected: %v", secrets)
	}
}

func TestPlanAndApplyNamespaceLegacyCleanup(t *testing.T) {
	labels := map[string]string{ManagedByLabel: ManagedByValue}
	const sourceNS = "old"
	deployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: sourceNS, Name: "account", UID: "dep-uid", Labels: labels}}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: sourceNS, Name: "account", UID: "svc-uid", Labels: labels}}
	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: sourceNS, Name: "account-config", UID: "cm-uid", Labels: labels}, Data: map[string]string{"k": "v"}}
	sharedSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: sourceNS, Name: "shared-secret", UID: "sec-uid", Labels: labels}, Data: map[string][]byte{"k": []byte("v")}}
	other := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: sourceNS, Name: "other", UID: "other-uid", Labels: labels},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "other", EnvFrom: []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "shared-secret"}}}},
		}}}}}}
	client := &Client{Clientset: fake.NewSimpleClientset(deployment, service, configMap, sharedSecret, other)}
	move := ApplicationNamespaceMove{Name: "account", SourceNamespace: sourceNS, TargetNamespace: "new"}
	identities := []model.MigrationResourceIdentity{
		{Kind: "Deployment", Namespace: sourceNS, Name: "account", UID: "dep-uid"},
		{Kind: "Service", Namespace: sourceNS, Name: "account", UID: "svc-uid"},
		{Kind: "ConfigMap", Namespace: sourceNS, Name: "account-config", UID: "cm-uid"},
		{Kind: "Secret", Namespace: sourceNS, Name: "shared-secret", UID: "sec-uid"},
		{Kind: "Ingress", Namespace: sourceNS, Name: "deleted", UID: "gone"},
	}
	items, err := client.PlanNamespaceLegacyCleanup(context.Background(), move, identities)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]string{}
	for _, item := range items {
		actions[item.Kind] = item.Action
		if item.Kind == "Secret" && item.Action != "skip" {
			t.Fatalf("shared secret must be skipped: %+v", item)
		}
		if item.Kind == "Ingress" && item.Action != "skip" {
			t.Fatalf("missing resource must be skipped: %+v", item)
		}
	}
	for _, kind := range []string{"Deployment", "Service", "ConfigMap"} {
		if actions[kind] != "delete" {
			t.Fatalf("%s should be deletable: %v", kind, items)
		}
	}
	results := client.ApplyNamespaceLegacyCleanup(context.Background(), move, items)
	deleted := map[string]bool{}
	for _, item := range results {
		if item.Action == "deleted" {
			deleted[item.Kind] = true
		}
	}
	for _, kind := range []string{"Deployment", "Service", "ConfigMap"} {
		if !deleted[kind] {
			t.Fatalf("%s was not deleted: %+v", kind, results)
		}
	}
	if _, err := client.Clientset.CoreV1().Secrets(sourceNS).Get(context.Background(), "shared-secret", metav1.GetOptions{}); err != nil {
		t.Fatalf("shared secret should remain: %v", err)
	}
}

func TestCheckApplicationNamespaceParallelRequiresStatelessDeployment(t *testing.T) {
	ctx := context.Background()
	move := ApplicationNamespaceMove{ApplicationID: 1, Name: "account", SourceNamespace: "old", TargetNamespace: "new",
		SourceProjectID: 3, SourceEnvironmentID: 5, TargetProjectID: 4, TargetEnvironmentID: 6, SourceSequence: 2}
	labels := map[string]string{ManagedByLabel: ManagedByValue, "app.kubernetes.io/part-of": "project-3", "app": "account", "cylism.io/release": "2"}
	replicas := int32(1)
	digest := "registry.example.com/account@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	ready := true
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "old", Name: "account", UID: "dep", Labels: labels},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "account"}},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name: "account", Image: "registry.example.com/account:latest", ReadinessProbe: &corev1.Probe{},
			}}}}},
		Status: appsv1.DeploymentStatus{UpdatedReplicas: 1, AvailableReplicas: 1, ObservedGeneration: 1},
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "old", Name: "account", UID: "svc", Labels: labels},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, Selector: map[string]string{"app": "account"}}}
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Namespace: "old", Name: "account-rs", UID: "rs",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "account", UID: "dep", Controller: &ready}},
	}}
	podLabels := map[string]string{}
	for k, v := range labels {
		podLabels[k] = v
	}
	podLabels["app"] = "account"
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "old", Name: "account-pod", Labels: podLabels, OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "account-rs", UID: "rs", Controller: &ready}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "account", Ready: true, ImageID: digest}}}}
	client := &Client{Clientset: fake.NewSimpleClientset(deployment, rs, service, pod)}
	plan, err := client.PlanApplicationNamespaceMaintenance(ctx, move, "deployment")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckApplicationNamespaceParallel(ctx, move, plan); err != nil {
		t.Fatalf("eligible deployment rejected: %v", err)
	}
	statefulPlan := *plan
	statefulPlan.Kind = "statefulset"
	if err := client.CheckApplicationNamespaceParallel(ctx, move, &statefulPlan); err == nil {
		t.Fatal("statefulset should not be eligible for parallel mode")
	}
}
