package applicationapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cylism/cylism-manager/internal/integration/aitools"
	k8sclient "github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	"github.com/cylism/cylism-manager/internal/store"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestAIToolHandlerLimitsApplicationAndResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	app := createApplicationForReleaseRuntimeTest(t, db)
	if err := db.CreateRelease(&model.Release{
		ApplicationID: app.ID, Sequence: 1, Version: "fixture-v1",
		Status: model.ReleaseStatusFailed, DesiredSpec: "private-template",
	}); err != nil {
		t.Fatal(err)
	}
	kube := k8sfake.NewSimpleClientset()
	for name, appName := range map[string]string{"managed-pod": app.Name, "unrelated-pod": "other-app"} {
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: app.Environment.Namespace, Labels: map[string]string{
			applicationservice.ManagedByLabel:       applicationservice.ManagedByValue,
			applicationservice.ApplicationNameLabel: appName,
		}}}
		if _, err := kube.CoreV1().Pods(app.Environment.Namespace).Create(t.Context(), pod, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	publishKey, invokeKey := strings.Repeat("p", 32), strings.Repeat("i", 32)
	service := aitools.New(db, make([]byte, 32))
	input := aitools.SettingsInput{
		Settings:   aitools.Settings{BaseURL: "https://ai.example.test", Source: "manager", ApplicationIDs: []uint{app.ID}, Enabled: true},
		PublishKey: publishKey, InvokeKey: invokeKey,
	}
	handler := newTestApplicationHandler(db, nil, NewKubernetesAdapter(&k8sclient.Client{Clientset: kube}))
	router := gin.New()
	router.POST(aitools.InvokePath, handler.AIToolHandler(service))
	check := func(name, key string, id uint, code int, want string) {
		t.Helper()
		req := newJSONRequest(http.MethodPost, aitools.InvokePath, map[string]any{
			"name": name, "version": aitools.Version, "arguments": map[string]uint{"application_id": id},
		})
		req.Header.Set("Authorization", "Bearer "+key)
		response := serve(router, req)
		body := response.Body.String()
		if response.Code != code || (want != "" && !strings.Contains(body, want)) ||
			strings.Contains(body, "private-template") || strings.Contains(body, "unrelated-pod") {
			t.Fatalf("%s: HTTP %d, %s", name, response.Code, body)
		}
	}
	check(aitools.AppStatus, invokeKey, app.ID, 401, "")
	if _, err := service.Save(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	check(aitools.AppStatus, publishKey, app.ID, 401, "")
	check(aitools.AppStatus, invokeKey, app.ID+1, 403, "")
	check("application_restart", invokeKey, app.ID, 404, "")
	check(aitools.AppStatus, invokeKey, app.ID, 200, "fixture-v1")
	check(aitools.AppPods, invokeKey, app.ID, 200, "managed-pod")
	check(aitools.AppReleases, invokeKey, app.ID, 200, "fixture-v1")

	input.Revision = 1
	input.PublishKey, input.InvokeKey = "", strings.Repeat("n", 32)
	if _, err := service.Save(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	check(aitools.AppStatus, invokeKey, app.ID, 401, "")
	check(aitools.AppStatus, input.InvokeKey, app.ID, 200, "fixture-v1")

	input.Revision = 2
	input.Enabled = false
	if _, err := service.Save(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	check(aitools.AppStatus, input.InvokeKey, app.ID, 401, "")
}
