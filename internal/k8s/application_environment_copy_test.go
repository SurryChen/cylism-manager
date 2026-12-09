package k8s

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestApplicationEnvironmentCopyKeepsSourceLiveAndRetriesCutover(t *testing.T) {
	ctx := t.Context()
	move := ApplicationNamespaceMove{Name: "account", SourceSequence: 2, SourceProjectID: 1, TargetProjectID: 1,
		SourceEnvironmentID: 2, TargetEnvironmentID: 3, SourceNamespace: "testing", TargetNamespace: "production"}
	labels := map[string]string{ManagedByLabel: ManagedByValue, "app.kubernetes.io/part-of": "project-1",
		"app.kubernetes.io/name": move.Name, "cylism.io/release": "2"}
	selector := map[string]string{"app.kubernetes.io/name": move.Name}
	replicas, yes := int32(1), true
	digest := "registry.example.com/account@sha256:" + strings.Repeat("a", 64)
	source := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "testing", Name: move.Name, UID: "source-deployment", Labels: labels},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: move.Name, Image: "registry.example.com/account:latest",
					ReadinessProbe: &corev1.Probe{}, EnvFrom: []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: "account-secret"},
					}}}}}}}},
		Status: appsv1.DeploymentStatus{UpdatedReplicas: 1, AvailableReplicas: 1}}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "testing", Name: move.Name, UID: "source-service", Labels: labels},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.43.1.10", Selector: selector,
			Ports: []corev1.ServicePort{{Name: "http", Port: 80, Protocol: corev1.ProtocolTCP}}}}
	newReplicaSet := func(deployment *appsv1.Deployment) *appsv1.ReplicaSet {
		return &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: move.Name, Namespace: deployment.Namespace,
			UID: types.UID(deployment.Namespace + "-replicaset"), OwnerReferences: []metav1.OwnerReference{{
				Kind: "Deployment", Name: move.Name, UID: deployment.UID, Controller: &yes,
			}}}}
	}
	newPod := func(rs *appsv1.ReplicaSet) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: move.Name, Namespace: rs.Namespace, Labels: labels,
			UID: types.UID(rs.Namespace + "-pod"), OwnerReferences: []metav1.OwnerReference{{
				Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &yes,
			}}},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: move.Name, ImageID: digest, Ready: true}}}}
	}
	newSlice := func(svc *corev1.Service, pod *corev1.Pod) *discoveryv1.EndpointSlice {
		return &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: svc.Name, Namespace: svc.Namespace,
			Labels: map[string]string{discoveryv1.LabelServiceName: svc.Name}, OwnerReferences: []metav1.OwnerReference{{
				Kind: "Service", Name: svc.Name, UID: svc.UID, Controller: &yes,
			}}},
			Endpoints: []discoveryv1.Endpoint{{Conditions: discoveryv1.EndpointConditions{Ready: &yes},
				TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: pod.Namespace, UID: pod.UID}}}}
	}
	pathType, className := networkingv1.PathTypePrefix, "traefik"
	class := &networkingv1.IngressClass{ObjectMeta: metav1.ObjectMeta{Name: className}, Spec: networkingv1.IngressClassSpec{Controller: "traefik.io/ingress-controller"}}
	route := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: move.Name, Namespace: "testing", UID: "public-ingress", Labels: labels},
		Spec: networkingv1.IngressSpec{IngressClassName: &className, Rules: []networkingv1.IngressRule{{Host: "account.example.com",
			IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
				Paths: []networkingv1.HTTPIngressPath{{Path: "/", PathType: &pathType, Backend: networkingv1.IngressBackend{
					Service: &networkingv1.IngressServiceBackend{Name: move.Name, Port: networkingv1.ServiceBackendPort{Number: 80}},
				}}},
			}},
		}}}}
	gateway := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: className},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: className,
		}}}}}, Status: appsv1.DeploymentStatus{Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "account-secret", Namespace: "testing", UID: "source-secret"},
		Type: corev1.SecretTypeOpaque, Data: map[string][]byte{"token": []byte("test-token")}}
	rs := newReplicaSet(source)
	pod := newPod(rs)
	certificate := environmentCopyTestCertificate(t, "account.example.com")
	route.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"account.example.com"}, SecretName: certificate.Name}}
	clientset := fake.NewSimpleClientset(source, rs, pod, service, newSlice(service, pod), secret, certificate, route, class, gateway)
	client := &Client{Clientset: clientset}
	plan, err := client.PlanApplicationNamespaceMaintenance(ctx, move, "deployment")
	if err != nil {
		t.Fatal(err)
	}
	// Existing parallel checkpoints only contain dependencies used by the Pod.
	workload, err := client.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
	if err != nil {
		t.Fatal(err)
	}
	plan.ConfigMaps, plan.Secrets = namespaceMoveReferences(workload.template.Spec)
	_, plan.Dependencies, err = client.namespaceMoveDependencies(ctx, move, workload, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckApplicationEnvironmentCopyGateway(ctx); err == nil {
		t.Fatal("gateway should block cutover before ExternalName is enabled")
	}
	patchAttempts := 0
	clientset.PrependReactor("patch", "deployments", func(action ktesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() != "production" {
			return false, nil, nil
		}
		patchAttempts++
		if patchAttempts == 1 {
			resource := appsv1.SchemeGroupVersion.WithResource("deployments")
			obj, err := clientset.Tracker().Get(resource, "production", move.Name)
			if err != nil {
				return true, nil, err
			}
			deployment := obj.(*appsv1.Deployment).DeepCopy()
			deployment.ResourceVersion = "2"
			deployment.Status.ObservedGeneration = 1
			if err := clientset.Tracker().Update(resource, deployment, "production"); err != nil {
				return true, nil, err
			}
			return true, nil, apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, move.Name, fmt.Errorf("controller updated status"))
		}
		var patch struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(action.(ktesting.PatchAction).GetPatch(), &patch); err != nil {
			return true, nil, err
		}
		if patch.Metadata.ResourceVersion != "2" {
			return true, nil, fmt.Errorf("retry used stale resource version %q", patch.Metadata.ResourceVersion)
		}
		return false, nil, nil
	})
	status, err := client.StageApplicationEnvironmentCopy(ctx, move, plan, "17", true)
	if err != nil || !status.Prepared || status.Ready {
		t.Fatalf("staged status = %+v, %v", status, err)
	}
	if patchAttempts != 2 {
		t.Fatalf("expected a conflict retry, got %d patch attempts", patchAttempts)
	}
	target, err := clientset.AppsV1().Deployments("production").Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil || target.Spec.Template.Spec.Containers[0].Image != digest {
		t.Fatalf("target image not pinned: %v", err)
	}
	copiedSecret, err := clientset.CoreV1().Secrets("production").Get(ctx, secret.Name, metav1.GetOptions{})
	if err != nil || string(copiedSecret.Data["token"]) != "test-token" {
		t.Fatalf("secret not copied correctly: %v", err)
	}
	target.UID, target.Status.AvailableReplicas = "target-deployment", 1
	if _, err := clientset.AppsV1().Deployments("production").Update(ctx, target, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	targetService, err := clientset.CoreV1().Services("production").Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	targetService.UID, targetService.Spec.ClusterIP = "target-service", "10.43.1.11"
	if _, err := clientset.CoreV1().Services("production").Update(ctx, targetService, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	rs = newReplicaSet(target)
	pod = newPod(rs)
	if _, err := clientset.AppsV1().ReplicaSets("production").Create(ctx, rs, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := clientset.CoreV1().Pods("production").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if status, err := client.StageApplicationEnvironmentCopy(ctx, move, plan, "17", false); err != nil || status.Ready {
		t.Fatalf("ready without Service endpoints: %+v, %v", status, err)
	}
	if _, err := clientset.DiscoveryV1().EndpointSlices("production").Create(ctx, newSlice(targetService, pod), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if status, err := client.StageApplicationEnvironmentCopy(ctx, move, plan, "17", false); err != nil || !status.Ready {
		t.Fatalf("target not ready: %+v, %v", status, err)
	}
	if atTarget, err := client.RouteApplicationEnvironmentCopy(ctx, move, plan, "17", "switch"); err == nil || atTarget {
		t.Fatalf("cutover allowed without a staged ingress: atTarget = %v, %v", atTarget, err)
	}
	createAttempts := 0
	clientset.PrependReactor("create", "ingresses", func(action ktesting.Action) (bool, runtime.Object, error) {
		createAttempts++
		switch createAttempts {
		case 1:
			return true, nil, fmt.Errorf("admission rejected two ingresses for this host")
		case 2:
			// This client-go fake treats dry-run as a normal create.
			return true, action.(ktesting.CreateAction).GetObject(), nil
		}
		return false, nil, nil
	})
	if status, err := client.PrepareApplicationEnvironmentCopyRoute(ctx, move, plan, "17", true); err == nil || status.Prepared {
		t.Fatalf("expected admission failure: %+v, %v", status, err)
	}
	ingresses := clientset.NetworkingV1().Ingresses("testing")
	current, err := ingresses.Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil || current.UID != route.UID {
		t.Fatalf("rejected dry run disturbed original ingress: %v", err)
	}
	targetIngresses := clientset.NetworkingV1().Ingresses("production")
	for range 2 {
		if status, err := client.PrepareApplicationEnvironmentCopyRoute(ctx, move, plan, "17", true); err != nil || !status.Prepared || status.Legacy {
			t.Fatalf("stage target ingress: %+v, %v", status, err)
		}
	}
	standby, err := targetIngresses.Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil || standby.Annotations[environmentCopyPriorityAnnotation] != "1" ||
		standby.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name != move.Name {
		t.Fatalf("expected a low-priority ingress using the local Service: %v", err)
	}
	preparedTLS, err := clientset.CoreV1().Secrets("production").Get(ctx, certificate.Name, metav1.GetOptions{})
	if err != nil || validateEnvironmentCopyTLSSecret(preparedTLS, []string{"account.example.com"}) != nil {
		t.Fatalf("target TLS was not prepared: %v", err)
	}
	for _, action := range []string{"switch", "switch", "verify"} {
		if switched, err := client.RouteApplicationEnvironmentCopy(ctx, move, plan, "17", action); err != nil || !switched {
			t.Fatalf("%s: switched = %v, %v", action, switched, err)
		}
	}
	current, err = ingresses.Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil || current.UID != route.UID || current.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name != move.Name {
		t.Fatalf("switch modified the original ingress: %v", err)
	}
	if _, err := clientset.CoreV1().Services("testing").Get(ctx, ApplicationCutoverServiceName(move.Name), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("unexpected legacy bridge: %v", err)
	}
	for range 2 {
		if atTarget, err := client.RouteApplicationEnvironmentCopy(ctx, move, plan, "17", "rollback"); err != nil || atTarget {
			t.Fatalf("rollback: atTarget = %v, %v", atTarget, err)
		}
	}
	standby, err = targetIngresses.Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil || standby.Annotations[environmentCopyPriorityAnnotation] != "1" || standby.Annotations[environmentCopyRoutedAtAnnotation] != "" {
		t.Fatalf("rollback did not lower the target ingress priority: %v", err)
	}
	if _, err := client.FinalizeApplicationEnvironmentCopyRoute(ctx, move, plan, "17"); err == nil {
		t.Fatal("finalized a rolled-back route")
	}
	if switched, err := client.RouteApplicationEnvironmentCopy(ctx, move, plan, "17", "switch"); err != nil || !switched {
		t.Fatalf("switch after rollback: %v, %v", switched, err)
	}
	gateway.Spec.Template.Spec.Containers[0].Args = []string{"--accesslog=true", "--accesslog.format=json"}
	if _, err := clientset.AppsV1().Deployments("kube-system").Update(ctx, gateway, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.FinalizeApplicationEnvironmentCopyRoute(ctx, move, plan, "17"); err == nil {
		t.Fatal("removed the fallback without traffic verification")
	}
	if _, err := ingresses.Get(ctx, move.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("traffic verification failure disturbed the fallback: %v", err)
	}
	gateway.Spec.Template.Spec.Containers[0].Args = nil
	if _, err := clientset.AppsV1().Deployments("kube-system").Update(ctx, gateway, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if keepIngress, err := client.FinalizeApplicationEnvironmentCopyRoute(ctx, move, plan, "17"); err != nil || keepIngress {
			t.Fatalf("finalize: keepIngress = %v, %v", keepIngress, err)
		}
	}
	if _, err := ingresses.Get(ctx, move.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("old ingress was not retired: %v", err)
	}
	if _, err := targetIngresses.Get(ctx, move.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("target ingress is missing: %v", err)
	}
	stillRunning, err := clientset.AppsV1().Deployments("testing").Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil || *stillRunning.Spec.Replicas != replicas {
		t.Fatalf("source was modified: %v", err)
	}
}

func TestEnvironmentCopyTrafficRequiresSuccessfulTargetHTTPSAfterSwitch(t *testing.T) {
	pathType := networkingv1.PathTypePrefix
	ingress := &networkingv1.Ingress{Spec: networkingv1.IngressSpec{
		TLS: []networkingv1.IngressTLS{{Hosts: []string{"account.example.com"}}},
		Rules: []networkingv1.IngressRule{{Host: "account.example.com", IngressRuleValue: networkingv1.IngressRuleValue{
			HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{Path: "/api", PathType: &pathType,
				Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "account", Port: networkingv1.ServiceBackendPort{Number: 80}}}}}},
		}}},
	}}
	since := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	entry := func(at time.Time, service, scheme, path string, origin int) []byte {
		return fmt.Appendf(nil, `{"StartUTC":%q,"RequestHost":"account.example.com","RequestPath":%q,"RequestScheme":%q,"ServiceName":%q,"DownstreamStatus":200,"OriginStatus":%d}`,
			at.Format(time.RFC3339), path, scheme, service, origin)
	}
	const target = "production-account-80@kubernetes"
	for _, candidate := range [][]byte{
		entry(since.Add(-time.Second), target, "https", "/api/health", 200),
		entry(since, "testing-account-80@kubernetes", "https", "/api/health", 200),
		entry(since, target, "http", "/api/health", 200),
		entry(since, target, "https", "/api/health", 0),
	} {
		if environmentCopyTrafficObserved(candidate, "production", ingress, since) {
			t.Fatalf("accepted incomplete verification: %s", candidate)
		}
	}
	if !environmentCopyTrafficObserved(entry(since, target, "https", "/api/health", 200), "production", ingress, since) {
		t.Fatal("did not recognize verified target traffic")
	}
}

func environmentCopyTestCertificate(t *testing.T, host string) *corev1.Secret {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{host}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	privateKey, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "account-tls", Namespace: "testing"}, Type: corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			corev1.TLSPrivateKeyKey: pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: privateKey}),
		}}
}

func TestNamespaceWorkloadConflictRejectsConcurrentSpecChange(t *testing.T) {
	ctx := t.Context()
	replicas := int32(0)
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "account", Namespace: "production", UID: "target", ResourceVersion: "1"},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "account", Image: "account:v1"}}},
		}},
	}
	clientset := fake.NewSimpleClientset(deployment)
	client := &Client{Clientset: clientset}
	workload, err := client.namespaceWorkload(ctx, deployment.Namespace, deployment.Name, "deployment")
	if err != nil {
		t.Fatal(err)
	}
	patchAttempts := 0
	clientset.PrependReactor("patch", "deployments", func(action ktesting.Action) (bool, runtime.Object, error) {
		patchAttempts++
		changed := deployment.DeepCopy()
		changed.ResourceVersion = "2"
		changed.Spec.Template.Spec.Containers[0].Image = "account:v2"
		if err := clientset.Tracker().Update(appsv1.SchemeGroupVersion.WithResource("deployments"), changed, changed.Namespace); err != nil {
			return true, nil, err
		}
		return true, nil, apierrors.NewConflict(appsv1.Resource("deployments"), deployment.Name, fmt.Errorf("concurrent release"))
	})
	if err := client.scaleNamespaceMaintenanceWorkload(ctx, workload, 1); err == nil || !strings.Contains(err.Error(), "重新预检") {
		t.Fatalf("expected concurrent spec change rejection, got %v", err)
	}
	current, err := clientset.AppsV1().Deployments(deployment.Namespace).Get(ctx, deployment.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if patchAttempts != 1 || *current.Spec.Replicas != 0 || current.Spec.Template.Spec.Containers[0].Image != "account:v2" {
		t.Fatal("concurrent update was overwritten")
	}
}
