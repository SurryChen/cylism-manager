package applicationapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/store"
	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func setupMigrationTest(t *testing.T) (*gin.Engine, *store.Store, *model.Application, *model.Environment, *model.Environment) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sourceProject := &model.Project{Name: "源项目", OwnerID: 1}
	targetProject := &model.Project{Name: "目标项目", OwnerID: 1}
	for _, project := range []*model.Project{sourceProject, targetProject} {
		if err := s.CreateProject(project); err != nil {
			t.Fatal(err)
		}
	}
	sourceEnv := &model.Environment{ProjectID: sourceProject.ID, ClusterID: 7, Name: "testing", Namespace: "project-source-testing", Kind: "testing"}
	targetEnv := &model.Environment{ProjectID: targetProject.ID, ClusterID: 7, Name: "testing", Namespace: "project-target-testing", Kind: "testing"}
	for _, env := range []*model.Environment{sourceEnv, targetEnv} {
		if err := s.CreateEnvironment(env); err != nil {
			t.Fatal(err)
		}
	}
	app := &model.Application{ProjectID: sourceProject.ID, EnvironmentID: sourceEnv.ID, Name: "account", WorkloadKind: "deployment", CreatedBy: 1}
	if err := s.CreateApplication(app); err != nil {
		t.Fatal(err)
	}
	release := &model.Release{ApplicationID: app.ID, Sequence: 1, Version: "v1", Image: "registry.example.com/account:v1", Status: model.ReleaseStatusSucceeded}
	if err := s.CreateRelease(release); err != nil {
		t.Fatal(err)
	}
	digest := "registry.example.com/account@sha256:" + strings.Repeat("a", 64)
	labels := map[string]string{
		k8s.ManagedByLabel: k8s.ManagedByValue, "app.kubernetes.io/part-of": fmt.Sprintf("project-%d", sourceProject.ID),
		k8s.EnvironmentLabel: k8s.EnvironmentLabelValue(sourceEnv.ID), "app.kubernetes.io/name": app.Name, "app": app.Name, "cylism.io/release": "1",
	}
	replicas := int32(1)
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: sourceEnv.Namespace, Name: app.Name, UID: "source-deployment", Labels: labels, Generation: 1},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": app.Name}},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name: app.Name, Image: "registry.example.com/account:v1", ReadinessProbe: &corev1.Probe{},
			}}}}},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1, AvailableReplicas: 1},
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: sourceEnv.Namespace, Name: app.Name, UID: "source-service", Labels: labels},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, Selector: map[string]string{"app": app.Name}, Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP}}}}
	podLabels := map[string]string{}
	for key, value := range labels {
		podLabels[key] = value
	}
	podLabels["app"] = app.Name
	controller := true
	replicaSet := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Namespace: sourceEnv.Namespace, Name: "account-rs", UID: "rs-1",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: app.Name, UID: "source-deployment", Controller: &controller}},
	}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: sourceEnv.Namespace, Name: "account-pod", Labels: podLabels,
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "account-rs", UID: "rs-1", Controller: &controller}}},
		Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: app.Name, Image: "registry.example.com/account:v1"}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: app.Name, Ready: true, ImageID: digest}}}}
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: targetEnv.Namespace, Labels: map[string]string{"cylism.io/project-id": strconv.FormatUint(uint64(targetProject.ID), 10)}}, Status: corev1.NamespaceStatus{Phase: corev1.NamespaceActive}}
	client := &k8s.Client{Clientset: k8sfake.NewSimpleClientset(deployment, replicaSet, service, pod, namespace)}
	h := newTestApplicationHandler(s, []byte("01234567890123456789012345678901"), NewKubernetesAdapter(client))
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(1)) })
	router.GET("/api/applications/:id/migration-options", h.ApplicationMigrationOptions)
	router.POST("/api/applications/:id/migrations/preflight", h.PreflightApplicationMigration)
	router.POST("/api/applications/:id/migrations", h.CreateApplicationMigration)
	router.GET("/api/applications/:id/migrations", h.ListApplicationMigrations)
	router.GET("/api/applications/:id/migrations/:migrationID", h.GetApplicationMigration)
	router.POST("/api/applications/:id/migrations/:migrationID/prepare", h.PrepareApplicationMigration)
	router.POST("/api/applications/:id/deploy-webhook/secret", h.GenerateDeployWebhookSecret)
	router.POST("/api/applications/:id/deployments", h.DeployWebhook)
	return router, s, app, sourceEnv, targetEnv
}

func TestApplicationMigrationPreflightCreatesCrossProjectTask(t *testing.T) {
	router, s, app, _, targetEnv := setupMigrationTest(t)
	options := serve(router, newJSONRequest(http.MethodGet, fmt.Sprintf("/api/applications/%d/migration-options", app.ID), nil))
	if options.Code != http.StatusOK || !strings.Contains(options.Body.String(), targetEnv.Namespace) || strings.Contains(options.Body.String(), "transferred_environments") {
		t.Fatalf("migration options: %d %s", options.Code, options.Body)
	}
	preflightResponse := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/migrations/preflight", app.ID), gin.H{"target_environment_id": targetEnv.ID}))
	if preflightResponse.Code != http.StatusOK {
		t.Fatalf("preflight: %d %s", preflightResponse.Code, preflightResponse.Body.String())
	}
	var preflight struct {
		Data model.MigrationPreflight `json:"data"`
	}
	if err := json.Unmarshal(preflightResponse.Body.Bytes(), &preflight); err != nil {
		t.Fatal(err)
	}
	if len(preflight.Data.Blockers) != 0 || preflight.Data.Token == "" || !preflight.Data.Modes[model.MigrationModeMaintenance].Eligible || !preflight.Data.Modes[model.MigrationModeParallel].Eligible {
		t.Fatalf("unexpected preflight: %+v", preflight.Data)
	}
	createResponse := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/migrations", app.ID), gin.H{
		"target_environment_id": targetEnv.ID, "mode": model.MigrationModeMaintenance, "preflight_token": preflight.Data.Token,
	}))
	if createResponse.Code != http.StatusOK {
		t.Fatalf("create migration: %d %s", createResponse.Code, createResponse.Body.String())
	}
	var created struct {
		Data migrationView `json:"data"`
	}
	if err := json.Unmarshal(createResponse.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Data.ID == 0 || created.Data.Status != model.MigrationStatusActive || created.Data.Phase != model.NamespaceMovePreparing || created.Data.TargetProjectID == 0 {
		t.Fatalf("created migration view: %+v", created.Data)
	}
	if len(created.Data.Logs) == 0 || !strings.Contains(created.Data.Logs[0].Message, "已创建迁移任务") {
		t.Fatalf("created migration should expose an initial log: %+v", created.Data.Logs)
	}
	active, err := s.GetActiveApplicationMigration(app.ID)
	if err != nil || active == nil || active.ID != created.Data.ID {
		t.Fatalf("active migration not persisted: %+v, %v", active, err)
	}
	list := serve(router, newJSONRequest(http.MethodGet, fmt.Sprintf("/api/applications/%d/migrations", app.ID), nil))
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"status":"active"`) {
		t.Fatalf("migration history: %d %s", list.Code, list.Body)
	}
}

func TestDeployWebhookReturnsMigrationActiveBeforeConsumingNonce(t *testing.T) {
	router, s, app, _, targetEnv := setupMigrationTest(t)
	preflightResponse := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/migrations/preflight", app.ID), gin.H{"target_environment_id": targetEnv.ID}))
	var preflight struct {
		Data model.MigrationPreflight `json:"data"`
	}
	if err := json.Unmarshal(preflightResponse.Body.Bytes(), &preflight); err != nil {
		t.Fatal(err)
	}
	create := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/migrations", app.ID), gin.H{
		"target_environment_id": targetEnv.ID, "mode": model.MigrationModeMaintenance, "preflight_token": preflight.Data.Token,
	}))
	if create.Code != http.StatusOK {
		t.Fatalf("create migration: %d %s", create.Code, create.Body)
	}
	secretResponse := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/deploy-webhook/secret", app.ID), nil))
	var secretPayload struct {
		Data struct {
			Secret string `json:"secret"`
		} `json:"data"`
	}
	if err := json.Unmarshal(secretResponse.Body.Bytes(), &secretPayload); err != nil || secretPayload.Data.Secret == "" {
		t.Fatalf("generate webhook secret: %d %s", secretResponse.Code, secretResponse.Body)
	}
	body := `{"version":"1.2.3"}`
	timestamp := time.Now().Unix()
	nonce := "migration-active-nonce-123456"
	mac := hmac.New(sha256.New, []byte(secretPayload.Data.Secret))
	_, _ = mac.Write([]byte(strconv.FormatInt(timestamp, 10) + "." + nonce + "." + body))
	request := newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/deployments", app.ID), json.RawMessage(body))
	request.Header.Set("X-Cylism-Timestamp", strconv.FormatInt(timestamp, 10))
	request.Header.Set("X-Cylism-Nonce", nonce)
	request.Header.Set("X-Cylism-Signature", hex.EncodeToString(mac.Sum(nil)))
	response := serve(router, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "application_migration_active") {
		t.Fatalf("webhook during migration = %d %s", response.Code, response.Body)
	}
	var nonceCount int64
	if err := s.DB().Table("application_deploy_webhook_nonces").Where("nonce = ?", nonce).Count(&nonceCount).Error; err != nil || nonceCount != 0 {
		t.Fatalf("nonce was consumed by a rejected migration callback: %d, %v", nonceCount, err)
	}
}

func TestApplicationMigrationPrepareReachesPreparedCheckpoint(t *testing.T) {
	router, s, app, _, targetEnv := setupMigrationTest(t)
	preflightResponse := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/migrations/preflight", app.ID), gin.H{"target_environment_id": targetEnv.ID}))
	var preflight struct {
		Data model.MigrationPreflight `json:"data"`
	}
	if err := json.Unmarshal(preflightResponse.Body.Bytes(), &preflight); err != nil {
		t.Fatal(err)
	}
	create := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/migrations", app.ID), gin.H{
		"target_environment_id": targetEnv.ID, "mode": model.MigrationModeMaintenance, "preflight_token": preflight.Data.Token,
	}))
	var created struct {
		Data migrationView `json:"data"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil || create.Code != http.StatusOK {
		t.Fatalf("create migration: %d %s", create.Code, create.Body)
	}
	prepared := serve(router, newJSONRequest(http.MethodPost, fmt.Sprintf("/api/applications/%d/migrations/%d/prepare", app.ID, created.Data.ID), nil))
	if prepared.Code != http.StatusOK {
		t.Fatalf("prepare migration: %d %s", prepared.Code, prepared.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, err := s.GetApplicationMigration(created.Data.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Phase == model.NamespaceMovePrepared && task.Revision > 1 && migrationRunning(app.ID) == false {
			detail := serve(router, newJSONRequest(http.MethodGet, fmt.Sprintf("/api/applications/%d/migrations/%d", app.ID, task.ID), nil))
			if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"phase":"prepared"`) || !strings.Contains(detail.Body.String(), `"start"`) {
				t.Fatalf("prepared migration view: %d %s", detail.Code, detail.Body)
			}
			return
		}
		if task.Detail != "" {
			t.Fatalf("prepare failed at %s: %s", task.Phase, task.Detail)
		}
		time.Sleep(20 * time.Millisecond)
	}
	task, _ := s.GetApplicationMigration(created.Data.ID)
	t.Fatalf("prepare did not reach prepared checkpoint: %+v", task)
}
