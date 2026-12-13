package applicationapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestTransferManagedDomainWaitsForCertificateAndRestoresOnFailure(t *testing.T) {
	for _, scenario := range []struct {
		name             string
		fail             bool
		bound            bool
		secretConflict   bool
		reservedFallback bool
	}{
		{name: "moves an existing route and keeps its DNS", bound: true},
		{name: "restores source when target Ingress fails", fail: true, bound: true},
		{name: "binds an already detached domain"},
		{name: "binds a detached domain with an orphaned target secret", secretConflict: true},
		{name: "skips a fallback secret reserved by another Certificate", bound: true, secretConflict: true, reservedFallback: true},
		{name: "keeps original certificate names after a failed switch", bound: true, fail: true, secretConflict: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			const hostname = "ai.example.com"
			labels := map[string]string{applicationservice.ManagedByLabel: applicationservice.ManagedByValue, applicationservice.ApplicationNameLabel: "ai"}
			targetMeta := metav1.ObjectMeta{Name: "ai", Namespace: "ai-production", Labels: labels}
			clientset := k8sfake.NewSimpleClientset(
				&corev1.Service{ObjectMeta: targetMeta, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "ai"}, Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP}}}},
				&corev1.Endpoints{ObjectMeta: targetMeta, Subsets: []corev1.EndpointSubset{{Addresses: []corev1.EndpointAddress{{IP: "192.0.2.1"}}, Ports: []corev1.EndpointPort{{Port: 8080}}}}},
			)
			certificateGVR := schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
			issuer := &unstructured.Unstructured{Object: map[string]interface{}{
				"apiVersion": "cert-manager.io/v1", "kind": "ClusterIssuer",
				"metadata": map[string]interface{}{"name": "dns"},
				"spec":     map[string]interface{}{"acme": map[string]interface{}{"solvers": []interface{}{map[string]interface{}{"dns01": map[string]interface{}{"webhook": map[string]interface{}{"solverName": "alidns"}}}}}},
				"status":   map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}},
			}}
			dynamic := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
				certificateGVR: "CertificateList",
				{Group: "cert-manager.io", Version: "v1", Resource: "clusterissuers"}: "ClusterIssuerList",
				{Group: "cert-manager.io", Version: "v1", Resource: "issuers"}:        "IssuerList",
			}, issuer)
			client := &k8s.Client{Clientset: clientset, DynamicClient: dynamic}
			router, store := setupApplicationRouter(client)
			project := model.Project{Name: "ai", Slug: "ai", OwnerID: 1}
			if err := store.CreateProject(&project); err != nil {
				t.Fatal(err)
			}
			sourceEnv := model.Environment{Name: "testing", Namespace: "ai-testing", ClusterID: 1, ProjectID: project.ID}
			targetEnv := model.Environment{Name: "production", Namespace: "ai-production", ClusterID: 1, ProjectID: project.ID}
			for _, environment := range []*model.Environment{&sourceEnv, &targetEnv} {
				if err := store.CreateEnvironment(environment); err != nil {
					t.Fatal(err)
				}
			}
			source := model.Application{ProjectID: project.ID, EnvironmentID: sourceEnv.ID, Name: "ai", CreatedBy: 1}
			target := model.Application{ProjectID: project.ID, EnvironmentID: targetEnv.ID, Name: "ai", CreatedBy: 1}
			for _, app := range []*model.Application{&source, &target} {
				if err := store.CreateApplication(app); err != nil {
					t.Fatal(err)
				}
			}
			const dnsRecords = `[{"id":"dns-1","value":"203.0.113.5"}]`
			domain := model.ManagedDomain{Hostname: hostname, Enabled: true, EnvironmentID: sourceEnv.ID, Namespace: sourceEnv.Namespace,
				CertificateName: "ai-cert", TLSSecretName: "ai-tls", IssuerRef: "dns", DNSRecords: dnsRecords}
			if err := store.CreateManagedDomain(&domain); err != nil {
				t.Fatal(err)
			}
			targetCertName, targetSecretName := domain.CertificateName, domain.TLSSecretName
			if scenario.secretConflict {
				if _, err := clientset.CoreV1().Secrets(targetEnv.Namespace).Create(t.Context(), &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: domain.TLSSecretName},
					Type:       corev1.SecretTypeTLS,
					Data:       map[string][]byte{corev1.TLSCertKey: []byte("existing cert"), corev1.TLSPrivateKeyKey: []byte("existing key")},
				}, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
				targetCertName = fmt.Sprintf("cylism-domain-%d-transfer", domain.ID)
				if scenario.reservedFallback {
					if _, err := client.CreateCertificateContext(t.Context(), k8s.CreateCertificateRequest{
						Namespace: targetEnv.Namespace, Name: "another-cert", SecretName: targetCertName + "-tls",
						Domains: []string{"other.example.com"}, IssuerRef: "dns",
					}); err != nil {
						t.Fatal(err)
					}
					targetCertName += "-2"
				}
				targetSecretName = targetCertName + "-tls"
			}
			if scenario.bound {
				endpoint := model.ApplicationEndpoint{ApplicationID: source.ID, DomainID: domain.ID, Domain: hostname,
					Exposure: applicationservice.ExposurePublic, Path: "/api", ServicePort: 80, Protocol: "TCP",
					TLSEnabled: true, TLSSecretName: domain.TLSSecretName, AccessMode: model.ApplicationEndpointAccessProtectedConsole}
				if err := store.CreateApplicationEndpoint(&endpoint); err != nil {
					t.Fatal(err)
				}
				source.Environment = sourceEnv
				if err := NewKubernetesAdapter(client).SyncApplicationEndpoints(t.Context(), applicationContextFor(&source), []model.ApplicationEndpoint{endpoint}, 80); err != nil {
					t.Fatal(err)
				}
			}
			request := func() (int, string) {
				response := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/domain-transfer", target.ID),
					gin.H{"domain_id": domain.ID, "source_environment_id": sourceEnv.ID}))
				return response.Code, response.Body.String()
			}
			if code, body := request(); code != http.StatusOK || !strings.Contains(body, "waiting_certificate") {
				t.Fatalf("prepare: %d %s", code, body)
			}
			if code, body := request(); code != http.StatusOK || !strings.Contains(body, "waiting_certificate") {
				t.Fatalf("prepare again: %d %s", code, body)
			}
			pendingDomain, err := store.GetManagedDomain(domain.ID)
			if err != nil || pendingDomain.EnvironmentID != domain.EnvironmentID ||
				pendingDomain.CertificateName != domain.CertificateName || pendingDomain.TLSSecretName != domain.TLSSecretName {
				t.Fatalf("preparation changed domain ownership or certificate: %#v %v", pendingDomain, err)
			}
			assertIngress := func(namespace string, exists bool) {
				t.Helper()
				_, err := clientset.NetworkingV1().Ingresses(namespace).Get(t.Context(), "ai", metav1.GetOptions{})
				if exists && err != nil || !exists && !apierrors.IsNotFound(err) {
					t.Fatalf("Ingress presence in %s, want %v: %v", namespace, exists, err)
				}
			}
			assertIngress(sourceEnv.Namespace, scenario.bound)
			assertIngress(targetEnv.Namespace, false)
			certificates := dynamic.Resource(certificateGVR).Namespace(targetEnv.Namespace)
			certificateCount := 1
			if scenario.reservedFallback {
				certificateCount++
			}
			issued, err := certificates.List(t.Context(), metav1.ListOptions{})
			if err != nil || len(issued.Items) != certificateCount {
				t.Fatalf("preparation should reuse the same Certificate: %#v %v", issued, err)
			}
			cert, err := certificates.Get(t.Context(), targetCertName, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			cert.Object["status"] = map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}
			if _, err := certificates.UpdateStatus(t.Context(), cert, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := clientset.CoreV1().Secrets(targetEnv.Namespace).Create(t.Context(), &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: targetSecretName}, Type: corev1.SecretTypeTLS,
				Data: map[string][]byte{corev1.TLSCertKey: []byte("cert"), corev1.TLSPrivateKeyKey: []byte("key")},
			}, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			if scenario.fail {
				clientset.PrependReactor("create", "ingresses", func(action k8stesting.Action) (bool, runtime.Object, error) {
					if action.GetNamespace() == targetEnv.Namespace {
						return true, nil, errors.New("target ingress rejected")
					}
					return false, nil, nil
				})
			}
			code, body := request()
			ownerID, appID, path := targetEnv.ID, target.ID, "/"
			if scenario.bound {
				path = "/api"
			}
			if scenario.fail {
				if code != http.StatusBadRequest || !strings.Contains(body, "已恢复原入口配置") {
					t.Fatalf("cutover failure: %d %s", code, body)
				}
				ownerID, appID = sourceEnv.ID, source.ID
				targetCertName, targetSecretName = domain.CertificateName, domain.TLSSecretName
			} else {
				if code != http.StatusOK || !strings.Contains(body, "completed") {
					t.Fatalf("cutover: %d %s", code, body)
				}
				if code, body := request(); code != http.StatusOK || !strings.Contains(body, "completed") {
					t.Fatalf("retry: %d %s", code, body)
				}
			}
			assertIngress(sourceEnv.Namespace, scenario.fail)
			assertIngress(targetEnv.Namespace, !scenario.fail)
			domainAfter, err := store.GetManagedDomain(domain.ID)
			if err != nil || domainAfter.EnvironmentID != ownerID || domainAfter.DNSRecords != dnsRecords ||
				domainAfter.CertificateName != targetCertName || domainAfter.TLSSecretName != targetSecretName {
				t.Fatalf("domain ownership or DNS: %#v %v", domainAfter, err)
			}
			endpoints, err := store.ListManagedDomainEndpoints(domain.ID)
			if err != nil || len(endpoints) != 1 || endpoints[0].ApplicationID != appID || endpoints[0].Path != path ||
				!endpoints[0].TLSEnabled || endpoints[0].TLSSecretName != targetSecretName {
				t.Fatalf("unexpected binding: %#v %v", endpoints, err)
			}
			if scenario.bound && endpoints[0].AccessMode != model.ApplicationEndpointAccessProtectedConsole {
				t.Fatalf("access mode was changed: %#v", endpoints[0])
			}
			if !scenario.fail {
				ingress, err := clientset.NetworkingV1().Ingresses(targetEnv.Namespace).Get(t.Context(), target.Name, metav1.GetOptions{})
				if err != nil || len(ingress.Spec.TLS) != 1 || ingress.Spec.TLS[0].SecretName != targetSecretName {
					t.Fatalf("target Ingress uses the wrong certificate: %#v %v", ingress, err)
				}
			}
			if scenario.secretConflict {
				secret, err := clientset.CoreV1().Secrets(targetEnv.Namespace).Get(t.Context(), domain.TLSSecretName, metav1.GetOptions{})
				if err != nil || string(secret.Data[corev1.TLSCertKey]) != "existing cert" ||
					string(secret.Data[corev1.TLSPrivateKeyKey]) != "existing key" {
					t.Fatal("existing TLS Secret was modified or removed")
				}
				if _, err := certificates.Get(t.Context(), domain.CertificateName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("unexpected Certificate for the conflicting Secret: %v", err)
				}
			}
		})
	}
}
