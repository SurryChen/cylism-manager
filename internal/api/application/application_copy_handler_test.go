package applicationapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	k8sclient "github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/security"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	"github.com/cylism/cylism-manager/internal/store"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestCopyApplicationCreatesIndependentDraft(t *testing.T) {
	for _, includeSecrets := range []bool{false, true} {
		t.Run(fmt.Sprintf("include_secrets=%t", includeSecrets), func(t *testing.T) {
			s, source, target, handler := applicationCopyFixture(t)
			secret := "source-secret-test-value"
			ciphertext, err := security.Encrypt(handler.encKey, `{"API_KEY":"`+secret+`","DB_PASSWORD":"binding-value","orphan":"orphan-value"}`)
			if err != nil {
				t.Fatal(err)
			}
			template := model.ApplicationDeploymentTemplate{ApplicationID: source.ID, Name: "default", DefaultVersion: "v1", Enabled: true, EncryptedSecrets: ciphertext,
				Spec: `{"image":"registry.example/order","replicas":2,"secrets":{"API_KEY":"","DB_PASSWORD":""},"config":{"DB_HOST":"testing-db","CONFIG":"value"},"config_managed_keys":["CONFIG"],"service":{"type":"NodePort","node_port":32123,"ports":[{"node_port":32123}]},"endpoint":{"exposure":"public","domain":"test.example.com"}}`}
			if err := s.CreateApplicationDeploymentTemplate(&template, true); err != nil {
				t.Fatal(err)
			}
			disabled := model.ApplicationDeploymentTemplate{ApplicationID: source.ID, Name: "disabled", Spec: `{"image":"registry.example/disabled"}`}
			if err := s.CreateApplicationDeploymentTemplate(&disabled, false); err != nil {
				t.Fatal(err)
			}
			if err := s.DB().Create(&model.DatabaseBinding{ApplicationID: source.ID, TemplateID: template.ID, Prefix: "DB", InstanceID: 10}).Error; err != nil {
				t.Fatal(err)
			}
			if err := s.CreateApplicationEndpoint(&model.ApplicationEndpoint{ApplicationID: source.ID, Domain: "test.example.com", ServicePort: 80}); err != nil {
				t.Fatal(err)
			}
			if err := s.SaveApplicationDeployWebhook(&model.ApplicationDeployWebhook{ApplicationID: source.ID, EncryptedSecret: "original-signing-key"}); err != nil {
				t.Fatal(err)
			}
			if err := s.CreateRelease(&model.Release{ApplicationID: source.ID, Sequence: 1, Version: "v1", Status: model.ReleaseStatusSucceeded}); err != nil {
				t.Fatal(err)
			}

			router := gin.New()
			router.POST("/:id/copy", func(c *gin.Context) { c.Set("user_id", uint(1)); handler.CopyApplication(c) })
			copyRequest := func() *http.Request {
				return newJSONRequest(http.MethodPost, fmt.Sprintf("/%d/copy", source.ID), gin.H{
					"source_environment_id": source.EnvironmentID, "target_environment_id": target.ID, "confirmed": true, "include_secrets": includeSecrets,
				})
			}
			response := serve(router, copyRequest())
			if response.Code != http.StatusOK || strings.Contains(response.Body.String(), secret) || strings.Contains(response.Body.String(), ciphertext) {
				t.Fatalf("unexpected copy response: %d %s", response.Code, response.Body.String())
			}
			apps, err := s.ListApplications(source.ProjectID, target.ID)
			if err != nil || len(apps) != 1 || apps[0].ID == source.ID || apps[0].Name != source.Name || len(apps[0].Endpoints) != 0 || apps[0].WorkloadKind != source.WorkloadKind {
				t.Fatalf("unexpected target applications: %+v (%v)", apps, err)
			}
			copied := apps[0]
			if releases, err := s.ListReleases(copied.ID); err != nil || len(releases) != 0 {
				t.Fatalf("target has releases: %+v (%v)", releases, err)
			}
			if _, err := s.GetApplicationDeployWebhook(copied.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("unexpected target callback: %v", err)
			}
			copies, err := s.ListApplicationDeploymentTemplates(copied.ID)
			if err != nil || len(copies) != 2 || copies[0].ID == template.ID || copied.DefaultDeploymentTemplateID == nil || *copied.DefaultDeploymentTemplateID != copies[0].ID || copies[1].Enabled || copies[0].DefaultVersion != "v1" || copies[0].Revision != 1 {
				t.Fatalf("unexpected target templates: %+v (%v)", copies, err)
			}
			if _, err := s.GetDatabaseBindingForTemplate(copies[0].ID); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("unexpected target database binding: %v", err)
			}
			var spec applicationservice.ReleaseSpec
			if err := json.Unmarshal([]byte(copies[0].Spec), &spec); err != nil || spec.Config["CONFIG"] != "value" || spec.Config["DB_HOST"] != "" || spec.Service.NodePort != 0 || spec.Service.Ports[0].NodePort != 0 || spec.Endpoint.Domain != "" {
				t.Fatalf("unexpected target spec: %+v (%v)", spec, err)
			}
			values, err := handler.decryptTemplateSecrets(&copies[0])
			if err != nil || copies[0].EncryptedSecrets == ciphertext || (!includeSecrets && len(values) != 0) || (includeSecrets && (len(values) != 1 || values["API_KEY"] != secret)) {
				t.Fatalf("incorrect selection of copied sensitive values: %v", err)
			}
			files, err := s.ListApplicationManagedFiles(copied.ID)
			if err != nil || len(files) != 1 || files[0].Key != "CONFIG" {
				t.Fatalf("unexpected target managed files: %+v (%v)", files, err)
			}
			logs, _, err := s.ListAuditLogs("application", "application.copy", "", 10, 0)
			if err != nil || len(logs) != 1 || logs[0].ResourceID != copied.ID || strings.Contains(logs[0].Detail, secret) {
				t.Fatalf("unexpected audit log: %+v (%v)", logs, err)
			}
			if response := serve(router, copyRequest()); response.Code != http.StatusConflict {
				t.Fatalf("duplicate copy status: %d %s", response.Code, response.Body.String())
			}
			original, err := s.GetApplication(source.ID)
			if err != nil || original.EnvironmentID != source.EnvironmentID || len(original.Endpoints) != 1 || *original.DefaultDeploymentTemplateID != template.ID {
				t.Fatalf("source application changed: %+v (%v)", original, err)
			}
			stored, err := s.GetApplicationDeploymentTemplate(source.ID, template.ID)
			if err != nil || stored.EncryptedSecrets != ciphertext || stored.Spec != template.Spec {
				t.Fatalf("source template changed: %v", err)
			}
		})
	}
}

func TestCopyApplicationRollsBackWhenWritingAuditFails(t *testing.T) {
	s, source, target, h := applicationCopyFixture(t)
	if err := s.CreateApplicationDeploymentTemplate(&model.ApplicationDeploymentTemplate{ApplicationID: source.ID, Name: "default", Spec: `{"image":"orders"}`, Enabled: true}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().Exec(`CREATE TRIGGER reject_copy_audit BEFORE INSERT ON audit_logs WHEN NEW.action = 'application.copy' BEGIN SELECT RAISE(ABORT, 'audit failed'); END`).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/:id/copy", func(c *gin.Context) { c.Set("user_id", uint(1)); h.CopyApplication(c) })
	response := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/%d/copy", source.ID), gin.H{
		"source_environment_id": source.EnvironmentID, "target_environment_id": target.ID, "confirmed": true,
	}))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
	}
	if apps, err := s.ListApplications(source.ProjectID, target.ID); err != nil || len(apps) != 0 {
		t.Fatalf("failed copy left applications: %+v (%v)", apps, err)
	}
	var count int64
	if err := s.DB().Model(&model.ApplicationDeploymentTemplate{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("failed copy left templates behind: %d (%v)", count, err)
	}
}

func TestLegacyEnvironmentCopyCannotStartANewTask(t *testing.T) {
	s, source, target, h := applicationCopyFixture(t)
	for _, action := range []string{"check", "prepare"} {
		item := h.copyEnvironmentApplication(context.Background(), nil, *source, *target, 1, action, "")
		if item.Phase != "" || !strings.Contains(item.Error, "从其他环境复制应用") {
			t.Fatalf("%s accepted a new task: %+v", action, item)
		}
	}
	if task, err := s.GetApplicationNamespaceMaintenance(source.ID); err != nil || task != nil {
		t.Fatalf("unexpected migration task: %+v (%v)", task, err)
	}
}

func TestCopyApplicationRejectsExistingTargetWorkload(t *testing.T) {
	s, source, target, h := applicationCopyFixture(t)
	client := k8sfake.NewSimpleClientset(&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: source.Name, Namespace: target.Namespace}})
	h.kubernetes = NewKubernetesAdapter(&k8sclient.Client{Clientset: client})
	router := gin.New()
	router.POST("/:id/copy", func(c *gin.Context) { c.Set("user_id", uint(1)); h.CopyApplication(c) })
	response := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/%d/copy", source.ID), gin.H{
		"source_environment_id": source.EnvironmentID, "target_environment_id": target.ID, "confirmed": true,
	}))
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "同名运行资源") {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
	}
	if apps, err := s.ListApplications(source.ProjectID, target.ID); err != nil || len(apps) != 0 {
		t.Fatalf("workload collision left applications: %+v (%v)", apps, err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "list" {
			t.Fatalf("copy should only read Kubernetes resources, got %v", action)
		}
	}
}

func applicationCopyFixture(t *testing.T) (*store.Store, *model.Application, *model.Environment, *ApplicationHandler) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	source := createApplicationForReleaseRuntimeTest(t, s)
	target := &model.Environment{ProjectID: source.ProjectID, ClusterID: 1, Name: "production", Namespace: "runtime-production"}
	if err := s.CreateEnvironment(target); err != nil {
		t.Fatal(err)
	}
	return s, source, target, newTestApplicationHandler(s, []byte("01234567890123456789012345678901"), nil)
}
