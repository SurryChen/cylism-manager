package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/security"
	"github.com/cylism/cylism-manager/internal/service/database/operations"
	"github.com/cylism/cylism-manager/internal/store"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestEnvironmentDatabaseBindingAndProtectsAppsFromInstanceChange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s, err := store.New("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db, _ := s.DB().DB()
	t.Cleanup(func() { _ = db.Close() })
	cluster := model.Cluster{Name: "apps", Status: "ready", Distribution: "k3s"}
	if err = s.DB().Create(&cluster).Error; err != nil {
		t.Fatal(err)
	}
	project := model.Project{Name: "Cylism", Slug: "cylism", OwnerID: 1}
	if err = s.DB().Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	environment := model.Environment{ProjectID: project.ID, ClusterID: cluster.ID, Name: "testing", Namespace: "cylism-testing"}
	if err = s.DB().Create(&environment).Error; err != nil {
		t.Fatal(err)
	}
	first := model.DatabaseInstance{Name: "mysql-a", Mode: "managed", ClusterID: cluster.ID, Host: "mysql-a.database.svc", Port: 3306, Status: "ready"}
	second := model.DatabaseInstance{Name: "mysql-b", Mode: "managed", ClusterID: cluster.ID, Host: "mysql-b.database.svc", Port: 3306, Status: "ready"}
	if err = s.DB().Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	if err = s.DB().Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	platform := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker"}})
	clientFactory := func(context.Context, uint) (*k8s.Client, error) { return &k8s.Client{Clientset: platform}, nil }
	service := operations.New(s, bytes.Repeat([]byte("k"), 32), clientFactory)
	h := NewDatabaseHandler(s, bytes.Repeat([]byte("k"), 32), clientFactory).WithOperations(service)
	router := gin.New()
	router.GET("/environments/:environmentID/database", h.GetEnvironmentDatabaseBinding)
	router.PUT("/environments/:environmentID/database", h.SetEnvironmentDatabaseBinding)
	request := func(method, url, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(method, url, bytes.NewBufferString(body)))
		return response
	}

	response := request(http.MethodGet, fmt.Sprintf("/environments/%d/database", environment.ID), "")
	if response.Code != http.StatusOK {
		t.Fatalf("read unbound environment: %d %s", response.Code, response.Body.String())
	}
	response = request(http.MethodPut, fmt.Sprintf("/environments/%d/database", environment.ID), fmt.Sprintf(`{"instance_id":%d}`, first.ID))
	if response.Code != http.StatusOK {
		t.Fatalf("bind environment database: %d %s", response.Code, response.Body.String())
	}
	response = request(http.MethodPut, fmt.Sprintf("/environments/%d/database", environment.ID), fmt.Sprintf(`{"instance_id":%d}`, second.ID))
	if response.Code != http.StatusOK {
		t.Fatalf("change unused environment database: %d %s", response.Code, response.Body.String())
	}
	app := model.Application{Name: "api", ProjectID: project.ID, EnvironmentID: environment.ID}
	if err = s.DB().Create(&app).Error; err != nil {
		t.Fatal(err)
	}
	template := model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "default", Enabled: true, Spec: `{"image":"example/api"}`}
	if err = s.DB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	if err = s.DB().Create(&model.DatabaseBinding{InstanceID: second.ID, ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE", DatabaseName: "api", Username: "svc_api"}).Error; err != nil {
		t.Fatal(err)
	}
	response = request(http.MethodPut, fmt.Sprintf("/environments/%d/database", environment.ID), fmt.Sprintf(`{"instance_id":%d}`, first.ID))
	if response.Code == http.StatusOK {
		t.Fatal("environment database changed while an app uses it")
	}
}

func TestBindingQueuesOneInitializationTaskForAllEligibleApplications(t *testing.T) {
	gin.SetMode(gin.TestMode)
	key := bytes.Repeat([]byte("k"), 32)
	s, err := store.New("file:" + t.Name() + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db, _ := s.DB().DB()
	t.Cleanup(func() { _ = db.Close() })
	cluster := model.Cluster{Name: "apps", Status: "ready", Distribution: "k3s"}
	if err = s.DB().Create(&cluster).Error; err != nil {
		t.Fatal(err)
	}
	project := model.Project{Name: "Cylism", Slug: "cylism", OwnerID: 1}
	if err = s.DB().Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	environment := model.Environment{ProjectID: project.ID, ClusterID: cluster.ID, Name: "testing", Namespace: "cylism-testing"}
	if err = s.DB().Create(&environment).Error; err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"account", "ai"} {
		app := model.Application{Name: name, ProjectID: project.ID, EnvironmentID: environment.ID}
		if err = s.DB().Create(&app).Error; err != nil {
			t.Fatal(err)
		}
		template := model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "default", Enabled: true, Spec: `{"image":"example/` + name + `"}`}
		if err = s.DB().Create(&template).Error; err != nil {
			t.Fatal(err)
		}
	}
	root, err := security.Encrypt(key, "root-password")
	if err != nil {
		t.Fatal(err)
	}
	instance := model.DatabaseInstance{Name: "mysql", Mode: "managed", ClusterID: cluster.ID, Host: "mysql.database.svc", Port: 3306, EncryptedRoot: root, Status: "ready"}
	if err = s.DB().Create(&instance).Error; err != nil {
		t.Fatal(err)
	}
	platform := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker"}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}}})
	clientFactory := func(context.Context, uint) (*k8s.Client, error) { return &k8s.Client{Clientset: platform}, nil }
	service := operations.New(s, key, clientFactory)
	h := NewDatabaseHandler(s, key, clientFactory).WithOperations(service)
	router := gin.New()
	router.PUT("/environments/:environmentID/database", h.SetEnvironmentDatabaseBinding)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPut, fmt.Sprintf("/environments/%d/database", environment.ID), bytes.NewBufferString(fmt.Sprintf(`{"instance_id":%d}`, instance.ID))))
	if response.Code != http.StatusOK {
		t.Fatalf("bind environment: %d %s", response.Code, response.Body.String())
	}
	var payload struct {
		Data struct {
			Tasks   []model.DatabaseOperation `json:"initialization_tasks"`
			Warning []string                  `json:"initialization_warnings"`
		} `json:"data"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Data.Tasks) != 1 || len(payload.Data.Warning) != 0 {
		t.Fatalf("expected one environment initialization task without warnings: %+v", payload.Data)
	}
	var task model.DatabaseOperation
	if err = s.DB().First(&task, payload.Data.Tasks[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	plain, err := security.Decrypt(key, task.EncryptedInput)
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Provisions []struct {
			ApplicationID uint `json:"application_id"`
		} `json:"provisions"`
	}
	if err = json.Unmarshal([]byte(plain), &input); err != nil {
		t.Fatal(err)
	}
	if len(input.Provisions) != 2 {
		t.Fatalf("expected both applications in the same provision task: %+v", input.Provisions)
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPut, fmt.Sprintf("/environments/%d/database", environment.ID), bytes.NewBufferString(`{"instance_id":0}`)))
	if response.Code == http.StatusOK {
		t.Fatal("environment database was unbound while its initialization task was active")
	}
	var locks []model.DatabaseOperationLock
	if err = s.DB().Where("task_id = ?", task.ID).Find(&locks).Error; err != nil {
		t.Fatal(err)
	}
	locked := map[string]bool{}
	for _, lock := range locks {
		locked[lock.Resource] = true
	}
	if !locked[operations.Reference(instance.ID)] || !locked[fmt.Sprintf("environment-database:%d", environment.ID)] {
		t.Fatalf("task did not lock environment and database instance: %+v", locked)
	}
}
