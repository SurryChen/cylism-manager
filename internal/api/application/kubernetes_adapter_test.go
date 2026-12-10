package applicationapi

import (
	"context"
	"testing"

	k8sclient "github.com/cylism/cylism-manager/internal/k8s"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

type migrationTargetResolverStub struct {
	applicationservice.ResourceApplier
	target string
}

func (s migrationTargetResolverStub) ResolveMigrationTarget(context.Context, applicationservice.ApplicationContext, applicationservice.ReleaseSpec) (string, error) {
	return s.target, nil
}

func TestNewKubernetesAdapterNilClient(t *testing.T) {
	if deps := NewKubernetesAdapter(nil); deps != nil {
		t.Fatal("nil Kubernetes client should produce unavailable dependencies")
	}
	if client := NewNamespaceClient(nil); client != nil {
		t.Fatal("nil Kubernetes client should produce no namespace client")
	}
}

func TestKubernetesAdapterExposeNarrowCapabilities(t *testing.T) {
	client := &k8sclient.Client{Clientset: k8sfake.NewSimpleClientset()}
	deps := NewKubernetesAdapter(client)
	if deps == nil || !deps.KubernetesAvailable() {
		t.Fatal("expected available Kubernetes dependency port")
	}
	ns, err := deps.CreateNamespace(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "application-test"}})
	if err != nil || ns.Name != "application-test" {
		t.Fatalf("namespace capability failed: %#v, %v", ns, err)
	}
	if got, err := deps.GetNamespace(context.Background(), "application-test"); err != nil || got.Name != "application-test" {
		t.Fatalf("namespace read capability failed: %#v, %v", got, err)
	}
}

func TestKubernetesAdapterForwardsMigrationTargetResolution(t *testing.T) {
	deps := &kubernetesDependencies{applier: migrationTargetResolverStub{target: "16"}}
	target, err := deps.ResolveMigrationTarget(context.Background(), applicationservice.ApplicationContext{}, applicationservice.ReleaseSpec{})
	if err != nil || target != "16" {
		t.Fatalf("target=%q err=%v", target, err)
	}
}
