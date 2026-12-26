package applicationapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	k8sclient "github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/store"
	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func setupUninstallArchiveHandler(t *testing.T, releaseStatus string) (*gin.Engine, *store.Store, *model.Project, *model.Application, *model.ApplicationDeploymentTemplate, *k8sclient.Client) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	project := &model.Project{Name: "grafana", Slug: "grafana", OwnerID: 1}
	if err := s.CreateProject(project); err != nil {
		t.Fatal(err)
	}
	environment := &model.Environment{ProjectID: project.ID, ClusterID: 2, Name: "production", Namespace: "project-grafana-production"}
	if err := s.CreateEnvironment(environment); err != nil {
		t.Fatal(err)
	}
	app := &model.Application{ProjectID: project.ID, EnvironmentID: environment.ID, Name: "grafana", WorkloadKind: "deployment", CreatedBy: 1}
	if err := s.CreateApplication(app); err != nil {
		t.Fatal(err)
	}
	namespace := environment.Namespace
	labels := map[string]string{
		k8sclient.ManagedByLabel:   k8sclient.ManagedByValue,
		k8sclient.EnvironmentLabel: k8sclient.EnvironmentLabelValue(environment.ID),
		"app.kubernetes.io/name":   app.Name,
	}
	replicas := int32(1)
	clientset := k8sfake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: namespace, Labels: labels},
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
				Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Volumes: []corev1.Volume{{
					Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "grafana-data"}},
				}}}},
			},
		},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: namespace, Labels: labels}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-config", Namespace: namespace, Labels: labels}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-secret", Namespace: namespace, Labels: labels}, Type: corev1.SecretTypeOpaque},
		&networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: namespace, Labels: labels}},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "grafana-data", Namespace: namespace, Labels: labels},
			Spec:       corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
	)
	client := &k8sclient.Client{Clientset: clientset}
	h := newTestApplicationHandler(s, []byte("01234567890123456789012345678901"), NewKubernetesAdapter(client))
	r := gin.New()
	r.GET("/api/applications/:id/uninstall-preview", h.ApplicationUninstallPreview)
	r.POST("/api/applications/:id/uninstall", h.UninstallApplication)
	r.POST("/api/applications/:id/releases", h.CreateRelease)
	r.GET("/api/projects/:projectID/archive-preview", h.ProjectArchivePreview)
	r.POST("/api/projects/:projectID/archive", h.ArchiveProject)
	template := &model.ApplicationDeploymentTemplate{
		ApplicationID: app.ID, Name: "default", Enabled: true, Spec: `{"volumes":[{"claim_name":"grafana-data","mount_path":"/data"}]}`,
	}
	if err := s.CreateApplicationDeploymentTemplate(template, true); err != nil {
		t.Fatal(err)
	}
	if releaseStatus != "" {
		if err := s.CreateRelease(&model.Release{
			ApplicationID: app.ID, Sequence: 1, Image: "grafana:1", DesiredSpec: `{"volumes":[{"claim_name":"grafana-data","mount_path":"/data"}]}`,
			Status: releaseStatus, CreatedBy: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return r, s, project, app, template, client
}

func TestApplicationUninstallAPIAndProjectArchiveCleanup(t *testing.T) {
	r, s, project, app, _, client := setupUninstallArchiveHandler(t, model.ReleaseStatusSucceeded)

	preview := serve(r, newJSONRequest(http.MethodGet, "/api/applications/1/uninstall-preview", nil))
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"can_uninstall":true`) || !strings.Contains(preview.Body.String(), "grafana-data") {
		t.Fatalf("uninstall preview: %d %s", preview.Code, preview.Body.String())
	}

	uninstall := serve(r, newJSONRequest(http.MethodPost, "/api/applications/1/uninstall", gin.H{"cleanup_data": false}))
	if uninstall.Code != http.StatusOK || !strings.Contains(uninstall.Body.String(), `"uninstalled_at"`) {
		t.Fatalf("uninstall response: %d %s", uninstall.Code, uninstall.Body.String())
	}
	if _, err := client.Clientset.AppsV1().Deployments("project-grafana-production").Get(t.Context(), app.Name, metav1.GetOptions{}); err == nil {
		t.Fatal("deployment should be removed")
	}
	if _, err := client.Clientset.CoreV1().PersistentVolumeClaims("project-grafana-production").Get(t.Context(), "grafana-data", metav1.GetOptions{}); err != nil {
		t.Fatalf("PVC must remain without cleanup: %v", err)
	}
	storedApp, err := s.GetApplication(app.ID)
	if err != nil || storedApp.UninstalledAt == nil {
		t.Fatalf("uninstall state not persisted: %#v err=%v", storedApp, err)
	}
	if templates, err := s.ListApplicationDeploymentTemplates(app.ID); err != nil || len(templates) != 1 {
		t.Fatalf("template history should be retained: %#v err=%v", templates, err)
	}
	if releases, err := s.ListReleases(app.ID); err != nil || len(releases) != 1 {
		t.Fatalf("release history should be retained: %#v err=%v", releases, err)
	}

	projectPreview := serve(r, newJSONRequest(http.MethodGet, "/api/projects/1/archive-preview", nil))
	if projectPreview.Code != http.StatusOK || !strings.Contains(projectPreview.Body.String(), `"can_archive":true`) || !strings.Contains(projectPreview.Body.String(), `"status":"uninstalled"`) || !strings.Contains(projectPreview.Body.String(), "grafana-data") {
		t.Fatalf("project archive preview: %d %s", projectPreview.Code, projectPreview.Body.String())
	}
	missingConfirm := serve(r, newJSONRequest(http.MethodPost, "/api/projects/1/archive", gin.H{"cleanup_data": true, "confirm_cleanup_data": false}))
	if missingConfirm.Code != http.StatusBadRequest {
		t.Fatalf("cleanup without confirmation should be rejected: %d %s", missingConfirm.Code, missingConfirm.Body.String())
	}
	archived := serve(r, newJSONRequest(http.MethodPost, "/api/projects/1/archive", gin.H{"cleanup_data": true, "confirm_cleanup_data": true}))
	if archived.Code != http.StatusOK || !strings.Contains(archived.Body.String(), `"stage":"archived"`) || !strings.Contains(archived.Body.String(), `"deleted_persistent_volume_claims"`) {
		t.Fatalf("archive response: %d %s", archived.Code, archived.Body.String())
	}
	if _, err := client.Clientset.CoreV1().PersistentVolumeClaims("project-grafana-production").Get(t.Context(), "grafana-data", metav1.GetOptions{}); err == nil {
		t.Fatal("PVC should be removed by archive cleanup")
	}
	product, err := s.GetProjectWorkspace(1, project.ID)
	if err != nil || product.Stage != model.ProductStageArchived || product.ArchivedAt == nil {
		t.Fatalf("project archive not persisted: %#v err=%v", product, err)
	}
	blocked := serve(r, newJSONRequest(http.MethodPost, "/api/applications/1/releases", gin.H{"template_id": 1, "version": "2.0.0"}))
	if blocked.Code != http.StatusConflict || !strings.Contains(blocked.Body.String(), "已归档") {
		t.Fatalf("archived project must block publish: %d %s", blocked.Code, blocked.Body.String())
	}
}

func TestProjectArchivePreviewBlocksRunningApplications(t *testing.T) {
	r, _, _, _, _, _ := setupUninstallArchiveHandler(t, model.ReleaseStatusSucceeded)
	preview := serve(r, newJSONRequest(http.MethodGet, "/api/projects/1/archive-preview", nil))
	if preview.Code != http.StatusOK {
		t.Fatalf("archive preview: %d %s", preview.Code, preview.Body.String())
	}
	var response struct {
		Data projectArchivePreview `json:"data"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.CanArchive || len(response.Data.Blockers) == 0 || !strings.Contains(response.Data.Blockers[0], "尚未卸载") {
		t.Fatalf("expected running application blocker: %#v", response.Data)
	}
	archive := serve(r, newJSONRequest(http.MethodPost, "/api/projects/1/archive", gin.H{"cleanup_data": false}))
	if archive.Code != http.StatusConflict {
		t.Fatalf("archive must be rejected: %d %s", archive.Code, archive.Body.String())
	}
}

func TestApplicationUninstallPreviewBlocksActiveRelease(t *testing.T) {
	r, _, _, _, _, client := setupUninstallArchiveHandler(t, model.ReleaseStatusApplying)
	preview := serve(r, newJSONRequest(http.MethodGet, "/api/applications/1/uninstall-preview", nil))
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"can_uninstall":false`) || !strings.Contains(preview.Body.String(), "发布 #1 尚未结束") {
		t.Fatalf("active release preview: %d %s", preview.Code, preview.Body.String())
	}
	uninstall := serve(r, newJSONRequest(http.MethodPost, "/api/applications/1/uninstall", gin.H{"cleanup_data": false}))
	if uninstall.Code != http.StatusConflict {
		t.Fatalf("active release uninstall must conflict: %d %s", uninstall.Code, uninstall.Body.String())
	}
	if _, err := client.Clientset.AppsV1().Deployments("project-grafana-production").Get(t.Context(), "grafana", metav1.GetOptions{}); err != nil {
		t.Fatalf("blocked uninstall must not delete resources: %v", err)
	}
}

func TestApplicationUninstallExcludesPVCSharedWithAnotherApplication(t *testing.T) {
	r, s, project, _, _, client := setupUninstallArchiveHandler(t, model.ReleaseStatusSucceeded)
	applications, err := s.ListApplications(project.ID)
	if err != nil || len(applications) != 1 {
		t.Fatalf("seed applications: %#v err=%v", applications, err)
	}
	other := &model.Application{ProjectID: project.ID, EnvironmentID: applications[0].EnvironmentID, Name: "other", WorkloadKind: "deployment", CreatedBy: 1}
	if err := s.CreateApplication(other); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateApplicationDeploymentTemplate(&model.ApplicationDeploymentTemplate{
		ApplicationID: other.ID, Name: "default", Enabled: true, Spec: `{"volumes":[{"claim_name":"grafana-data","mount_path":"/data"}]}`,
	}, true); err != nil {
		t.Fatal(err)
	}
	preview := serve(r, newJSONRequest(http.MethodGet, "/api/applications/1/uninstall-preview", nil))
	if preview.Code != http.StatusOK || strings.Contains(preview.Body.String(), "grafana-data") {
		t.Fatalf("shared PVC must not be offered for cleanup: %d %s", preview.Code, preview.Body.String())
	}
	uninstall := serve(r, newJSONRequest(http.MethodPost, "/api/applications/1/uninstall", gin.H{"cleanup_data": true, "confirm_cleanup_data": true}))
	if uninstall.Code != http.StatusOK {
		t.Fatalf("uninstall response: %d %s", uninstall.Code, uninstall.Body.String())
	}
	if _, err := client.Clientset.CoreV1().PersistentVolumeClaims("project-grafana-production").Get(t.Context(), "grafana-data", metav1.GetOptions{}); err != nil {
		t.Fatalf("shared PVC must be retained: %v", err)
	}
}
