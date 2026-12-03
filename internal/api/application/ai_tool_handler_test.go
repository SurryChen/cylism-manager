package applicationapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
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
	dir := t.TempDir()
	publishKey, invokeKey := strings.Repeat("p", 32), strings.Repeat("i", 32)
	publishFile, invokeFile := filepath.Join(dir, "publish"), filepath.Join(dir, "invoke")
	for path, key := range map[string]string{publishFile: publishKey, invokeFile: invokeKey} {
		if err := os.WriteFile(path, []byte(key), 0600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.json")
	spec, err := json.Marshal(map[string]any{
		"base_url": "https://ai.example.test", "source": "manager",
		"publish_key_file": publishFile, "invoke_key_file": invokeFile, "application_ids": []uint{app.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, spec, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := aitools.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	handler := newTestApplicationHandler(db, nil, NewKubernetesAdapter(&k8sclient.Client{Clientset: kube}))
	router := gin.New()
	router.POST(aitools.InvokePath, handler.AIToolHandler(cfg))
	for _, tc := range []struct {
		name, key string
		id        uint
		code      int
		want      string
	}{
		{aitools.AppStatus, publishKey, app.ID, 401, ""},
		{aitools.AppStatus, invokeKey, app.ID + 1, 403, ""},
		{"application_restart", invokeKey, app.ID, 404, ""},
		{aitools.AppStatus, invokeKey, app.ID, 200, "fixture-v1"},
		{aitools.AppPods, invokeKey, app.ID, 200, "managed-pod"},
		{aitools.AppReleases, invokeKey, app.ID, 200, "fixture-v1"},
	} {
		req := newJSONRequest(http.MethodPost, aitools.InvokePath, map[string]any{
			"name": tc.name, "version": aitools.Version, "arguments": map[string]uint{"application_id": tc.id},
		})
		req.Header.Set("Authorization", "Bearer "+tc.key)
		response := serve(router, req)
		body := response.Body.String()
		if response.Code != tc.code || (tc.want != "" && !strings.Contains(body, tc.want)) ||
			strings.Contains(body, "private-template") || strings.Contains(body, "unrelated-pod") {
			t.Fatalf("%s: HTTP %d, %s", tc.name, response.Code, body)
		}
	}
}
